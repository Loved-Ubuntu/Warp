// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package config

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Folders group hosts and tunnels in the list. One set of folder names is
// shared by both, so a folder such as "production" can hold hosts and tunnels.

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

// FolderNames returns every folder, including ones only referenced by hosts or tunnels, sorted.
func (c *Config) FolderNames() []string {
	seen := map[string]bool{}
	var out []string
	add := func(n string) {
		if n != "" && !seen[strings.ToLower(n)] {
			seen[strings.ToLower(n)] = true
			out = append(out, n)
		}
	}
	for _, f := range c.Folders {
		add(f)
	}
	for _, h := range c.Hosts {
		add(h.Folder)
	}
	for _, t := range c.Tunnels {
		add(t.Folder)
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}

// FolderExists reports whether a folder of that name (case-insensitive) exists.
func (c *Config) FolderExists(name string) bool {
	for _, f := range c.FolderNames() {
		if strings.EqualFold(f, name) {
			return true
		}
	}
	return false
}

// AddFolder creates an empty folder.
func (c *Config) AddFolder(name string) (string, error) {
	name, err := CleanFolderName(name)
	if err != nil {
		return "", err
	}
	if c.FolderExists(name) {
		return "", fmt.Errorf("a folder named %q already exists", name)
	}
	c.Folders = append(c.Folders, name)
	return name, nil
}

// RenameFolder renames a folder and moves its hosts and tunnels along.
func (c *Config) RenameFolder(old, name string) (string, error) {
	name, err := CleanFolderName(name)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(old, name) && c.FolderExists(name) {
		return "", fmt.Errorf("a folder named %q already exists", name)
	}
	for i := range c.Folders {
		if c.Folders[i] == old {
			c.Folders[i] = name
		}
	}
	if !contains(c.Folders, name) {
		c.Folders = append(c.Folders, name)
	}
	for i := range c.Hosts {
		if c.Hosts[i].Folder == old {
			c.Hosts[i].Folder = name
		}
	}
	for i := range c.Tunnels {
		if c.Tunnels[i].Folder == old {
			c.Tunnels[i].Folder = name
		}
	}
	return name, nil
}

// DeleteFolder removes a folder; its hosts and tunnels stay, outside any folder.
func (c *Config) DeleteFolder(name string) {
	out := c.Folders[:0]
	for _, f := range c.Folders {
		if f != name {
			out = append(out, f)
		}
	}
	c.Folders = out
	for i := range c.Hosts {
		if c.Hosts[i].Folder == name {
			c.Hosts[i].Folder = ""
		}
	}
	for i := range c.Tunnels {
		if c.Tunnels[i].Folder == name {
			c.Tunnels[i].Folder = ""
		}
	}
}

// FolderMembers counts the hosts and tunnels in a folder.
func (c *Config) FolderMembers(name string) (hosts, tunnels int) {
	for _, h := range c.Hosts {
		if h.Folder == name {
			hosts++
		}
	}
	for _, t := range c.Tunnels {
		if t.Folder == name {
			tunnels++
		}
	}
	return
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
