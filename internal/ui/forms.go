// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package ui

import (
	"errors"
	"fmt"
	"strconv"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Loved-Ubuntu/Warp/internal/config"
	"github.com/Loved-Ubuntu/Warp/internal/sshx"
	"github.com/Loved-Ubuntu/Warp/internal/update"
)

// ---------------------------------------------------------------- forms

func (m *Model) openForm(f *form) {
	m.form = f
	m.screen = screenForm
}

func (m *Model) profileChoices() ([]string, []string) {
	labels := []string{"(none)"}
	values := []string{""}
	for _, p := range m.cfg.Profiles {
		labels = append(labels, p.Name)
		values = append(values, p.ID)
	}
	return labels, values
}

func (m *Model) openHostForm(existing *config.Host) {
	h := config.Host{ID: config.NewID()}
	title := "New host"
	if existing != nil {
		h = *existing
		title = "Edit host: " + h.Name
	}
	port := ""
	if h.Port != 0 {
		port = strconv.Itoa(h.Port)
	}
	labels, values := m.profileChoices()
	fields := []*field{
		textField("name", "Name", h.Name, "how it shows up in the list"),
		textField("address", "Address", h.Address, "hostname or IP"),
		textField("port", "Port", port, "default 22"),
		choiceField("profile", "Profile", "credentials to use (←/→ to change)", labels, values, h.ProfileID),
		textField("user", "Username", h.User, "overrides the profile"),
		keyPathField("key", "SSH key", h.KeyPath, "overrides the profile · ctrl+o or Browse to pick a file"),
		savedPasswordField("password", "Password", h.Secret != "" || h.LegacyPassword != "", "overrides the profile · "+passwordHint),
		textField("extra", "Extra ssh args", h.ExtraArgs, "e.g. -A -J bastion"),
	}
	m.openForm(newForm(title, fields, func(m *Model, f *form) error {
		h.Name = f.get("name")
		h.Address = f.get("address")
		if h.Name == "" {
			h.Name = h.Address
		}
		if err := sshx.ValidateTarget(h.Address, f.get("user")); err != nil {
			return err
		}
		if other := m.cfg.HostByName(h.Name); other != nil && other.ID != h.ID {
			return fmt.Errorf("a host named %q already exists", h.Name)
		}
		h.Port = 0
		if p := f.get("port"); p != "" {
			n, err := strconv.Atoi(p)
			if err != nil || n < 1 || n > 65535 {
				return errors.New("port must be a number between 1 and 65535")
			}
			h.Port = n
		}
		h.ProfileID = f.get("profile")
		h.User = f.get("user")
		h.KeyPath = f.get("key")
		secret, legacy, err := m.secretFromForm(f, "password", h.Secret, h.LegacyPassword)
		if err != nil {
			return err
		}
		h.Secret, h.LegacyPassword = secret, legacy
		h.ExtraArgs = f.get("extra")
		m.cfg.UpsertHost(h)
		for i := range m.cfg.Hosts {
			if m.cfg.Hosts[i].ID == h.ID {
				m.selectIndex(tabHosts, i)
			}
		}
		return nil
	}))
}

func (m *Model) openProfileForm(existing *config.Profile) {
	p := config.Profile{ID: config.NewID()}
	title := "New profile"
	if existing != nil {
		p = *existing
		title = "Edit profile: " + p.Name
	}
	fields := []*field{
		textField("name", "Name", p.Name, "e.g. work, homelab"),
		textField("user", "Username", p.User, ""),
		keyPathField("key", "SSH key", p.KeyPath, "e.g. ~/.ssh/id_ed25519 · ctrl+o or Browse to pick a file"),
		savedPasswordField("password", "Password", p.Secret != "" || p.LegacyPassword != "", passwordHint),
	}
	m.openForm(newForm(title, fields, func(m *Model, f *form) error {
		p.Name = f.get("name")
		if p.Name == "" {
			return errors.New("name is required")
		}
		if err := sshx.ValidateTarget("x", f.get("user")); err != nil {
			return err
		}
		p.User = f.get("user")
		p.KeyPath = f.get("key")
		secret, legacy, err := m.secretFromForm(f, "password", p.Secret, p.LegacyPassword)
		if err != nil {
			return err
		}
		p.Secret, p.LegacyPassword = secret, legacy
		m.cfg.UpsertProfile(p)
		for i := range m.cfg.Profiles {
			if m.cfg.Profiles[i].ID == p.ID {
				m.selectIndex(tabProfiles, i)
			}
		}
		return nil
	}))
}

