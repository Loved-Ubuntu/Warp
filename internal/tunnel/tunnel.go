// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

// Package tunnel starts, stops and tracks background ssh port forwards.
//
// Each running tunnel is an ssh process in its own session, so it keeps
// running after warp exits. Its pid and log live in the state directory.
package tunnel

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Loved-Ubuntu/Warp/internal/config"
	"github.com/Loved-Ubuntu/Warp/internal/sshx"
)

const idEnv = "WARP_TUNNEL_ID"

func dir() string { return filepath.Join(config.StateDir(), "tunnels") }

func pidFile(id string) string { return filepath.Join(dir(), id+".pid") }

// LogFile is where a tunnel's ssh output goes.
func LogFile(id string) string { return filepath.Join(dir(), id+".log") }

// Running reports whether the tunnel's ssh process is alive, and its pid.
func Running(id string) (int, bool) {
	data, err := os.ReadFile(pidFile(id))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	// The environment marker guards against a recycled pid.
	env, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if err != nil || !bytes.Contains(env, []byte(idEnv+"="+id+"\x00")) {
		return 0, false
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err == nil {
		// field 3 is the state; Z means zombie (exited, not yet reaped)
		if i := bytes.LastIndexByte(stat, ')'); i >= 0 && i+2 < len(stat) && stat[i+2] == 'Z' {
			return 0, false
		}
	}
	return pid, true
}

// Start launches the tunnel in the background and waits briefly to see that it stays up.
func Start(cfg *config.Config, t config.Tunnel) error {
	if _, ok := Running(t.ID); ok {
		return nil
	}
	cmd, err := sshx.TunnelCommand(cfg, t)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir(), 0o700); err != nil {
		return err
	}
	logf, err := os.OpenFile(LogFile(t.ID), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		return err
	}
	defer devnull.Close()

	cmd.Stdin, cmd.Stdout, cmd.Stderr = devnull, logf, logf
	cmd.Env = append(cmd.Env, idEnv+"="+t.ID)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // detach from warp's terminal
	if err := cmd.Start(); err != nil {
		return err
	}
	if err := os.WriteFile(pidFile(t.ID), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600); err != nil {
		_ = cmd.Process.Kill()
		return err
	}

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case <-exited:
		os.Remove(pidFile(t.ID))
		reason := LastLogLine(t.ID)
		if reason == "" {
			reason = "ssh exited immediately"
		}
		return errors.New(reason)
	case <-time.After(1500 * time.Millisecond):
		return nil // still up; the goroutine reaps it if it exits while warp runs
	}
}

// Stop terminates a running tunnel.
func Stop(id string) error {
	pid, ok := Running(id)
	os.Remove(pidFile(id))
	if !ok {
		return nil
	}
	return syscall.Kill(pid, syscall.SIGTERM)
}

// LastLogLine returns the last non-empty line of a tunnel's log.
func LastLogLine(id string) string {
	data, _ := os.ReadFile(LogFile(id))
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return ""
}
