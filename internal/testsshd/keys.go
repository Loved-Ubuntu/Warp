// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package testsshd

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// Fake YubiKeys for tests, so no hardware is needed:
//
//   - AgentKey: like a PIV or OpenPGP YubiKey, the private key exists only in
//     an agent and the host points at the .pub file.
//   - SecurityKey: a FIDO2 key (id_ed25519_sk, the kind you touch), backed by
//     OpenSSH's fake security key sk-dummy.so from OpenSSH's own tests. Set
//     WARP_TEST_SK_PROVIDER to a built sk-dummy.so; without it the test skips.

// SKProviderEnv names the variable that points at sk-dummy.so.
const SKProviderEnv = "WARP_TEST_SK_PROVIDER"

// Need skips the test when a command is missing.
func Need(t testing.TB, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
}

func run(t testing.TB, env []string, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

// PublicKey reads an OpenSSH .pub file.
func PublicKey(t testing.TB, path string) ssh.PublicKey {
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

// AgentKey starts a throwaway ssh-agent holding a new key, points
// SSH_AUTH_SOCK at it and deletes the private key file. It returns the .pub
// path (what a host's SSH key setting points at) and the public key.
func AgentKey(t testing.TB) (string, ssh.PublicKey) {
	t.Helper()
	Need(t, "ssh-agent", "ssh-add", "ssh-keygen")
	dir := t.TempDir()
	key := filepath.Join(dir, "yubikey")
	run(t, nil, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "fake yubikey", "-f", key)

	sock := filepath.Join(dir, "agent.sock")
	agent := exec.Command("ssh-agent", "-D", "-a", sock)
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { agent.Process.Kill(); agent.Wait() })
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	run(t, []string{"SSH_AUTH_SOCK=" + sock}, "ssh-add", "-q", key)
	if err := os.Remove(key); err != nil { // from now on only the agent has it
		t.Fatal(err)
	}
	t.Setenv("SSH_AUTH_SOCK", sock)
	return key + ".pub", PublicKey(t, key+".pub")
}

// SecurityKey makes a FIDO2 key backed by sk-dummy.so, or skips the test.
// It returns the key path, the public key and the ssh option that selects
// the fake provider.
func SecurityKey(t testing.TB) (string, ssh.PublicKey, string) {
	t.Helper()
	provider := os.Getenv(SKProviderEnv)
	if provider == "" {
		t.Skipf("set %s to OpenSSH's sk-dummy.so to run this", SKProviderEnv)
	}
	Need(t, "ssh-keygen")
	t.Setenv("SSH_AUTH_SOCK", "") // the security key must do the login, not an agent
	key := filepath.Join(t.TempDir(), "id_ed25519_sk")
	run(t, nil, "ssh-keygen", "-q", "-t", "ed25519-sk", "-w", provider, "-N", "", "-C", "fake fido2 key", "-f", key)
	return key, PublicKey(t, key+".pub"), "-o SecurityKeyProvider=" + provider
}

// KeyOnlyArgs are ssh options for a test host: only the test's own
// known_hosts and keys count (not the user's ssh config), and only public-key
// login is allowed, so a passing test proves the key did the login.
func (s *Server) KeyOnlyArgs(t testing.TB) string {
	t.Helper()
	kh := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(kh, []byte(s.KnownHostsLine()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return "-F /dev/null -o UserKnownHostsFile=" + kh + " -o StrictHostKeyChecking=yes" +
		" -o PasswordAuthentication=no -o KbdInteractiveAuthentication=no"
}
