// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Loved-Ubuntu/Warp/internal/backup"
	"github.com/Loved-Ubuntu/Warp/internal/tunnel"
)

// DefaultExportPath is a new file name in the home folder.
func DefaultExportPath() string {
	home, _ := os.UserHomeDir()
	base := filepath.Join(home, "warp-export-"+time.Now().Format("2006-01-02"))
	p := base + ".warp"
	for i := 2; ; i++ {
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return compactHome(p)
		}
		p = fmt.Sprintf("%s-%d.warp", base, i)
	}
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func (m *Model) openExportForm() {
	f := newForm("Export config", []*field{
		fileField("file", "Export to", DefaultExportPath(), "a new file; an existing file is never overwritten"),
		choiceField("keys", "SSH keys", "include the private keys your hosts and profiles use, so one file moves everything",
			[]string{"Include private keys", "Leave keys out"}, []string{"yes", "no"}, "yes"),
		passwordField("pw", "Password", "", "at least 8 characters · needed to import · it cannot be recovered"),
		passwordField("pw2", "Repeat", "", ""),
	}, func(m *Model, f *form) error {
		pw := rawValue(f, "pw")
		if pw != rawValue(f, "pw2") {
			return errors.New("the two passwords do not match")
		}
		data, res, err := backup.Export(m.cfg, pw, f.get("keys") == "yes", m.version)
		if err != nil {
			return err
		}
		path := f.get("file")
		if err := backup.WriteFile(path, data); err != nil {
			return err
		}
		msg := fmt.Sprintf("Exported %s, %s, %s, %s and %s to %s",
			plural(res.Hosts, "host"), plural(res.Profiles, "profile"), plural(res.Tunnels, "tunnel"),
			plural(res.Passwords, "password"), plural(res.Keys, "key"), path)
		if len(res.MissingKeys) > 0 {
			msg += " (key files not found: " + strings.Join(res.MissingKeys, ", ") + ")"
		}
		m.setStatus(msg, false)
		return nil
	})
	f.intro = "Saves every host, profile, tunnel, folder, setting and saved password to one file, encrypted with the password below. Import it with Settings → Import config."
	f.lockedReason = "Exporting your saved passwords needs your master password."
	m.openForm(f)
}

func (m *Model) openImportForm() {
	mode := choiceField("mode", "Mode", "",
		[]string{"Merge: add what is missing", "Replace everything"}, []string{"merge", "replace"}, "merge")
	mode.hintFn = func(f *form) string {
		if f.get("mode") == "replace" {
			return "your hosts, profiles, tunnels, folders and settings become the imported ones"
		}
		return "adds hosts, profiles, tunnels and folders you do not have yet; keeps yours"
	}
	f := newForm("Import config", []*field{
		fileField("file", "Import from", "", "a .warp file made with Export config"),
		passwordField("pw", "Password", "", "the password chosen when exporting"),
		mode,
	}, func(m *Model, f *form) error {
		path := f.get("file")
		if path == "" {
			return errors.New("choose the file to import")
		}
		b, err := backup.ReadFile(path, rawValue(f, "pw"))
		if err != nil {
			return err
		}
		res, err := backup.Apply(m.cfg, b, f.get("mode") == "replace")
		if err != nil {
			return err
		}
		m.afterImport()
		msg := fmt.Sprintf("Imported %s, %s and %s", plural(res.Hosts, "host"), plural(res.Profiles, "profile"), plural(res.Tunnels, "tunnel"))
		if res.Skipped > 0 {
			msg += fmt.Sprintf(" (%d already here, kept)", res.Skipped)
		}
		if len(res.KeysWritten) > 0 {
			msg += "; keys: " + strings.Join(res.KeysWritten, ", ")
		}
		if res.Backup != "" {
			msg += "; previous config saved as " + compactHome(res.Backup)
		}
		m.setStatus(msg, false)
		return nil
	})
	f.intro = "Only import files you made yourself: an export can contain hosts and settings that run commands when you connect or update."
	f.lockedReason = "Imported passwords are encrypted with your master password."
	m.openForm(f)
}

// afterImport stops tunnels that no longer exist and applies the imported theme.
func (m *Model) afterImport() {
	keep := map[string]bool{}
	for _, t := range m.cfg.Tunnels {
		keep[t.ID] = true
	}
	for id, up := range m.running {
		if up && !keep[id] {
			_ = tunnel.Stop(id)
			delete(m.running, id)
		}
	}
	applyTheme(m.cfg.Settings.Theme)
	m.refreshTunnels()
	for t := range m.cursor {
		m.cursor[t], m.offset[t] = 0, 0
	}
}
