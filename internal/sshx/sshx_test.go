// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package sshx

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/Loved-Ubuntu/Warp/internal/config"
	"github.com/Loved-Ubuntu/Warp/internal/testsshd"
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

func TestCommandLine(t *testing.T) {
	cfg := &config.Config{}
	cfg.UpsertProfile(config.Profile{ID: "p", Name: "p", User: "alice", KeyPath: "/home/alice/my keys/id"})
	h := config.Host{ID: "h", Name: "db", Address: "db.example.com", Port: 2222, ProfileID: "p", ExtraArgs: "-A"}
	cfg.UpsertHost(h)
	got, err := CommandLine(cfg, h)
	if err != nil {
		t.Fatal(err)
	}
	want := `ssh -p 2222 -i '/home/alice/my keys/id' -o IdentitiesOnly=yes -A -- alice@db.example.com`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	tn := config.Tunnel{ID: "t", Name: "pg", HostID: "h", Type: config.TunnelLocal, BindAddr: "127.0.0.1", ListenPort: 15432, TargetHost: "localhost", TargetPort: 5432}
	got, _ = TunnelCommandLine(cfg, tn)
	if !strings.Contains(got, " -N ") || !strings.Contains(got, "-L 127.0.0.1:15432:localhost:5432") {
		t.Fatalf("tunnel: %s", got)
	}
	if shellQuote("it's") != `'it'"'"'s'` || shellQuote("~/x") != `'~/x'` {
		t.Fatal("quoting")
	}
}

// connectWithKey runs the exact ssh command warp uses to connect (plus a
// command, so the test does not need a terminal) against the test server,
// and the copied command line through a real shell.
func connectWithKey(t *testing.T, pub ssh.PublicKey, keyPath, extra string) {
	t.Helper()
	testsshd.Need(t, "ssh", "sh")
	srv := testsshd.StartWithKeys(t, "alice", "unused-password", t.TempDir(), pub)
	cfg := &config.Config{}
	h := config.Host{ID: "h", Name: "test", Address: srv.Host, Port: srv.Port, User: "alice", KeyPath: keyPath,
		ExtraArgs: srv.KeyOnlyArgs(t) + " " + extra}

	cmd, err := Command(cfg, h)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Args = append(cmd.Args, "warp-test")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "ran: warp-test") {
		t.Fatalf("connect: %v\n%s", err, out)
	}

	line, err := CommandLine(cfg, h) // what "c" copies
	if err != nil {
		t.Fatal(err)
	}
	out, err = exec.Command("sh", "-c", line+" warp-copied").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "ran: warp-copied") {
		t.Fatalf("copied command: %v\n%s\n%s", err, line, out)
	}
}

// TestConnectWithAgentKey: a PIV or OpenPGP YubiKey (key only in an agent).
func TestConnectWithAgentKey(t *testing.T) {
	pubPath, pub := testsshd.AgentKey(t)
	connectWithKey(t, pub, pubPath, "")
}

// TestConnectWithSecurityKey: a FIDO2 YubiKey (id_ed25519_sk), faked by sk-dummy.
func TestConnectWithSecurityKey(t *testing.T) {
	key, pub, opt := testsshd.SecurityKey(t)
	connectWithKey(t, pub, key, opt)
}

// TestConnectRefusedWithWrongKey is the control for the tests above: the same
// setup as TestConnectWithAgentKey (key in the agent, host pointing at its
// .pub), except the server expects a different key. It must be refused, so
// the passing tests really depend on the (fake) YubiKey doing the login.
func TestConnectRefusedWithWrongKey(t *testing.T) {
	testsshd.Need(t, "ssh", "ssh-keygen")
	pubPath, _ := testsshd.AgentKey(t) // the "YubiKey" the client has
	other := filepath.Join(t.TempDir(), "other")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", other).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v\n%s", err, out)
	}
	srv := testsshd.StartWithKeys(t, "alice", "unused-password", t.TempDir(), testsshd.PublicKey(t, other+".pub"))
	h := config.Host{ID: "h", Name: "test", Address: srv.Host, Port: srv.Port, User: "alice", KeyPath: pubPath,
		ExtraArgs: srv.KeyOnlyArgs(t)}
	cmd, err := Command(&config.Config{}, h)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Args = append(cmd.Args, "warp-test")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "Permission denied") {
		t.Fatalf("login with the wrong key was not refused: %v\n%s", err, out)
	}
	t.Logf("refused as expected: %s", strings.TrimSpace(string(out)))
}
