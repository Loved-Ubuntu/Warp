// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

// Package sshx builds ssh commands for hosts and answers ssh password prompts.
package sshx

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/Loved-Ubuntu/Warp/internal/config"
)

const (
	// AskpassEnv marks a process started by ssh as Warp's askpass helper.
	AskpassEnv = "WARP_ASKPASS"
	secretEnv  = "WARP_ASKPASS_SECRET"
)

// Effective is the resolved connection info for a host (without the password).
type Effective struct {
	User    string
	KeyPath string
	Port    int
}

// Resolve merges a host with its profile; values on the host win.
func Resolve(cfg *config.Config, h config.Host) Effective {
	e := Effective{Port: h.Port}
	if p := cfg.Profile(h.ProfileID); p != nil {
		e.User, e.KeyPath = p.User, p.KeyPath
	}
	if h.User != "" {
		e.User = h.User
	}
	if h.KeyPath != "" {
		e.KeyPath = h.KeyPath
	}
	if e.Port == 0 {
		e.Port = 22
	}
	return e
}

// Destination formats user@host[:port] for display.
func Destination(cfg *config.Config, h config.Host) string {
	e := Resolve(cfg, h)
	s := h.Address
	if e.User != "" {
		s = e.User + "@" + s
	}
	if e.Port != 22 {
		s += ":" + strconv.Itoa(e.Port)
	}
	return s
}

// Command builds the interactive ssh command for a host.
func Command(cfg *config.Config, h config.Host) (*exec.Cmd, error) {
	return build(cfg, h, nil)
}

// TunnelCommand builds a non-interactive ssh command that only holds a port forward open.
func TunnelCommand(cfg *config.Config, t config.Tunnel) (*exec.Cmd, error) {
	h := cfg.Host(t.HostID)
	if h == nil {
		return nil, fmt.Errorf("tunnel %q: its host no longer exists", t.Name)
	}
	return build(cfg, *h, []string{
		"-N",
		"-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=30",
		"-o", "ServerAliveCountMax=3",
		t.Flag(), t.Spec(),
	})
}

func build(cfg *config.Config, h config.Host, extra []string) (*exec.Cmd, error) {
	sshPath, err := exec.LookPath("ssh")
	if err != nil {
		return nil, fmt.Errorf("ssh not found in PATH: %w", err)
	}
	e := Resolve(cfg, h)
	password, err := cfg.HostPassword(h)
	if err != nil {
		return nil, err
	}

	var args []string
	if e.Port != 22 {
		args = append(args, "-p", strconv.Itoa(e.Port))
	}
	if e.KeyPath != "" {
		args = append(args, "-i", config.ExpandHome(e.KeyPath), "-o", "IdentitiesOnly=yes")
	}
	if password != "" {
		args = append(args, "-o", "NumberOfPasswordPrompts=1")
	}
	args = append(args, extra...)
	args = append(args, strings.Fields(h.ExtraArgs)...)
	dest := h.Address
	if e.User != "" {
		dest = e.User + "@" + dest
	}
	args = append(args, dest)

	cmd := exec.Command(sshPath, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = os.Environ()
	if password != "" {
		self, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("locate warp binary for askpass: %w", err)
		}
		cmd.Env = append(cmd.Env,
			"SSH_ASKPASS="+self,
			"SSH_ASKPASS_REQUIRE=force",
			AskpassEnv+"=1",
			secretEnv+"="+password,
		)
	}
	return cmd, nil
}

// Askpass is run when ssh invokes Warp as SSH_ASKPASS. Password and
// passphrase prompts get the stored secret; anything else (host key
// confirmation, 2FA codes) is asked on the terminal.
func Askpass(args []string) int {
	prompt := strings.Join(args, " ")
	lower := strings.ToLower(prompt)
	if secret := os.Getenv(secretEnv); secret != "" &&
		(strings.Contains(lower, "password") || strings.Contains(lower, "passphrase")) {
		fmt.Println(secret)
		return 0
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return 1
	}
	defer tty.Close()
	fmt.Fprint(tty, prompt)
	if !strings.HasSuffix(prompt, " ") {
		fmt.Fprint(tty, " ")
	}
	line, err := bufio.NewReader(tty).ReadString('\n')
	if err != nil && line == "" {
		return 1
	}
	fmt.Println(strings.TrimRight(line, "\r\n"))
	return 0
}
