// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package sftpconn

import (
	"io"
	"os"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/Loved-Ubuntu/Warp/internal/config"
	"github.com/Loved-Ubuntu/Warp/internal/sshx"
	"github.com/Loved-Ubuntu/Warp/internal/testsshd"
)

// sftpWithKey opens SFTP the way warp does (through ssh) with only key login allowed.
func sftpWithKey(t *testing.T, pub ssh.PublicKey, keyPath, extra string) {
	t.Helper()
	testsshd.Need(t, "ssh")
	srv := testsshd.StartWithKeys(t, "alice", "unused-password", t.TempDir(), pub)
	h := config.Host{ID: "h", Name: "test", Address: srv.Host, Port: srv.Port, User: "alice", KeyPath: keyPath,
		ExtraArgs: srv.KeyOnlyArgs(t) + " " + extra}
	cmd, err := sshx.SFTPCommand(&config.Config{}, h)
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

// TestAgentHeldKey: a PIV or OpenPGP YubiKey (key only in an agent).
func TestAgentHeldKey(t *testing.T) {
	pubPath, pub := testsshd.AgentKey(t)
	sftpWithKey(t, pub, pubPath, "")
}

// TestSecurityKeyFIDO2: a FIDO2 YubiKey (id_ed25519_sk), faked by sk-dummy.
func TestSecurityKeyFIDO2(t *testing.T) {
	key, pub, opt := testsshd.SecurityKey(t)

	// The built-in Go client warp used before could not use such a key at all:
	data, _ := os.ReadFile(key)
	if _, err := ssh.ParsePrivateKey(data); err != nil {
		t.Logf("built-in Go client: %v (why SFTP failed with a YubiKey before)", err)
	}
	sftpWithKey(t, pub, key, opt)
}
