// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package ui

import (
	"errors"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Loved-Ubuntu/Warp/internal/config"
)

const passwordHint = "not recommended, use an SSH key · encrypted with your master password"

// rawValue returns a field's text exactly as typed (passwords are not trimmed).
func rawValue(f *form, key string) string {
	if fl := f.field(key); fl != nil {
		return fl.input.Value()
	}
	return ""
}

// secretFromForm works out the stored (encrypted) password for a saved-password
// field: a typed value replaces it, ctrl+d removes it, otherwise it is kept.
// It returns config.ErrLocked when a new password needs the master password first.
func (m *Model) secretFromForm(f *form, key, current, legacy string) (secret, newLegacy string, err error) {
	if typed := rawValue(f, key); typed != "" {
		enc, err := m.cfg.Encrypt(typed)
		return enc, "", err
	}
	if f.removed(key) {
		return "", "", nil
	}
	return current, legacy, nil
}

// requestUnlock asks for the master password (creating one if none exists yet),
// then runs then. cancel runs if the user backs out; nil returns to the main screen.
// createReason, when given, replaces the default text shown when no master
// password exists yet.
func (m *Model) requestUnlock(reason string, then, cancel func(m *Model) tea.Cmd, createReason ...string) tea.Cmd {
	if m.cfg.Unlocked() {
		if m.cfg.HasPlaintext() {
			if err := m.cfg.EncryptPlaintext(); err == nil {
				m.save()
			}
		}
		if then != nil {
			return then(m)
		}
		return nil
	}

	var f *form
	if !m.cfg.HasVault() {
		f = newForm("Create a master password", []*field{
			passwordField("master", "Master password", "", "at least 8 characters · it cannot be recovered if you forget it"),
			passwordField("confirm", "Repeat", "", ""),
		}, func(m *Model, f *form) error {
			pw := rawValue(f, "master")
			if pw != rawValue(f, "confirm") {
				resetPasswords(f)
				return errors.New("the two passwords do not match")
			}
			if err := m.cfg.CreateVault(pw); err != nil {
				resetPasswords(f)
				return err
			}
			return m.afterUnlock()
		})
		reason = "Saved passwords are encrypted with a master password. Choose one now: it cannot be recovered if you forget it."
		if len(createReason) > 0 {
			reason = createReason[0]
		}
	} else {
		f = newForm("Unlock saved passwords", []*field{
			passwordField("master", "Master password", "", ""),
		}, func(m *Model, f *form) error {
			if err := m.cfg.Unlock(rawValue(f, "master")); err != nil {
				resetPasswords(f)
				return err
			}
			return m.afterUnlock()
		})
	}
	f.intro = reason
	f.after = then
	f.onCancel = cancel
	m.openForm(f)
	return nil
}

// resetPasswords clears a rejected master password and puts the cursor back.
func resetPasswords(f *form) {
	for _, fl := range f.fields {
		fl.input.SetValue("")
	}
	f.setFocus(0)
}

func (m *Model) afterUnlock() error {
	if m.cfg.HasPlaintext() {
		if err := m.cfg.EncryptPlaintext(); err != nil {
			return err
		}
		m.setStatus("Saved passwords are now encrypted", false)
	} else {
		m.setStatus("Unlocked", false)
	}
	return nil
}

// withHostUnlocked runs then right away, or after the master password when h needs it.
func (m *Model) withHostUnlocked(h config.Host, then func(m *Model) tea.Cmd) tea.Cmd {
	if !m.cfg.NeedsUnlock(h) {
		return then(m)
	}
	return m.requestUnlock("Enter your master password to use the saved password for "+h.Name+".", then, nil)
}

func (m *Model) openMasterPasswordForm() tea.Cmd {
	if !m.cfg.HasVault() {
		return m.requestUnlock("A master password encrypts the passwords warp saves.", func(m *Model) tea.Cmd {
			m.setStatus("Master password created", false)
			return nil
		}, nil)
	}
	return m.requestUnlock("Enter your current master password first.", func(m *Model) tea.Cmd {
		m.openForm(newForm("Change master password", []*field{
			passwordField("master", "New password", "", "at least 8 characters"),
			passwordField("confirm", "Repeat", "", ""),
		}, func(m *Model, f *form) error {
			pw := rawValue(f, "master")
			if pw != rawValue(f, "confirm") {
				return errors.New("the two passwords do not match")
			}
			if err := m.cfg.ChangeMaster(pw); err != nil {
				return err
			}
			m.setStatus("Master password changed", false)
			return nil
		}))
		return nil
	}, nil)
}
