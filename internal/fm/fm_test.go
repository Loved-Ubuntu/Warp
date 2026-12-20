// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package fm

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Loved-Ubuntu/Warp/internal/remote"
	"github.com/Loved-Ubuntu/Warp/internal/testsshd"
)

// TestSFTPRoundTrip dials the test server, trusts its key, uploads a tree,
// downloads it again and deletes it.
func TestSFTPRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SSH_AUTH_SOCK", "")
	remoteRoot := t.TempDir()
	srv := testsshd.Start(t, "alice", "s3cret", remoteRoot)

	target := remote.Target{Name: "test", Address: srv.Host, Port: srv.Port, User: "alice", Password: "s3cret"}

	// first connection: unknown host key
	_, err := remote.Dial(target)
	var hk *remote.HostKeyError
	if !errors.As(err, &hk) || hk.Mismatch {
		t.Fatalf("want unknown host key error, got %v", err)
	}
	if err := remote.TrustHostKey(hk); err != nil {
		t.Fatal(err)
	}

	// wrong password is an auth error
	bad := target
	bad.Password = "nope"
	var ae *remote.AuthError
	if _, err := remote.Dial(bad); !errors.As(err, &ae) {
		t.Fatalf("want auth error, got %v", err)
	}

	sess, err := remote.Dial(target)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	rfs := remoteFS{c: sess.SFTP, label: "test"}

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
