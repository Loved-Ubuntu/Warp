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

// startTimeout bounds how long Start waits for ssh to connect, log in and
// open the forward (ssh's own ConnectTimeout normally ends it sooner).
var startTimeout = 45 * time.Second

// Start launches the tunnel in the background. It returns only once ssh has
// connected, logged in and opened the forward, or with ssh's reason for
// failing: a tunnel is never reported as up while it is still connecting.
func Start(cfg *config.Config, t config.Tunnel) error {
	if _, ok := Running(t.ID); ok {
		return nil
	}
	cmd, err := sshx.TunnelCommand(cfg, t)
	if err != nil {
		return err
	}
	// -f: ssh goes to the background only after logging in, and (with
	// ExitOnForwardFailure) only once the forward is established. The process
	// we start exits at that moment, which is the signal that the tunnel works.
	cmd.Args = append([]string{cmd.Args[0], "-f"}, cmd.Args[1:]...)
	if err := os.MkdirAll(dir(), 0o700); err != nil {
		return err
	}
	os.Remove(pidFile(t.ID))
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

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		if err != nil {
			return failure(t.ID, "ssh could not set up the tunnel")
		}
	case <-time.After(startTimeout):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) // its whole session
		<-exited
		return fmt.Errorf("no connection after %s; is the server reachable?", startTimeout)
	}

	// ssh forked into the background; find that process by its marker.
	pid, ok := findProcess(t.ID)
	if !ok {
		return failure(t.ID, "ssh connected but stopped right away")
	}
	return os.WriteFile(pidFile(t.ID), []byte(strconv.Itoa(pid)), 0o600)
}

func failure(id, fallback string) error {
	if reason := LastLogLine(id); reason != "" {
		return errors.New(reason)
	}
	return errors.New(fallback)
}

// findProcess looks for the ssh process that carries the tunnel's marker.
func findProcess(id string) (int, bool) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, false
	}
	marker := []byte(idEnv + "=" + id + "\x00")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		comm, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
		if err != nil || strings.TrimSpace(string(comm)) != "ssh" {
			continue
		}
		env, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
		if err == nil && bytes.Contains(env, marker) {
			return pid, true
		}
	}
	return 0, false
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
