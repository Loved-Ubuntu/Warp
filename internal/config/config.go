// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

// Package config loads and saves Warp's hosts, credential profiles and settings.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DefaultRepoURL is the repository the updater pulls from when none is configured.
var DefaultRepoURL = "https://github.com/Loved-Ubuntu/Warp.git"

// Profile is a reusable set of credentials (username, key, password).
type Profile struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	User    string `json:"user,omitempty"`
	KeyPath string `json:"key_path,omitempty"`
	// Secret is the password or key passphrase, encrypted (see vault.go).
	Secret string `json:"secret,omitempty"`
	// LegacyPassword is a plain-text password from an older version; it is
	// encrypted into Secret as soon as a master password is available.
	LegacyPassword string `json:"password,omitempty"`
}

// Host is an SSH destination. User, KeyPath and Secret override the profile.
type Host struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Address   string `json:"address"`
	Port      int    `json:"port,omitempty"`
	ProfileID string `json:"profile_id,omitempty"`
	User      string `json:"user,omitempty"`
	KeyPath   string `json:"key_path,omitempty"`
	Secret    string `json:"secret,omitempty"`
	// LegacyPassword: see Profile.LegacyPassword.
	LegacyPassword string `json:"password,omitempty"`
	ExtraArgs      string `json:"extra_args,omitempty"`
	// Folder groups the host in the list (empty: no folder).
	Folder string `json:"folder,omitempty"`
	// LastIP is the address a DNS name resolved to on the last connection.
	LastIP string `json:"last_ip,omitempty"`
	// LastUsed is when warp last connected to the host (unix seconds).
	LastUsed int64 `json:"last_used,omitempty"`
}

// Tunnel types.
const (
	TunnelLocal   = "local"   // ssh -L: a local port forwards to a target reached from the host
	TunnelRemote  = "remote"  // ssh -R: a port on the host forwards to a target reached from here
	TunnelDynamic = "dynamic" // ssh -D: a local SOCKS proxy through the host
)

// Tunnel is a saved port forward through one of the hosts.
type Tunnel struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	HostID     string `json:"host_id"`
	Type       string `json:"type"`
	BindAddr   string `json:"bind_addr,omitempty"`
	ListenPort int    `json:"listen_port"`
	TargetHost string `json:"target_host,omitempty"`
	TargetPort int    `json:"target_port,omitempty"`
	// Folder groups the tunnel in the list (empty: no folder).
	Folder string `json:"folder,omitempty"`
}

// Spec renders the forward in ssh's -L/-R/-D syntax.
func (t Tunnel) Spec() string {
	s := ""
	if t.BindAddr != "" {
		s = t.BindAddr + ":"
	}
	s += fmt.Sprint(t.ListenPort)
	if t.Type != TunnelDynamic {
		target := t.TargetHost
		if target == "" {
			target = "localhost"
		}
		s += fmt.Sprintf(":%s:%d", target, t.TargetPort)
	}
	return s
}

// Flag is the ssh flag for the tunnel type.
func (t Tunnel) Flag() string {
	switch t.Type {
	case TunnelRemote:
		return "-R"
	case TunnelDynamic:
		return "-D"
	default:
		return "-L"
	}
}

// Settings holds application-level options.
type Settings struct {
	// UpdateMethod is "release" (download the latest binary, the default) or "source".
	UpdateMethod string `json:"update_method,omitempty"`
	RepoURL      string `json:"repo_url,omitempty"`
	// Theme is the colour scheme of the interface (see ui.Themes).
	Theme     string `json:"theme,omitempty"`
	Branch    string `json:"branch,omitempty"`
	SourceDir string `json:"source_dir,omitempty"`
}

// Config is the whole persisted state.
type Config struct {
	Hosts    []Host    `json:"hosts"`
	Profiles []Profile `json:"profiles"`
	Tunnels  []Tunnel  `json:"tunnels"`
	// Folders and TunnelFolders list the folder names of each tab, so a
	// folder exists even while it is empty.
	Folders       []string `json:"folders,omitempty"`
	TunnelFolders []string `json:"tunnel_folders,omitempty"`
	Settings      Settings `json:"settings"`
	Vault         *Vault   `json:"vault,omitempty"`

	path string
	key  []byte // derived from the master password; only in memory
}

// Path returns the location of the config file.
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "warp", "config.json"), nil
}

// DefaultSourceDir is where the updater keeps its git checkout.
func DefaultSourceDir() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "warp", "src")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "warp", "src")
}

// Load reads the config file, returning an empty config when it does not exist yet.
func Load() (*Config, error) {
	p, err := Path()
	if err != nil {
		return nil, err
	}
	c := &Config{path: p}
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", p, err)
	}
	return c, nil
}

// FilePath is the file this config is saved to.
func (c *Config) FilePath() string { return c.path }

