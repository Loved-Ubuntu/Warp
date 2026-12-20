// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package config

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestVaultRoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Encrypt("x"); !errors.Is(err, ErrLocked) {
		t.Fatalf("encrypt without vault: %v", err)
	}
	if err := c.CreateVault("short"); err == nil {
		t.Fatal("short master password accepted")
	}
	if err := c.CreateVault("correct horse"); err != nil {
		t.Fatal(err)
	}
	enc, err := c.Encrypt("hunter2")
	if err != nil {
		t.Fatal(err)
	}
	c.UpsertProfile(Profile{ID: "p", Name: "p", Secret: enc})
	c.UpsertHost(Host{ID: "h", Name: "h", Address: "x", ProfileID: "p"})
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(c.FilePath())
	if strings.Contains(string(raw), "hunter2") || strings.Contains(string(raw), "correct horse") {
		t.Fatal("plain text password written to disk")
	}

	c2, _ := Load()
	if !c2.NeedsUnlock(c2.Hosts[0]) {
		t.Fatal("reloaded config should need unlocking")
	}
	if _, err := c2.HostPassword(c2.Hosts[0]); !errors.Is(err, ErrLocked) {
		t.Fatalf("locked decrypt: %v", err)
	}
	if err := c2.Unlock("wrong password"); !errors.Is(err, ErrWrongMaster) {
		t.Fatalf("wrong master: %v", err)
	}
	if err := c2.Unlock("correct horse"); err != nil {
		t.Fatal(err)
	}
	if pw, err := c2.HostPassword(c2.Hosts[0]); err != nil || pw != "hunter2" {
		t.Fatalf("decrypt = %q, %v", pw, err)
	}

	if err := c2.ChangeMaster("battery staple"); err != nil {
		t.Fatal(err)
	}
	c2.Save()
	c3, _ := Load()
	if err := c3.Unlock("correct horse"); !errors.Is(err, ErrWrongMaster) {
		t.Fatal("old master password still works")
	}
	if err := c3.Unlock("battery staple"); err != nil {
		t.Fatal(err)
	}
	if pw, _ := c3.HostPassword(c3.Hosts[0]); pw != "hunter2" {
		t.Fatalf("after change: %q", pw)
	}
}

func TestPlaintextMigration(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c, _ := Load()
	os.MkdirAll(c.FilePath()[:strings.LastIndex(c.FilePath(), "/")], 0o700)
	os.WriteFile(c.FilePath(), []byte(`{"hosts":[{"id":"h","name":"h","address":"x","password":"old-secret"}],"profiles":[{"id":"p","name":"p","password":"other"}]}`), 0o600)
	c, _ = Load()
	if !c.HasPlaintext() || c.NeedsUnlock(c.Hosts[0]) {
		t.Fatal("legacy password should be detected and still usable")
	}
	if pw, _ := c.HostPassword(c.Hosts[0]); pw != "old-secret" {
		t.Fatalf("legacy password = %q", pw)
	}
	c.CreateVault("master password")
	if err := c.EncryptPlaintext(); err != nil {
		t.Fatal(err)
	}
	c.Save()
	raw, _ := os.ReadFile(c.FilePath())
	if strings.Contains(string(raw), "old-secret") || strings.Contains(string(raw), `"other"`) {
		t.Fatalf("plain text left after migration:\n%s", raw)
	}
	c, _ = Load()
	c.Unlock("master password")
	if pw, _ := c.HostPassword(c.Hosts[0]); pw != "old-secret" {
		t.Fatalf("migrated password = %q", pw)
	}
}
