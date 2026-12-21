// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package ui

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"sync/atomic"

	"github.com/Loved-Ubuntu/Warp/internal/config"
	"github.com/Loved-Ubuntu/Warp/internal/sftpconn"
)

type sftpReadyMsg struct {
	exec *sftpExec
	host config.Host
	err  error
}

// sftpExec connects SFTP while Bubble Tea has handed the terminal back, so
// ssh can talk to the user: security key touch and PIN, host key, password.
// It returns once the SFTP session is up; ssh keeps running behind it.
type sftpExec struct {
	cmd    *exec.Cmd
	name   string
	stderr io.Writer
	conn   *sftpconn.Conn
}

func (e *sftpExec) SetStdin(io.Reader)    {}
func (e *sftpExec) SetStdout(io.Writer)   {}
func (e *sftpExec) SetStderr(w io.Writer) { e.stderr = w }
func (e *sftpExec) notices() io.Writer {
	if e.stderr != nil {
		return e.stderr
	}
	return os.Stderr
}

func (e *sftpExec) Run() error {
	out := e.notices()
	fmt.Fprintf(out, "Connecting to %s for SFTP… (Ctrl+C cancels)\n", e.name)

	// The terminal is in normal mode now, so Ctrl+C sends SIGINT to warp as
	// well as ssh: catch it so it cancels the connection instead of warp.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	done := make(chan struct{})
	var canceled atomic.Bool
	go func() {
		select {
		case <-sig:
			canceled.Store(true)
			sftpconn.Kill(e.cmd)
		case <-done:
		}
	}()
	conn, err := sftpconn.Start(e.cmd, out)
	close(done)
	signal.Stop(sig)
	if canceled.Load() {
		if conn != nil {
			conn.Close()
		}
		return errors.New("canceled")
	}
	if err != nil {
		return err
	}
	e.conn = conn
	return nil
}
