// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package sshx

import (
	"testing"

	"github.com/Loved-Ubuntu/Warp/internal/config"
)

func TestAnswersSecret(t *testing.T) {
	target, key := "alice@db.example.com", "/home/alice/.ssh/id_ed25519"
	yes := []string{
		"alice@db.example.com's password: ",
		"alice@DB.example.com's password: ",
		"(alice@db.example.com) Password: ",
		"Enter passphrase for key '/home/alice/.ssh/id_ed25519': ",
	}
	no := []string{
		"alice@jump.example.com's password: ",                       // jump host must not get it
		"(alice@jump.example.com) Password: ",                       // jump host keyboard-interactive
		"(alice@jump.example.com) alice@db.example.com's password:", // spoof attempt by the jump host
		"(alice@db.example.com) Verification code: ",                // 2FA goes to the user
		"Are you sure you want to continue connecting (yes/no/[fingerprint])? ",
		"Enter passphrase for key '/home/alice/.ssh/other': ",
		"password: ",
	}
	for _, p := range yes {
		if !answersSecret(p, target, key) {
			t.Errorf("should answer %q", p)
		}
	}
	for _, p := range no {
		if answersSecret(p, target, key) {
			t.Errorf("must not answer %q", p)
		}
	}
}

func TestOptionInjectionRejected(t *testing.T) {
	cfg := &config.Config{}
	for _, h := range []config.Host{
		{Name: "a", Address: "-oProxyCommand=touch /tmp/pwned"},
		{Name: "b", Address: "host", User: "-oProxyCommand=x"},
		{Name: "c", Address: "host x"},
		{Name: "d", Address: "evil@host"},
	} {
		if _, err := Command(cfg, h); err == nil {
			t.Errorf("host %s (%q, user %q) accepted", h.Name, h.Address, h.User)
		}
	}
	cmd, err := Command(cfg, config.Host{Name: "ok", Address: "db.example.com", User: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	n := len(cmd.Args)
	if cmd.Args[n-2] != "--" || cmd.Args[n-1] != "alice@db.example.com" {
		t.Fatalf("args = %q", cmd.Args)
	}
}
