// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

// Package sftpconn runs SFTP over the system ssh command.
//
// Using ssh itself (instead of a built-in SSH client) means SFTP works with
// whatever ssh works with: ~/.ssh/config, agents, jump hosts and security
// keys such as a YubiKey, including touch and PIN prompts.
package sftpconn

import (
	"bytes"
	"errors"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pkg/sftp"
)

// Conn is an SFTP session carried by an ssh process.
type Conn struct {
	Client *sftp.Client
	cmd    *exec.Cmd
	errw   *switchWriter
	done   chan struct{}
}

// switchWriter passes ssh's messages to the terminal while connecting
// ("touch your security key", errors), and only keeps them afterwards.
type switchWriter struct {
	mu   sync.Mutex
	out  io.Writer
	tail bytes.Buffer
}

func (w *switchWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.out != nil {
		w.out.Write(p)
	}
	w.tail.Write(p)
	if w.tail.Len() > 8192 {
		rest := append([]byte(nil), w.tail.Bytes()[w.tail.Len()-4096:]...)
		w.tail.Reset()
		w.tail.Write(rest)
	}
	return len(p), nil
}

func (w *switchWriter) silence() {
	w.mu.Lock()
	w.out = nil
	w.mu.Unlock()
}

// lastLine is ssh's last message, for error reports.
func (w *switchWriter) lastLine() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(w.tail.String()), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return ""
}

// Start runs cmd (an "ssh ... -s host sftp" command) and sets up SFTP over it.
// ssh's messages go to notices until the session is up; prompts (host key,
// PIN, password) use the terminal directly, as ssh always does.
func Start(cmd *exec.Cmd, notices io.Writer) (*Conn, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c := &Conn{cmd: cmd, errw: &switchWriter{out: notices}, done: make(chan struct{})}
	cmd.Stderr = c.errw
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() { cmd.Wait(); close(c.done) }()

	// The handshake completes only once ssh has logged in and started sftp
	// on the server; if ssh gives up, stdout closes and this fails.
	client, err := sftp.NewClientPipe(stdout, stdin, sftp.UseConcurrentWrites(true), sftp.UseConcurrentReads(true))
	if err != nil {
		c.kill()
		reason := c.errw.lastLine()
		if reason == "" {
			reason = err.Error()
		}
		return nil, errors.New(reason)
	}
	c.errw.silence()
	c.Client = client
	return c, nil
}

// kill stops the ssh process right away.
func (c *Conn) kill() {
	if c.cmd.Process != nil {
		c.cmd.Process.Signal(syscall.SIGTERM)
	}
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
		c.cmd.Process.Kill()
		<-c.done
	}
}

// Close ends the SFTP session and its ssh process.
func (c *Conn) Close() {
	if c.Client != nil {
		c.Client.Close() // closes ssh's stdin, which ends it
	}
	select {
	case <-c.done:
	case <-time.After(3 * time.Second):
		c.kill()
	}
}

// Kill stops the ssh process of a connection attempt (from another goroutine).
func Kill(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		cmd.Process.Signal(syscall.SIGTERM)
	}
}