func parsePort(s string, required bool, what string) (int, error) {
	if s == "" && !required {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("%s must be a number between 1 and 65535", what)
	}
	return n, nil
}

func (m *Model) openTunnelForm(existing *config.Tunnel) {
	t := config.Tunnel{ID: config.NewID(), Type: config.TunnelLocal, BindAddr: "127.0.0.1", TargetHost: "localhost"}
	title := "New tunnel"
	if existing != nil {
		t = *existing
		title = "Edit tunnel: " + t.Name
	}
	if len(m.cfg.Hosts) == 0 {
		m.setStatus("Add a host first: a tunnel runs through one of your hosts", true)
		return
	}
	var hostLabels, hostIDs []string
	for _, h := range m.cfg.Hosts {
		hostLabels = append(hostLabels, h.Name+"  ("+h.Address+")")
		hostIDs = append(hostIDs, h.ID)
	}
	port := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	fields := []*field{
		textField("name", "Name", t.Name, "e.g. postgres-prod"),
		choiceField("host", "Via host", "the ssh server the tunnel goes through (←/→ to change)", hostLabels, hostIDs, t.HostID),
		choiceField("type", "Type", "←/→ to change",
			[]string{"Local   -L  local port → target (via host)", "Remote  -R  port on host → target (from here)", "Dynamic -D  local SOCKS proxy"},
			[]string{config.TunnelLocal, config.TunnelRemote, config.TunnelDynamic}, t.Type),
		textField("bind", "Bind address", t.BindAddr, "where the port listens; 127.0.0.1 = this machine only (Remote: on the host)"),
		textField("listen", "Listen port", port(t.ListenPort), "the port that gets opened"),
		textField("thost", "Target host", t.TargetHost, "where connections go (Local: as seen from the host; Remote: from here). Unused for Dynamic"),
		textField("tport", "Target port", port(t.TargetPort), "unused for Dynamic"),
	}
	wasRunning := m.running[t.ID]
	m.openForm(newForm(title, fields, func(m *Model, f *form) error {
		t.Name = f.get("name")
		if t.Name == "" {
			return errors.New("name is required")
		}
		if other := m.cfg.TunnelByName(t.Name); other != nil && other.ID != t.ID {
			return fmt.Errorf("a tunnel named %q already exists", t.Name)
		}
		t.HostID = f.get("host")
		t.Type = f.get("type")
		t.BindAddr = f.get("bind")
		var err error
		if t.ListenPort, err = parsePort(f.get("listen"), true, "listen port"); err != nil {
			return err
		}
		t.TargetHost = f.get("thost")
		if t.Type == config.TunnelDynamic {
			t.TargetPort = 0
		} else if t.TargetPort, err = parsePort(f.get("tport"), true, "target port"); err != nil {
			return err
		}
		m.cfg.UpsertTunnel(t)
		for i := range m.cfg.Tunnels {
			if m.cfg.Tunnels[i].ID == t.ID {
				m.selectIndex(tabTunnels, i)
			}
		}
		if wasRunning {
			m.setStatus("Saved. The tunnel is still running with the old settings: stop and start it to apply.", false)
		}
		return nil
	}))
}

