// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package sftpconn

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/Loved-Ubuntu/Warp/internal/config"
	"github.com/Loved-Ubuntu/Warp/internal/sshx"
	"github.com/Loved-Ubuntu/Warp/internal/testsshd"
)

func need(t *testing.T, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
}

func run(t *testing.T, env []string, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

func publicKey(t *testing.T, path string) ssh.PublicKey {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey(data)
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

// connectWithKey opens SFTP through the real ssh with only public-key login allowed.
func connectWithKey(t *testing.T, srv *testsshd.Server, keyPath, extra string) {
	t.Helper()
	kh := filepath.Join(t.TempDir(), "known_hosts")
	os.WriteFile(kh, []byte(srv.KnownHostsLine()+"\n"), 0o600)
	cfg := &config.Config{}
	h := config.Host{ID: "h", Name: "test", Address: srv.Host, Port: srv.Port, User: "alice", KeyPath: keyPath,
		// -F /dev/null: ignore the user's own ssh config, so the test only uses what it sets up
		ExtraArgs: "-F /dev/null -o UserKnownHostsFile=" + kh + " -o StrictHostKeyChecking=yes" +
			" -o PasswordAuthentication=no -o KbdInteractiveAuthentication=no " + extra}
	cmd, err := sshx.SFTPCommand(cfg, h)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := Start(cmd, io.Discard)
	if err != nil {
		t.Fatalf("sftp over ssh: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Client.ReadDir("."); err != nil {
		t.Fatalf("list files: %v", err)
	}
}

// TestAgentHeldKey is how a PIV or OpenPGP YubiKey works with ssh: the private
// key never exists as a file, an agent (gpg-agent, ykcs11 or ssh-agent) holds
// it, and the host's SSH key setting points at the public key file only.
func TestAgentHeldKey(t *testing.T) {
	need(t, "ssh", "ssh-agent", "ssh-add", "ssh-keygen")
	dir := t.TempDir()
	key := filepath.Join(dir, "yubikey")
	run(t, nil, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "fake yubikey", "-f", key)

	sock := filepath.Join(dir, "agent.sock")
	agent := exec.Command("ssh-agent", "-D", "-a", sock)
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { agent.Process.Kill(); agent.Wait() }()
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	run(t, []string{"SSH_AUTH_SOCK=" + sock}, "ssh-add", key)
	if err := os.Remove(key); err != nil { // from now on only the agent has it
		t.Fatal(err)
	}
	t.Setenv("SSH_AUTH_SOCK", sock)

	srv := testsshd.StartWithKeys(t, "alice", "unused-password", t.TempDir(), publicKey(t, key+".pub"))
	connectWithKey(t, srv, key+".pub", "")
}

// TestSecurityKeyFIDO2 uses a FIDO2 key (id_ed25519_sk, the kind of YubiKey you
// touch) through OpenSSH's fake security key, sk-dummy, from OpenSSH's own
// tests. Point WARP_TEST_SK_PROVIDER at a built sk-dummy.so to run it.
func TestSecurityKeyFIDO2(t *testing.T) {
	provider := os.Getenv("WARP_TEST_SK_PROVIDER")
	if provider == "" {
		t.Skip("set WARP_TEST_SK_PROVIDER to OpenSSH's sk-dummy.so to run this")
	}
	need(t, "ssh", "ssh-keygen")
	t.Setenv("SSH_AUTH_SOCK", "")
	key := filepath.Join(t.TempDir(), "id_ed25519_sk")
	run(t, nil, "ssh-keygen", "-q", "-t", "ed25519-sk", "-w", provider, "-N", "", "-C", "fake fido2 key", "-f", key)

	// The built-in Go client warp used before could not use such a key at all:
	data, _ := os.ReadFile(key)
	if _, err := ssh.ParsePrivateKey(data); err == nil {
		t.Log("note: this Go version can parse sk keys, but it still cannot sign with the hardware")
	} else {
		t.Logf("built-in Go client: %v (why SFTP failed with a YubiKey before)", err)
	}

	srv := testsshd.StartWithKeys(t, "alice", "unused-password", t.TempDir(), publicKey(t, key+".pub"))
	connectWithKey(t, srv, key, "-o SecurityKeyProvider="+provider)
}
