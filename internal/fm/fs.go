// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

// Package fm is a two-panel (Midnight Commander style) file manager:
// local files on the left, the remote host over SFTP on the right.
package fm

import (
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/pkg/sftp"

	"github.com/Loved-Ubuntu/Warp/internal/safe"
)

// Entry is one file or directory in a panel.
type Entry struct {
	Name    string
	Size    int64
	Mode    os.FileMode
	ModTime time.Time
	Dir     bool // a directory, or a symlink to one
	Link    bool
}

// FS is the minimal filesystem the panels and copy jobs need.
type FS interface {
	Label() string
	Start() (string, error)
	ReadDir(p string) ([]Entry, error)
	Stat(p string) (Entry, error)
	Mkdir(p string) error
	RemoveAll(p string) error
	Rename(from, to string) error
	Open(p string) (io.ReadCloser, error)
	Create(p string) (io.WriteCloser, error)
	Chmod(p string, m os.FileMode) error
	Join(elem ...string) string
	Dir(p string) string
	IsAbs(p string) bool
}

func entryFrom(fi os.FileInfo) Entry {
	return Entry{Name: fi.Name(), Size: fi.Size(), Mode: fi.Mode(), ModTime: fi.ModTime(), Dir: fi.IsDir(), Link: fi.Mode()&os.ModeSymlink != 0}
}

func exists(f FS, p string) bool {
	_, err := f.Stat(p)
	return err == nil
}

// ---------------------------------------------------------------- local

type localFS struct{}

func (localFS) Label() string { return "local" }

func (localFS) Start() (string, error) {
	if wd, err := os.Getwd(); err == nil {
		return wd, nil
	}
	return os.UserHomeDir()
}

func (localFS) ReadDir(p string) ([]Entry, error) {
	des, err := os.ReadDir(p)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(des))
	for _, de := range des {
		if !safe.Name(de.Name()) {
			continue
		}
		fi, err := de.Info()
		if err != nil {
			continue
		}
		e := entryFrom(fi)
		if e.Link {
			if st, err := os.Stat(filepath.Join(p, de.Name())); err == nil {
				e.Dir, e.Size = st.IsDir(), st.Size()
			}
		}
		out = append(out, e)
	}
	return out, nil
}

func (localFS) Stat(p string) (Entry, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return Entry{}, err
	}
	return entryFrom(fi), nil
}

func (localFS) Mkdir(p string) error                 { return os.Mkdir(p, 0o755) }
func (localFS) RemoveAll(p string) error             { return os.RemoveAll(p) }
func (localFS) Rename(a, b string) error             { return os.Rename(a, b) }
func (localFS) Open(p string) (io.ReadCloser, error) { return os.Open(p) }
func (localFS) Chmod(p string, m os.FileMode) error  { return os.Chmod(p, m) }
func (localFS) Join(elem ...string) string           { return filepath.Join(elem...) }
func (localFS) Dir(p string) string                  { return filepath.Dir(p) }
func (localFS) IsAbs(p string) bool                  { return filepath.IsAbs(p) }
func (localFS) Create(p string) (io.WriteCloser, error) {
	return os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
}

// ---------------------------------------------------------------- remote

type remoteFS struct {
	c     *sftp.Client
	label string
}

func (r remoteFS) Label() string { return r.label }

func (r remoteFS) Start() (string, error) { return r.c.Getwd() }

func (r remoteFS) ReadDir(p string) ([]Entry, error) {
	fis, err := r.c.ReadDir(p)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(fis))
	for _, fi := range fis {
		// A hostile server can send names like "x/.." that the sftp library
		// turns into ".."; using those as paths would escape the target directory.
		if !safe.Name(fi.Name()) {
			continue
		}
		e := entryFrom(fi)
		if e.Link {
			if st, err := r.c.Stat(path.Join(p, fi.Name())); err == nil {
				e.Dir, e.Size = st.IsDir(), st.Size()
			}
		}
		out = append(out, e)
	}
	return out, nil
}

func (r remoteFS) Stat(p string) (Entry, error) {
	fi, err := r.c.Stat(p)
	if err != nil {
		return Entry{}, err
	}
	return entryFrom(fi), nil
}

func (r remoteFS) Mkdir(p string) error     { return r.c.Mkdir(p) }
func (r remoteFS) RemoveAll(p string) error { return r.c.RemoveAll(p) }

func (r remoteFS) Rename(a, b string) error {
	if err := r.c.PosixRename(a, b); err != nil {
		var se *sftp.StatusError
		if errors.As(err, &se) && se.FxCode() == sftp.ErrSSHFxOpUnsupported {
			return r.c.Rename(a, b)
		}
		return err
	}
	return nil
}

func (r remoteFS) Open(p string) (io.ReadCloser, error) { return r.c.Open(p) }
func (r remoteFS) Create(p string) (io.WriteCloser, error) {
	return r.c.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC)
}
func (r remoteFS) Chmod(p string, m os.FileMode) error { return r.c.Chmod(p, m) }
func (remoteFS) Join(elem ...string) string            { return path.Join(elem...) }
func (remoteFS) Dir(p string) string                   { return path.Dir(p) }
func (remoteFS) IsAbs(p string) bool                   { return path.IsAbs(p) }
