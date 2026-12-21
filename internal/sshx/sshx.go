// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

// Package sshx builds ssh commands for hosts and answers ssh password prompts.
package sshx

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"

	"github.com/Loved-Ubuntu/Warp/internal/config"
)

const (
	// AskpassEnv marks a process started by ssh as Warp's askpass helper.
	AskpassEnv = "WARP_ASKPASS"
	secretEnv  = "WARP_ASKPASS_SECRET"
	// the only prompts the secret may answer are those for this user@host and key
	targetEnv = "WARP_ASKPASS_TARGET"
	keyEnv    = "WARP_ASKPASS_KEY"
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

func tunnelArgs(t config.Tunnel, extraArgs string) []string {
	args := []string{"-N"}
	// Give up on unreachable servers instead of hanging; the host's own
	// "-o ConnectTimeout=..." wins (ssh keeps the first value it sees).
	if !strings.Contains(strings.ToLower(extraArgs), "connecttimeout") {
		args = append(args, "-o", "ConnectTimeout=10")
	}
	return append(args,
		"-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=30",
		"-o", "ServerAliveCountMax=3",
		t.Flag(), t.Spec(),
	)
}

// TunnelCommand builds a non-interactive ssh command that only holds a port forward open.
func TunnelCommand(cfg *config.Config, t config.Tunnel) (*exec.Cmd, error) {
	h := cfg.Host(t.HostID)
	if h == nil {
		return nil, fmt.Errorf("tunnel %q: its host no longer exists", t.Name)
	}
	return build(cfg, *h, tunnelArgs(t, h.ExtraArgs))
}

// SFTPCommand runs the host's sftp subsystem over the system ssh, so SFTP
// works with everything ssh does: ~/.ssh/config, agents, jump hosts and
// security keys such as a YubiKey. Its stdin and stdout carry SFTP.
func SFTPCommand(cfg *config.Config, h config.Host) (*exec.Cmd, error) {
	extra := []string{"-T"} // no terminal on the server
	if !strings.Contains(strings.ToLower(h.ExtraArgs), "connecttimeout") {
		extra = append(extra, "-o", "ConnectTimeout=10")
	}
	extra = append(extra, "-s") // the command after the destination is a subsystem
	cmd, err := build(cfg, h, extra)
	if err != nil {
		return nil, err
	}
	cmd.Args = append(cmd.Args, "sftp")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil // the caller connects pipes
	return cmd, nil
}

// CommandLine is the ssh command for a host as a shell command line, for
// copying. It never contains the saved password and does not need it.
func CommandLine(cfg *config.Config, h config.Host) (string, error) {
	args, err := sshArgs(cfg, h, nil)
	if err != nil {
		return "", err
	}
	return shellJoin(append([]string{"ssh"}, args...)), nil
}

// TunnelCommandLine is CommandLine for a tunnel.
func TunnelCommandLine(cfg *config.Config, t config.Tunnel) (string, error) {
	h := cfg.Host(t.HostID)
	if h == nil {
		return "", fmt.Errorf("tunnel %q: its host no longer exists", t.Name)
	}
	args, err := sshArgs(cfg, *h, tunnelArgs(t, h.ExtraArgs))
	if err != nil {
		return "", err
	}
	return shellJoin(append([]string{"ssh"}, args...)), nil
}

// sshArgs is everything after "ssh" for host h.
func sshArgs(cfg *config.Config, h config.Host, extra []string) ([]string, error) {
	e := Resolve(cfg, h)
	if err := ValidateTarget(h.Address, e.User); err != nil {
		return nil, err
	}
	var args []string
	if e.Port != 22 {
		args = append(args, "-p", strconv.Itoa(e.Port))
	}
	if e.KeyPath != "" {
		args = append(args, "-i", config.ExpandHome(e.KeyPath), "-o", "IdentitiesOnly=yes")
	}
	if cfg.HostHasPassword(h) {
		args = append(args, "-o", "NumberOfPasswordPrompts=1")
	}
	args = append(args, extra...)
	args = append(args, strings.Fields(h.ExtraArgs)...)
	dest := h.Address
	if e.User != "" {
		dest = e.User + "@" + dest
	}
	return append(args, "--", dest), nil // "--": the destination can never be read as an option
}

func build(cfg *config.Config, h config.Host, extra []string) (*exec.Cmd, error) {
	sshPath, err := exec.LookPath("ssh")
	if err != nil {
		return nil, fmt.Errorf("ssh not found in PATH: %w", err)
	}
	args, err := sshArgs(cfg, h, extra)
	if err != nil {
		return nil, err
	}
	password, err := cfg.HostPassword(h)
	if err != nil {
		return nil, err
	}
	e := Resolve(cfg, h)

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
			targetEnv+"="+effectiveUser(e.User)+"@"+h.Address,
			keyEnv+"="+keyArg(e.KeyPath),
		)
	}
	return cmd, nil
}

// shellJoin quotes args so the line can be pasted into a POSIX shell.
func shellJoin(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = shellQuote(a)
	}
	return strings.Join(out, " ")
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("@%+=:,./_-~", r)) {
			safe = false
			break
		}
	}
	if safe && !strings.HasPrefix(s, "~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// ValidateTarget rejects an address or user that ssh could mistake for an
// option, or that does not form a valid destination.
func ValidateTarget(address, user string) error {
	switch {
	case address == "":
		return fmt.Errorf("address is required")
	case strings.HasPrefix(address, "-"):
		return fmt.Errorf("address may not start with '-'")
	case strings.ContainsAny(address, " \t\r\n@"):
		return fmt.Errorf("address may not contain spaces or '@'")
	case strings.HasPrefix(user, "-"):
		return fmt.Errorf("username may not start with '-'")
	case strings.ContainsAny(user, " \t\r\n@"):
		return fmt.Errorf("username may not contain spaces or '@'")
	}
	return nil
}

func effectiveUser(u string) string {
	if u != "" {
		return u
	}
	if cu, err := user.Current(); err == nil {
		return cu.Username
	}
	return ""
}

func keyArg(p string) string {
	if p == "" {
		return ""
	}
	return config.ExpandHome(p)
}

// answersSecret reports whether a prompt from ssh is one the saved secret is
// meant for: the password of exactly user@host, or the passphrase of the
// configured key. Prompts for other hosts (such as a jump host) never get it.
func answersSecret(prompt, target, key string) bool {
	p := strings.ToLower(prompt)
	t := strings.ToLower(target)
	if t != "" && t != "@" {
		if strings.HasPrefix(p, t+"'s password:") { // password authentication
			return true
		}
		if strings.HasPrefix(p, "("+t+") ") && strings.Contains(p, "password") { // keyboard-interactive
			return true
		}
	}
	if key != "" {
		k := key
		if len(k) > 100 { // ssh prints at most 100 characters of the path
			k = k[:100]
		}
		if strings.HasPrefix(prompt, "Enter passphrase for key '"+k+"'") {
			return true
		}
	}
	return false
}

// Askpass is run when ssh invokes Warp as SSH_ASKPASS. The saved secret only
// answers the password prompt of the intended user@host (or the configured
// key's passphrase); anything else (host key confirmation, 2FA codes, a jump
// host's password) is asked on the terminal.
func Askpass(args []string) int {
	prompt := strings.Join(args, " ")
	if secret := os.Getenv(secretEnv); secret != "" &&
		answersSecret(prompt, os.Getenv(targetEnv), os.Getenv(keyEnv)) {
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
