// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package fm

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Loved-Ubuntu/Warp/internal/config"
	"github.com/Loved-Ubuntu/Warp/internal/sftpconn"
	"github.com/Loved-Ubuntu/Warp/internal/sshx"
	"github.com/Loved-Ubuntu/Warp/internal/testsshd"
)

// ssh runs this test binary as its askpass helper for the saved password.
func TestMain(m *testing.M) {
	if os.Getenv(sshx.AskpassEnv) == "1" {
		os.Exit(sshx.Askpass(os.Args[1:]))
	}
	os.Exit(m.Run())
}

// connect opens SFTP to the test server through the real ssh command, the
// way warp does, with a saved (encrypted) password.
func connect(t *testing.T, srv *testsshd.Server, password, knownHosts string) (*sftpconn.Conn, error) {
	t.Helper()
	cfg := &config.Config{}
	if err := cfg.CreateVault("master-pass"); err != nil {
		t.Fatal(err)
	}
	secret, _ := cfg.Encrypt(password)
	h := config.Host{ID: "h", Name: "test", Address: srv.Host, Port: srv.Port, User: "alice", Secret: secret,
		ExtraArgs: "-o UserKnownHostsFile=" + knownHosts + " -o StrictHostKeyChecking=yes -o PubkeyAuthentication=no"}
	cmd, err := sshx.SFTPCommand(cfg, h)
	if err != nil {
		t.Fatal(err)
	}
	return sftpconn.Start(cmd, io.Discard)
}

// TestSFTPRoundTrip connects through ssh, uploads a tree, downloads it again
// and deletes it.
func TestSFTPRoundTrip(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	remoteRoot := t.TempDir()
	srv := testsshd.Start(t, "alice", "s3cret", remoteRoot)
	kh := filepath.Join(t.TempDir(), "known_hosts")

	// unknown host key: ssh refuses (no terminal to ask), and says why
	os.WriteFile(kh, nil, 0o600)
	if _, err := connect(t, srv, "s3cret", kh); err == nil || !strings.Contains(err.Error(), "Host key verification failed") {
		t.Fatalf("want host key error, got %v", err)
	}
	os.WriteFile(kh, []byte(srv.KnownHostsLine()+"\n"), 0o600)

	// wrong password: ssh's reason comes back
	if _, err := connect(t, srv, "nope", kh); err == nil || !strings.Contains(err.Error(), "Permission denied") {
		t.Fatalf("want permission denied, got %v", err)
	}

	conn, err := connect(t, srv, "s3cret", kh)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	rfs := remoteFS{c: conn.Client, label: "test"}

	// local tree: dir/a.txt, dir/sub/b.bin (1 MiB)
	local := t.TempDir()
	os.MkdirAll(filepath.Join(local, "dir", "sub"), 0o755)
	os.WriteFile(filepath.Join(local, "dir", "a.txt"), []byte("hello"), 0o600)
	big := []byte(strings.Repeat("x", 1<<20))
	os.WriteFile(filepath.Join(local, "dir", "sub", "b.bin"), big, 0o644)

	up := &job{kind: jobCopy, src: localFS{}, dst: rfs, srcDir: local, dstDir: remoteRoot, names: []string{"dir"}}
	if err := up.run(); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(remoteRoot, "dir", "a.txt")); string(got) != "hello" {
		t.Fatalf("uploaded a.txt = %q", got)
	}
	if st, err := os.Stat(filepath.Join(remoteRoot, "dir", "sub", "b.bin")); err != nil || st.Size() != 1<<20 {
		t.Fatalf("uploaded b.bin: %v", err)
	}
	if st, _ := os.Stat(filepath.Join(remoteRoot, "dir", "a.txt")); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode not kept: %v", st.Mode())
	}
	if up.done.Load() != up.total.Load() || up.total.Load() != int64(len(big)+5) {
		t.Fatalf("progress %d/%d", up.done.Load(), up.total.Load())
	}

	// panel listing on the remote side
	entries, err := rfs.ReadDir(remoteRoot)
	if err != nil || len(entries) != 1 || entries[0].Name != "dir" || !entries[0].Dir {
		t.Fatalf("remote listing: %+v %v", entries, err)
	}

	back := t.TempDir()
	down := &job{kind: jobCopy, src: rfs, dst: localFS{}, srcDir: remoteRoot, dstDir: back, names: []string{"dir"}}
	if err := down.run(); err != nil {
		t.Fatalf("download: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(back, "dir", "sub", "b.bin")); len(got) != 1<<20 {
		t.Fatalf("downloaded b.bin has %d bytes", len(got))
	}

	if err := rfs.Rename(filepath.Join(remoteRoot, "dir"), filepath.Join(remoteRoot, "renamed")); err != nil {
		t.Fatalf("rename: %v", err)
	}
	del := &job{kind: jobDelete, src: rfs, srcDir: remoteRoot, names: []string{"renamed"}}
	if err := del.run(); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(remoteRoot, "renamed")); !os.IsNotExist(err) {
		t.Fatal("remote dir still exists after delete")
	}
}