// Save writes the config atomically with owner-only permissions.
func (c *Config) Save() error {
	c.sort()
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

func (c *Config) sort() {
	sort.SliceStable(c.Hosts, func(i, j int) bool {
		return strings.ToLower(c.Hosts[i].Name) < strings.ToLower(c.Hosts[j].Name)
	})
	sort.SliceStable(c.Profiles, func(i, j int) bool {
		return strings.ToLower(c.Profiles[i].Name) < strings.ToLower(c.Profiles[j].Name)
	})
	sort.SliceStable(c.Tunnels, func(i, j int) bool {
		return strings.ToLower(c.Tunnels[i].Name) < strings.ToLower(c.Tunnels[j].Name)
	})
}

// RepoURL returns the configured repository or the default.
func (c *Config) RepoURL() string {
	if c.Settings.RepoURL != "" {
		return c.Settings.RepoURL
	}
	return DefaultRepoURL
}

// SourceDir returns the configured source checkout directory or the default.
func (c *Config) SourceDir() string {
	if c.Settings.SourceDir != "" {
		return ExpandHome(c.Settings.SourceDir)
	}
	return DefaultSourceDir()
}

// Profile returns the profile with the given id, or nil.
func (c *Config) Profile(id string) *Profile {
	for i := range c.Profiles {
		if c.Profiles[i].ID == id {
			return &c.Profiles[i]
		}
	}
	return nil
}

// HostByName finds a host by name, case-insensitively.
func (c *Config) HostByName(name string) *Host {
	for i := range c.Hosts {
		if strings.EqualFold(c.Hosts[i].Name, name) {
			return &c.Hosts[i]
		}
	}
	return nil
}

// HostsUsing counts hosts that reference a profile.
func (c *Config) HostsUsing(profileID string) int {
	n := 0
	for _, h := range c.Hosts {
		if h.ProfileID == profileID {
			n++
		}
	}
	return n
}

// DeleteProfile removes a profile and detaches it from any hosts.
func (c *Config) DeleteProfile(id string) {
	for i := range c.Hosts {
		if c.Hosts[i].ProfileID == id {
			c.Hosts[i].ProfileID = ""
		}
	}
	out := c.Profiles[:0]
	for _, p := range c.Profiles {
		if p.ID != id {
			out = append(out, p)
		}
	}
	c.Profiles = out
}

// DeleteHost removes a host.
func (c *Config) DeleteHost(id string) {
	out := c.Hosts[:0]
	for _, h := range c.Hosts {
		if h.ID != id {
			out = append(out, h)
		}
	}
	c.Hosts = out
}

// UpsertHost adds or replaces a host by ID.
func (c *Config) UpsertHost(h Host) {
	for i := range c.Hosts {
		if c.Hosts[i].ID == h.ID {
			c.Hosts[i] = h
			c.sort()
			return
		}
	}
	c.Hosts = append(c.Hosts, h)
	c.sort()
}

// UpsertProfile adds or replaces a profile by ID.
func (c *Config) UpsertProfile(p Profile) {
	for i := range c.Profiles {
		if c.Profiles[i].ID == p.ID {
			c.Profiles[i] = p
			c.sort()
			return
		}
	}
	c.Profiles = append(c.Profiles, p)
	c.sort()
}

// NewID returns a random identifier.
func NewID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ExpandHome replaces a leading ~ with the user's home directory.
func ExpandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// Host returns the host with the given id, or nil.
func (c *Config) Host(id string) *Host {
	for i := range c.Hosts {
		if c.Hosts[i].ID == id {
			return &c.Hosts[i]
		}
	}
	return nil
}

// TunnelByName finds a tunnel by name, case-insensitively.
func (c *Config) TunnelByName(name string) *Tunnel {
	for i := range c.Tunnels {
		if strings.EqualFold(c.Tunnels[i].Name, name) {
			return &c.Tunnels[i]
		}
	}
	return nil
}

// TunnelsUsing counts tunnels that go through a host.
func (c *Config) TunnelsUsing(hostID string) int {
	n := 0
	for _, t := range c.Tunnels {
		if t.HostID == hostID {
			n++
		}
	}
	return n
}

// UpsertTunnel adds or replaces a tunnel by ID.
func (c *Config) UpsertTunnel(t Tunnel) {
	for i := range c.Tunnels {
		if c.Tunnels[i].ID == t.ID {
			c.Tunnels[i] = t
			c.sort()
			return
		}
	}
	c.Tunnels = append(c.Tunnels, t)
	c.sort()
}

// DeleteTunnel removes a tunnel.
func (c *Config) DeleteTunnel(id string) {
	out := c.Tunnels[:0]
	for _, t := range c.Tunnels {
		if t.ID != id {
			out = append(out, t)
		}
	}
	c.Tunnels = out
}

// StateDir is where runtime state (tunnel pids and logs) lives.
func StateDir() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "warp")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "warp")
}
