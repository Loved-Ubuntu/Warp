// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package fm

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// evilFS is a source filesystem whose listings contain a ".." entry, like a
// hostile SFTP server sending "x/..".
type evilFS struct{ localFS }

func (e evilFS) ReadDir(p string) ([]Entry, error) {
	list, err := e.localFS.ReadDir(p)
	return append(list, Entry{Name: "..", Dir: true}, Entry{Name: "../../escape", Size: 1}), err
}

func TestCopyRefusesTraversalNames(t *testing.T) {
	src, dstRoot := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(src, "proj"), 0o755)
	os.WriteFile(filepath.Join(src, "proj", "f"), []byte("x"), 0o644)
	dst := filepath.Join(dstRoot, "a", "b")
	os.MkdirAll(dst, 0o755)

	j := &job{kind: jobCopy, src: evilFS{}, dst: localFS{}, srcDir: src, dstDir: dst, names: []string{"proj"}}
	err := j.run()
	if err == nil || !strings.Contains(err.Error(), "unsafe file name") {
		t.Fatalf("want refusal, got %v", err)
	}
	// nothing may appear outside dst
	filepath.Walk(dstRoot, func(p string, info os.FileInfo, _ error) error {
		if !strings.HasPrefix(p, dst) && p != dstRoot && p != filepath.Join(dstRoot, "a") {
			t.Errorf("written outside the target: %s", p)
		}
		return nil
	})

	if err := (&job{kind: jobDelete, src: localFS{}, srcDir: dst, names: []string{".."}}).run(); err == nil {
		t.Fatal("delete of '..' accepted")
	}
}

func TestCopySkipsSpecialFiles(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(src, "d"), 0o755)
	os.WriteFile(filepath.Join(src, "d", "regular"), []byte("ok"), 0o644)
	if err := syscall.Mkfifo(filepath.Join(src, "d", "pipe"), 0o644); err != nil {
		t.Skip("mkfifo:", err)
	}
	j := &job{kind: jobCopy, src: localFS{}, dst: localFS{}, srcDir: src, dstDir: dst, names: []string{"d"}}
	if err := j.run(); err != nil { // would hang forever reading the FIFO before the fix
		t.Fatal(err)
	}
	if j.skipped.Load() != 1 {
		t.Fatalf("skipped = %d", j.skipped.Load())
	}
	if _, err := os.Stat(filepath.Join(dst, "d", "regular")); err != nil {
		t.Fatal(err)
	}
}
