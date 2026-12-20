// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package fm

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/sftp"

	"github.com/Loved-Ubuntu/Warp/internal/safe"
)

var errCanceled = errors.New("canceled")

type jobKind int

const (
	jobCopy jobKind = iota
	jobDelete
)

// job is a copy or delete running in the background; the UI polls its counters.
type job struct {
	kind   jobKind
	src    FS
	dst    FS
	srcDir string
	dstDir string
	names  []string

	total   atomic.Int64 // bytes (copy) or items (delete)
	done    atomic.Int64
	skipped atomic.Int64 // special files (devices, pipes, sockets) not copied
	cancel  atomic.Bool
	started time.Time

	mu      sync.Mutex
	current string
}

func (j *job) setCurrent(s string) {
	j.mu.Lock()
	j.current = s
	j.mu.Unlock()
}

func (j *job) Current() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.current
}

func (j *job) run() error {
	j.started = time.Now()
	for _, n := range j.names {
		if !safe.Name(n) {
			return fmt.Errorf("refusing unsafe file name %q", safe.Line(n))
		}
	}
	switch j.kind {
	case jobDelete:
		j.total.Store(int64(len(j.names)))
		for _, n := range j.names {
			if j.cancel.Load() {
				return errCanceled
			}
			j.setCurrent(n)
			if err := j.src.RemoveAll(j.src.Join(j.srcDir, n)); err != nil {
				return err
			}
			j.done.Add(1)
		}
		return nil
	default:
		for _, n := range j.names {
			j.measure(j.src.Join(j.srcDir, n), 0)
		}
		for _, n := range j.names {
			if err := j.copy(j.src.Join(j.srcDir, n), j.dst.Join(j.dstDir, n), 0); err != nil {
				return err
			}
		}
		return nil
	}
}

const maxDepth = 64 // guards against symlink loops

func (j *job) measure(p string, depth int) {
	e, err := j.src.Stat(p)
	if err != nil || depth > maxDepth {
		return
	}
	if !e.Dir {
		if e.Mode.IsRegular() {
			j.total.Add(e.Size)
		}
		return
	}
	children, _ := j.src.ReadDir(p)
	for _, c := range children {
		if safe.Name(c.Name) {
			j.measure(j.src.Join(p, c.Name), depth+1)
		}
	}
}

func (j *job) copy(src, dst string, depth int) error {
	if j.cancel.Load() {
		return errCanceled
	}
	if depth > maxDepth {
		return errors.New("directory tree too deep (symlink loop?): " + src)
	}
	e, err := j.src.Stat(src)
	if err != nil {
		return err
	}
	if !e.Dir {
		if !e.Mode.IsRegular() {
			j.skipped.Add(1) // reading a device or pipe could hang or never end
			return nil
		}
		return j.copyFile(src, dst, e)
	}
	if !exists(j.dst, dst) {
		if err := j.dst.Mkdir(dst); err != nil {
			return err
		}
	}
	children, err := j.src.ReadDir(src)
	if err != nil {
		return err
	}
	for _, c := range children {
		if !safe.Name(c.Name) {
			return fmt.Errorf("refusing unsafe file name %q in %s", safe.Line(c.Name), safe.Line(src))
		}
		if err := j.copy(j.src.Join(src, c.Name), j.dst.Join(dst, c.Name), depth+1); err != nil {
			return err
		}
	}
	_ = j.dst.Chmod(dst, e.Mode.Perm())
	return nil
}

func (j *job) copyFile(src, dst string, e Entry) error {
	j.setCurrent(e.Name)
	r, err := j.src.Open(src)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := j.dst.Create(dst)
	if err != nil {
		return err
	}

	switch {
	case isSFTP(w):
		// upload: let sftp pipeline the writes
		_, err = w.(*sftp.File).ReadFromWithConcurrency(&countingReader{r: r, j: j}, 0)
	case isSFTP(r):
		// download: let sftp pipeline the reads
		_, err = r.(*sftp.File).WriteTo(&countingWriter{w: w, j: j})
	default:
		_, err = io.Copy(&countingWriter{w: w, j: j}, r)
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return j.dst.Chmod(dst, e.Mode.Perm())
}

func isSFTP(v any) bool {
	_, ok := v.(*sftp.File)
	return ok
}

type countingReader struct {
	r io.Reader
	j *job
}

func (c *countingReader) Read(p []byte) (int, error) {
	if c.j.cancel.Load() {
		return 0, errCanceled
	}
	n, err := c.r.Read(p)
	c.j.done.Add(int64(n))
	return n, err
}

type countingWriter struct {
	w io.Writer
	j *job
}

func (c *countingWriter) Write(p []byte) (int, error) {
	if c.j.cancel.Load() {
		return 0, errCanceled
	}
	n, err := c.w.Write(p)
	c.j.done.Add(int64(n))
	return n, err
}
