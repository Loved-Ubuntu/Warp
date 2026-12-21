// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

// Package backup writes and reads encrypted exports of the whole config.
//
// An export holds every host, profile, tunnel, folder and setting, the saved
// passwords and optionally the SSH private keys the config points to. It is
// one JSON document encrypted with a password of its own (Argon2id +
// XChaCha20-Poly1305), so it can be imported on a machine with another
// master password. Nothing in it is ever written in plain text.
package backup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Loved-Ubuntu/Warp/internal/config"
	"github.com/Loved-Ubuntu/Warp/internal/safe"
)

const (
	formatName = "warp-export"
	formatVer  = 1
	maxKeySize = 64 << 10
	maxFile    = 32 << 20
)

type fileFormat struct {
	Format  string        `json:"format"`
	Version int           `json:"version"`
	Created string        `json:"created"`
	Sealed  config.Sealed `json:"sealed"`
}

// KeyFile is an SSH private key carried in an export.
type KeyFile struct {
	Path string `json:"path"` // as written in the config, e.g. ~/.ssh/id_ed25519
	Data []byte `json:"data"`
}

// Bundle is the decrypted content of an export.
type Bundle struct {
	Config  *config.Config `json:"config"`
	Keys    []KeyFile      `json:"keys,omitempty"`
	From    string         `json:"from_version,omitempty"`
	Created string         `json:"created,omitempty"`
}

// HasPasswords reports whether the bundle carries saved passwords.
func (b *Bundle) HasPasswords() bool {
	for _, h := range b.Config.Hosts {
		if h.LegacyPassword != "" {
			return true
		}
	}
	for _, p := range b.Config.Profiles {
		if p.LegacyPassword != "" {
			return true
		}
	}
	return false
}

// ExportResult describes what an export contains.
type ExportResult struct {
	Hosts, Profiles, Tunnels, Passwords, Keys int
	MissingKeys                               []string
}

func clone(c *config.Config) (*config.Config, error) {
	data, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	out := &config.Config{}
	return out, json.Unmarshal(data, out)
}

// Export encrypts the whole config with password. Saved passwords are
// decrypted into the (encrypted) export, so cfg must be unlocked when it has
// any: otherwise it returns config.ErrLocked.
func Export(cfg *config.Config, password string, includeKeys bool, version string) ([]byte, ExportResult, error) {
	var res ExportResult
	c, err := clone(cfg)
	if err != nil {
		return nil, res, err
	}
	c.Vault = nil
	for i := range c.Hosts {
		if s := c.Hosts[i].Secret; s != "" {
			pw, err := cfg.Decrypt(s)
			if err != nil {
				return nil, res, err
			}
			c.Hosts[i].Secret, c.Hosts[i].LegacyPassword = "", pw
		}
		if c.Hosts[i].LegacyPassword != "" {
			res.Passwords++
		}
	}
	for i := range c.Profiles {
		if s := c.Profiles[i].Secret; s != "" {
			pw, err := cfg.Decrypt(s)
			if err != nil {
				return nil, res, err
			}
			c.Profiles[i].Secret, c.Profiles[i].LegacyPassword = "", pw
		}
		if c.Profiles[i].LegacyPassword != "" {
			res.Passwords++
		}
	}
	b := Bundle{Config: c, From: version, Created: time.Now().UTC().Format(time.RFC3339)}
	if includeKeys {
		seen := map[string]bool{}
		var paths []string
		for _, h := range c.Hosts {
			paths = append(paths, h.KeyPath)
		}
		for _, p := range c.Profiles {
			paths = append(paths, p.KeyPath)
		}
		for _, p := range paths {
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			data, err := readKey(config.ExpandHome(p))
			if err != nil {
				res.MissingKeys = append(res.MissingKeys, p)
				continue
			}
			b.Keys = append(b.Keys, KeyFile{Path: p, Data: data})
		}
		res.Keys = len(b.Keys)
	}
	res.Hosts, res.Profiles, res.Tunnels = len(c.Hosts), len(c.Profiles), len(c.Tunnels)

	plain, err := json.Marshal(b)
	if err != nil {
		return nil, res, err
	}
	sealed, err := config.SealWithPassword(password, plain)
	if err != nil {
		return nil, res, err
	}
	out, err := json.MarshalIndent(fileFormat{Format: formatName, Version: formatVer, Created: b.Created, Sealed: sealed}, "", "  ")
	return out, res, err
}

func readKey(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxKeySize {
		return nil, errors.New("not a key file")
	}
	return os.ReadFile(path)
}

// WriteFile writes an export without ever replacing an existing file.
func WriteFile(path string, data []byte) error {
	path = config.ExpandHome(path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s already exists; choose another file name", path)
	}
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}

// Open decrypts an export.
func Open(data []byte, password string) (*Bundle, error) {
	var ff fileFormat
	if err := json.Unmarshal(data, &ff); err != nil || ff.Format != formatName {
		return nil, errors.New("this is not a warp export file")
	}
	if ff.Version != formatVer {
		return nil, fmt.Errorf("export format version %d is not supported by this warp; update warp first", ff.Version)
	}
	plain, err := config.OpenWithPassword(ff.Sealed, password)
	if err != nil {
		return nil, err
	}
	var b Bundle
	if err := json.Unmarshal(plain, &b); err != nil || b.Config == nil {
		return nil, errors.New("the export is damaged")
	}
	return &b, nil
}

