// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package config

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Folders group hosts and tunnels in the list. Hosts and tunnels each have
// their own folders: a folder made on one tab never shows on the other.

// FolderKind says which list a folder belongs to.
type FolderKind int

const (
	HostFolders FolderKind = iota
	TunnelFolders
)

// CleanFolderName trims a folder name and checks it.
func CleanFolderName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", errors.New("folder name is required")
	case len([]rune(name)) > 40:
		return "", errors.New("folder name is too long (40 characters at most)")
	case strings.ContainsAny(name, "\x00\n\r\t"):
		return "", errors.New("folder name has invalid characters")
	}
	return name, nil
}

// list returns the stored folder list for a kind, so it can be changed.
func (c *Config) list(k FolderKind) *[]string {
	if k == TunnelFolders {
		return &c.TunnelFolders
	}
	return &c.Folders
}

// memberFolders points at the Folder field of every host or tunnel.
func (c *Config) memberFolders(k FolderKind) []*string {
	var out []*string
	if k == TunnelFolders {
		for i := range c.Tunnels {
			out = append(out, &c.Tunnels[i].Folder)
		}
		return out
	}
	for i := range c.Hosts {
		out = append(out, &c.Hosts[i].Folder)
	}
	return out
}

// FolderNames returns the folders of one kind, including ones only referenced by members, sorted.
func (c *Config) FolderNames(k FolderKind) []string {
	seen := map[string]bool{}
	var out []string
	add := func(n string) {
		if n != "" && !seen[strings.ToLower(n)] {
			seen[strings.ToLower(n)] = true
			out = append(out, n)
		}
	}
	for _, f := range *c.list(k) {
		add(f)
	}
	for _, f := range c.memberFolders(k) {
		add(*f)
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}

// FolderExists reports whether a folder of that name (case-insensitive) exists.
func (c *Config) FolderExists(k FolderKind, name string) bool {
	for _, f := range c.FolderNames(k) {
		if strings.EqualFold(f, name) {
			return true
		}
	}
	return false
}

// AddFolder creates an empty folder.
func (c *Config) AddFolder(k FolderKind, name string) (string, error) {
	name, err := CleanFolderName(name)
	if err != nil {
		return "", err
	}
	if c.FolderExists(k, name) {
		return "", fmt.Errorf("a folder named %q already exists", name)
	}
	l := c.list(k)
	*l = append(*l, name)
	return name, nil
}

// RenameFolder renames a folder and moves its members along.
func (c *Config) RenameFolder(k FolderKind, old, name string) (string, error) {
	name, err := CleanFolderName(name)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(old, name) && c.FolderExists(k, name) {
		return "", fmt.Errorf("a folder named %q already exists", name)
	}
	l := c.list(k)
	found := false
	for i := range *l {
		if (*l)[i] == old {
			(*l)[i], found = name, true
		}
	}
	if !found {
		*l = append(*l, name)
	}
	for _, f := range c.memberFolders(k) {
		if *f == old {
			*f = name
		}
	}
	return name, nil
}

// DeleteFolder removes a folder; its members stay, outside any folder.
func (c *Config) DeleteFolder(k FolderKind, name string) {
	l := c.list(k)
	out := (*l)[:0]
	for _, f := range *l {
		if f != name {
			out = append(out, f)
		}
	}
	*l = out
	for _, f := range c.memberFolders(k) {
		if *f == name {
			*f = ""
		}
	}
}

// FolderMembers counts the hosts or tunnels in a folder.
func (c *Config) FolderMembers(k FolderKind, name string) int {
	n := 0
	for _, f := range c.memberFolders(k) {
		if *f == name {
			n++
		}
	}
	return n
}