func (m *Model) openSettingsForm() {
	s := m.cfg.Settings
	fields := []*field{
		choiceField("method", "Update method", "←/→ to change",
			[]string{"Download the latest release (recommended)", "Build from source (needs git and Go)"},
			[]string{update.MethodRelease, update.MethodSource}, s.UpdateMethod),
		textField("repo", "Repository", s.RepoURL, "default "+config.DefaultRepoURL),
		textField("branch", "Branch", s.Branch, "source builds only · empty = repository default"),
		textField("src", "Source dir", s.SourceDir, "source builds only · default "+config.DefaultSourceDir()),
	}
	m.openForm(newForm("Update settings", fields, func(m *Model, f *form) error {
		m.cfg.Settings.UpdateMethod = f.get("method")
		m.cfg.Settings.RepoURL = f.get("repo")
		m.cfg.Settings.Branch = f.get("branch")
		m.cfg.Settings.SourceDir = f.get("src")
		if m.cfg.Settings.UpdateMethod == update.MethodRelease {
			if _, err := update.ReleaseURL(m.cfg.RepoURL()); err != nil {
				return err
			}
		}
		return nil
	}))
}

func (m *Model) openThemeForm() {
	var labels, ids []string
	for _, t := range Themes {
		labels = append(labels, t.Label)
		ids = append(ids, t.ID)
	}
	saved := m.cfg.Settings.Theme
	f := newForm("Theme", []*field{
		choiceField("theme", "Colour", "←/→ to preview · enter to keep · esc to cancel", labels, ids, currentTheme.ID),
	}, func(m *Model, f *form) error {
		m.cfg.Settings.Theme = f.get("theme")
		applyTheme(m.cfg.Settings.Theme)
		m.setStatus("Theme: "+currentTheme.Label, false)
		return nil
	})
	f.onChange = func(f *form) { applyTheme(f.get("theme")) }
	f.onCancel = func(m *Model) tea.Cmd {
		applyTheme(saved)
		return nil
	}
	m.openForm(f)
}

func (m Model) updateForm(msg tea.Msg) (tea.Model, tea.Cmd) {
	res, cmd := m.form.update(msg)
	if res == formContinue && m.form.onChange != nil {
		m.form.onChange(m.form)
	}
	switch res {
	case formBrowse:
		if fl := m.form.focused(); fl != nil {
			m.picker = newPicker(fl.input.Value())
			m.picker.move(0, m.pickerHeight())
			m.screen = screenPicker
		}
	case formCancel:
		f := m.form
		m.form, m.screen = nil, screenMain
		if f.onCancel != nil {
			return m, f.onCancel(&m)
		}
	case formSave:
		return m, m.submitForm()
	}
	return m, cmd
}

// submitForm runs the open form's save. If it needs the master password, that
// is asked for first and the save is retried.
func (m *Model) submitForm() tea.Cmd {
	f := m.form
	m.setStatus("Saved", false) // onSave may replace this with something more specific
	if err := f.onSave(m, f); err != nil {
		m.setStatus("", false)
		if errors.Is(err, config.ErrLocked) {
			back := func(m *Model) tea.Cmd {
				m.form, m.screen = f, screenForm
				return nil
			}
			return m.requestUnlock("Saving this password needs your master password.", func(m *Model) tea.Cmd {
				back(m)
				return m.submitForm()
			}, back)
		}
		f.err = err.Error()
		return nil
	}
	m.form, m.screen = nil, screenMain
	m.save()
	m.clampCursor()
	if f.after != nil {
		return f.after(m)
	}
	return nil
}

func (m Model) pickerHeight() int {
	h := m.height - 16
	if h < 3 {
		h = 3
	}
	return h
}

func (m Model) updatePicker(msg tea.Msg) (tea.Model, tea.Cmd) {
	res, path := m.picker.update(msg, m.pickerHeight())
	switch res {
	case pickSelected:
		if fl := m.form.focused(); fl != nil {
			fl.input.SetValue(path)
			fl.input.CursorEnd()
		}
		m.picker, m.screen = nil, screenForm
	case pickCancel:
		m.picker, m.screen = nil, screenForm
	}
	return m, nil
}