// ReadFile reads and decrypts an export file.
func ReadFile(path, password string) (*Bundle, error) {
	f, err := os.Open(config.ExpandHome(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFile {
		return nil, errors.New("file is too large to be a warp export")
	}
	return Open(data, password)
}

// ImportResult describes what an import changed.
type ImportResult struct {
	Hosts, Profiles, Tunnels int // added (merge) or now present (replace)
	Skipped                  int // already present, kept as they were (merge)
	KeysWritten              []string
	Backup                   string // copy of the config from before the import
}

// Apply merges the bundle into cfg (or replaces cfg's content with it) and
// encrypts the imported passwords with cfg's master password. When the bundle
// has passwords cfg must be unlocked, else it returns config.ErrLocked before
// changing anything. The caller saves cfg afterwards.
func Apply(cfg *config.Config, b *Bundle, replace bool) (ImportResult, error) {
	var res ImportResult
	if b.HasPasswords() && !cfg.Unlocked() {
		return res, config.ErrLocked
	}
	in, err := clone(b.Config)
	if err != nil {
		return res, err
	}
	in.Vault = nil
	for i := range in.Hosts { // anything already encrypted belongs to another master password
		in.Hosts[i].Secret = ""
	}
	for i := range in.Profiles {
		in.Profiles[i].Secret = ""
	}

	if res.Backup, err = backupConfig(cfg.FilePath()); err != nil {
		return res, fmt.Errorf("back up the current config: %w", err)
	}
	if res.KeysWritten, err = restoreKeys(in, b.Keys); err != nil {
		return res, err
	}

	if replace {
		cfg.Hosts, cfg.Profiles, cfg.Tunnels = in.Hosts, in.Profiles, in.Tunnels
		cfg.Folders, cfg.TunnelFolders, cfg.Settings = in.Folders, in.TunnelFolders, in.Settings
		res.Hosts, res.Profiles, res.Tunnels = len(in.Hosts), len(in.Profiles), len(in.Tunnels)
	} else {
		merge(cfg, in, &res)
	}
	if cfg.Unlocked() { // imported passwords get this machine's master password
		if err := cfg.EncryptPlaintext(); err != nil {
			return res, err
		}
	}
	return res, nil
}

func merge(cfg, in *config.Config, res *ImportResult) {
	for _, p := range in.Profiles {
		if cfg.Profile(p.ID) != nil {
			res.Skipped++
			continue
		}
		for profileNameTaken(cfg, p.Name) {
			p.Name += " (imported)"
		}
		cfg.UpsertProfile(p)
		res.Profiles++
	}
	for _, h := range in.Hosts {
		if cfg.Host(h.ID) != nil {
			res.Skipped++
			continue
		}
		for cfg.HostByName(h.Name) != nil {
			h.Name += " (imported)"
		}
		cfg.UpsertHost(h)
		res.Hosts++
	}
	for _, t := range in.Tunnels {
		exists := false
		for _, x := range cfg.Tunnels {
			exists = exists || x.ID == t.ID
		}
		if exists {
			res.Skipped++
			continue
		}
		for cfg.TunnelByName(t.Name) != nil {
			t.Name += " (imported)"
		}
		cfg.UpsertTunnel(t)
		res.Tunnels++
	}
	for _, f := range in.Folders {
		if !cfg.FolderExists(config.HostFolders, f) {
			cfg.Folders = append(cfg.Folders, f)
		}
	}
	for _, f := range in.TunnelFolders {
		if !cfg.FolderExists(config.TunnelFolders, f) {
			cfg.TunnelFolders = append(cfg.TunnelFolders, f)
		}
	}
}

func profileNameTaken(cfg *config.Config, name string) bool {
	for _, p := range cfg.Profiles {
		if strings.EqualFold(p.Name, name) {
			return true
		}
	}
	return false
}

func backupConfig(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	dst := path + ".before-import-" + time.Now().Format("20060102-150405")
	return dst, os.WriteFile(dst, data, 0o600)
}

// restoreKeys writes the bundled keys. A key is only ever written inside
// ~/.ssh and never over an existing file, so an export from someone else
// cannot plant or replace files elsewhere. Where a key lands on another path,
// the imported config is pointed at it.
func restoreKeys(in *config.Config, keys []KeyFile) ([]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	sshDir := filepath.Join(home, ".ssh")
	var written []string
	for _, k := range keys {
		if len(k.Data) == 0 || len(k.Data) > maxKeySize {
			continue
		}
		target := filepath.Clean(config.ExpandHome(k.Path))
		if rel, err := filepath.Rel(sshDir, target); err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			base := filepath.Base(target)
			if !safe.Name(base) {
				base = "key"
			}
			target = filepath.Join(sshDir, "warp-imported", base)
		}
		if existing, err := os.ReadFile(target); err == nil {
			if bytes.Equal(existing, k.Data) {
				repoint(in, k.Path, target)
				continue // already there
			}
			target = freeName(target + ".imported")
		} else if !errors.Is(err, os.ErrNotExist) {
			target = freeName(target + ".imported")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return written, err
		}
		f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return written, fmt.Errorf("restore key %s: %w", safe.Line(k.Path), err)
		}
		_, werr := f.Write(k.Data)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return written, werr
		}
		repoint(in, k.Path, target)
		written = append(written, compactHome(target))
	}
	return written, nil
}

func freeName(base string) string {
	name := base
	for i := 2; ; i++ {
		if _, err := os.Lstat(name); errors.Is(err, os.ErrNotExist) {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
}

// repoint makes hosts and profiles that used old use the key at target.
func repoint(in *config.Config, old, target string) {
	p := compactHome(target)
	if p == old {
		return
	}
	for i := range in.Hosts {
		if in.Hosts[i].KeyPath == old {
			in.Hosts[i].KeyPath = p
		}
	}
	for i := range in.Profiles {
		if in.Profiles[i].KeyPath == old {
			in.Profiles[i].KeyPath = p
		}
	}
}

func compactHome(p string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home+string(os.PathSeparator)) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}
