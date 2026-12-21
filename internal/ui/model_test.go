// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"

	"github.com/Loved-Ubuntu/Warp/internal/config"
)

func testModel(t *testing.T) Model {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir()))
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.UpsertProfile(config.Profile{ID: "p1", Name: "work", User: "deploy"})
	cfg.UpsertHost(config.Host{ID: "h1", Name: "alpha", Address: "10.0.0.1", ProfileID: "p1"})
	cfg.UpsertHost(config.Host{ID: "h2", Name: "beta", Address: "10.0.0.2", Port: 2222})
	zone.NewGlobal()
	m, _ := newModel(cfg, "test").Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return m.(Model)
}

// click renders the view (so zones are registered) and clicks the centre of a zone.
func click(t *testing.T, m Model, id string) Model {
	t.Helper()
	m.View()
	time.Sleep(50 * time.Millisecond) // bubblezone indexes zones asynchronously
	z := zone.Get(id)
	if z == nil || z.IsZero() {
		t.Fatalf("zone %q not found", id)
	}
	msg := tea.MouseMsg{X: (z.StartX + z.EndX) / 2, Y: z.StartY, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease}
	out, _ := m.Update(msg)
	return out.(Model)
}

func key(m Model, k tea.KeyType) Model {
	out, _ := m.Update(tea.KeyMsg{Type: k})
	return out.(Model)
}

func TestMouseTabsAndRows(t *testing.T) {
	m := testModel(t)
	m = click(t, m, "tab-2")
	if m.tab != tabProfiles {
		t.Fatalf("tab = %d, want profiles", m.tab)
	}
	m = click(t, m, "tab-0")
	m = click(t, m, "item-1")
	if m.cursor[tabHosts] != 1 {
		t.Fatalf("cursor = %d, want 1", m.cursor[tabHosts])
	}
	m = click(t, m, "btn-edit")
	if m.screen != screenForm || m.form.get("name") != "beta" {
		t.Fatalf("expected edit form for beta, got screen %d", m.screen)
	}
	m = click(t, m, "form-cancel")
	if m.screen != screenMain {
		t.Fatal("cancel did not close the form")
	}
}

func TestKeyboardAddProfile(t *testing.T) {
	m := testModel(t)
	m = key(m, tea.KeyRight)
	m = key(m, tea.KeyRight)
	out, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	m = out.(Model)
	for _, r := range "home" {
		out, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = out.(Model)
	}
	m = key(m, tea.KeyCtrlS)
	if m.screen != screenMain || len(m.cfg.Profiles) != 2 {
		t.Fatalf("profile not saved: screen=%d profiles=%d", m.screen, len(m.cfg.Profiles))
	}
	reloaded, _ := config.Load()
	if len(reloaded.Profiles) != 2 {
		t.Fatalf("profile not persisted")
	}
}

func TestDeleteHostConfirm(t *testing.T) {
	m := testModel(t)
	out, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	m = out.(Model)
	if m.screen != screenConfirm {
		t.Fatal("expected confirm dialog")
	}
	m = click(t, m, "confirm-yes")
	if len(m.cfg.Hosts) != 1 || m.cfg.Hosts[0].Name != "beta" {
		t.Fatalf("alpha not deleted: %+v", m.cfg.Hosts)
	}
}

func TestKeyPicker(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ssh := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(ssh, 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(ssh, "id_ed25519"), []byte("-----BEGIN OPENSSH PRIVATE KEY-----\n"), 0o600)
	os.WriteFile(filepath.Join(ssh, "id_ed25519.pub"), []byte("ssh-ed25519 AAAA test\n"), 0o644)
	os.WriteFile(filepath.Join(ssh, "known_hosts"), []byte("x\n"), 0o644)

	m := testModel(t)
	m = key(m, tea.KeyRight)
	m = key(m, tea.KeyRight)
	out, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	m = out.(Model)
	m = key(m, tea.KeyDown)
	m = key(m, tea.KeyDown) // SSH key field
	m = click(t, m, "browse-2")
	if m.screen != screenPicker {
		t.Fatalf("picker not open, screen=%d", m.screen)
	}
	if e := m.picker.entries[m.picker.cursor]; e.name != "id_ed25519" || !e.key {
		t.Fatalf("cursor on %+v, want the private key", e)
	}
	m = key(m, tea.KeyEnter)
	if m.screen != screenForm || m.form.get("key") != "~/.ssh/id_ed25519" {
		t.Fatalf("key not filled in: screen=%d value=%q", m.screen, m.form.get("key"))
	}

	// a public key needs a second Enter
	m = key(m, tea.KeyCtrlO)
	for m.picker.entries[m.picker.cursor].name != "id_ed25519.pub" {
		m = key(m, tea.KeyDown)
	}
	m = key(m, tea.KeyEnter)
	if m.screen != screenPicker || m.picker.warn == "" {
		t.Fatal("expected a warning for the public key")
	}
	m = key(m, tea.KeyEnter)
	if m.form.get("key") != "~/.ssh/id_ed25519.pub" {
		t.Fatalf("value = %q", m.form.get("key"))
	}
}

func typeText(m Model, s string) Model {
	for _, r := range s {
		out, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = out.(Model)
	}
	return m
}

func TestSearch(t *testing.T) {
	m := testModel(t)
	m = key(m, tea.KeyCtrlR)
	if !m.searching {
		t.Fatal("ctrl+r did not start search")
	}
	// "a" and "d" would normally add/delete; while searching they are text
	m = typeText(m, "2222")
	if h := m.selectedHost(); h == nil || h.Name != "beta" || m.itemCount(tabHosts) != 1 {
		t.Fatalf("filter on port: selected %+v, %d visible", h, m.itemCount(tabHosts))
	}
	m = key(m, tea.KeyEsc)
	if m.searching || m.itemCount(tabHosts) != 2 {
		t.Fatal("esc did not clear the search")
	}
	m = key(m, tea.KeyCtrlR)
	m = typeText(m, "work alpha") // profile name + host name, both must match
	if h := m.selectedHost(); h == nil || h.Name != "alpha" {
		t.Fatalf("multi-word filter selected %+v", h)
	}
	m = key(m, tea.KeyCtrlR) // stop typing, keep the filter
	if m.searching || m.query[tabHosts] == "" {
		t.Fatal("ctrl+r should leave the filter in place")
	}
	out, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("e")})
	if m = out.(Model); m.screen != screenForm || m.form.get("name") != "alpha" {
		t.Fatal("e should edit the filtered selection")
	}
}

func TestTunnelForm(t *testing.T) {
	m := testModel(t)
	m = key(m, tea.KeyRight) // Tunnels
	out, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	m = out.(Model)
	m = typeText(m, "db")
	m = key(m, tea.KeyDown) // type
	m = key(m, tea.KeyDown) // through server
	m = key(m, tea.KeyRight)
	m = key(m, tea.KeyDown) // local port
	m = typeText(m, "15432")
	m = key(m, tea.KeyDown) // service host
	m = key(m, tea.KeyDown) // service port
	m = typeText(m, "5432")
	m = key(m, tea.KeyCtrlS)
	if m.screen != screenMain || len(m.cfg.Tunnels) != 1 {
		t.Fatalf("tunnel not saved (screen %d, err %q)", m.screen, func() string {
			if m.form != nil {
				return m.form.err
			}
			return ""
		}())
	}
	tn := m.cfg.Tunnels[0]
	if tn.Spec() != "127.0.0.1:15432:localhost:5432" || tn.Flag() != "-L" || tn.HostID != "h2" {
		t.Fatalf("tunnel = %+v spec %s", tn, tn.Spec())
	}
}

func TestHostColumnsFit(t *testing.T) {
	for _, w := range []int{70, 80, 100, 160} {
		m := testModel(t)
		out, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: 30})
		m = out.(Model)
		m.cfg.Hosts[0].LastIP = "172.16.32.40"
		m.cfg.Hosts[0].LastUsed = time.Now().Add(-5 * time.Minute).Unix()
		rows, header, _ := m.rows()
		if lipgloss.Width(header) > w {
			t.Errorf("width %d: header is %d wide", w, lipgloss.Width(header))
		}
		if !strings.Contains(header, "LAST IP") || !strings.Contains(header, "LAST USED") {
			t.Errorf("width %d: header %q misses columns", w, header)
		}
		if !strings.Contains(rows[0].text, "172.16.32.40") || !strings.Contains(rows[0].text, "5m ago") {
			t.Errorf("width %d: row %q misses last IP / last used", w, rows[0].text)
		}
	}
}

func TestSavePasswordAsksForMasterPassword(t *testing.T) {
	m := testModel(t)
	m = key(m, tea.KeyRight)
	m = key(m, tea.KeyRight) // Profiles
	out, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("e")})
	m = out.(Model)
	for i := 0; i < 3; i++ {
		m = key(m, tea.KeyDown) // password field
	}
	m = typeText(m, "pa ss ") // spaces are kept in passwords
	m = key(m, tea.KeyCtrlS)
	if m.screen != screenForm || m.form.title != "Create a master password" {
		t.Fatalf("expected master password form, got %q", m.form.title)
	}
	m = typeText(m, "mastermaster")
	m = key(m, tea.KeyDown)
	m = typeText(m, "mastermaster")
	m = key(m, tea.KeyCtrlS)
	if m.screen != screenMain {
		t.Fatalf("screen %d, form %+v", m.screen, m.form)
	}
	p := m.cfg.Profiles[0]
	if p.Secret == "" || p.LegacyPassword != "" {
		t.Fatalf("password not encrypted: %+v", p)
	}
	raw, _ := os.ReadFile(m.cfg.FilePath())
	if strings.Contains(string(raw), "pa ss") {
		t.Fatal("plain text password on disk")
	}
	if pw, _ := m.cfg.HostPassword(m.cfg.Hosts[0]); pw != "pa ss " {
		t.Fatalf("alpha's profile password = %q", pw)
	}

	// editing again shows no password, keeps it, and ctrl+d removes it
	out, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("e")})
	m = out.(Model)
	if v := m.form.field("password").input.Value(); v != "" {
		t.Fatalf("saved password shown in form: %q", v)
	}
	m = key(m, tea.KeyCtrlS)
	if m.cfg.Profiles[0].Secret != p.Secret {
		t.Fatal("password changed by saving without typing")
	}
	out, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("e")})
	m = out.(Model)
	for i := 0; i < 3; i++ {
		m = key(m, tea.KeyDown)
	}
	m = key(m, tea.KeyCtrlD)
	m = key(m, tea.KeyCtrlS)
	if m.cfg.Profiles[0].Secret != "" {
		t.Fatal("ctrl+d did not remove the password")
	}
}

func TestUnlockFormEnterAndRetry(t *testing.T) {
	m := testModel(t)
	if err := m.cfg.CreateVault("mastermaster"); err != nil {
		t.Fatal(err)
	}
	enc, _ := m.cfg.Encrypt("pw")
	m.cfg.Hosts[0].Secret = enc
	m.cfg.Save()
	cfg, _ := config.Load() // a fresh, locked config, as after a restart
	m.cfg = cfg

	done := false
	m.requestUnlock("unlock please", func(m *Model) tea.Cmd { done = true; return nil }, nil)
	if m.form == nil || m.form.title != "Unlock saved passwords" {
		t.Fatal("no unlock form")
	}
	m = typeText(m, "wrong")
	m = key(m, tea.KeyEnter) // Enter on the only field submits
	if m.form == nil || m.form.err == "" {
		t.Fatal("wrong password not reported")
	}
	if v := m.form.field("master").input.Value(); v != "" {
		t.Fatalf("rejected password left in the field: %q", v)
	}
	m = typeText(m, "mastermaster")
	m = key(m, tea.KeyEnter)
	if !done || !m.cfg.Unlocked() || m.screen != screenMain {
		t.Fatalf("not unlocked: done=%v unlocked=%v screen=%d", done, m.cfg.Unlocked(), m.screen)
	}
}

func TestThemePreviewSaveCancel(t *testing.T) {
	m := testModel(t)
	defer applyTheme("")
	if currentTheme.ID != "purple" {
		t.Fatalf("default theme %q", currentTheme.ID)
	}
	m.openThemeForm()
	m = key(m, tea.KeyRight) // preview blue
	if currentTheme.ID != "blue" || buttonActiveStyle.GetBackground() != Themes[1].Fill {
		t.Fatalf("no live preview: %q", currentTheme.ID)
	}
	m = key(m, tea.KeyEsc) // cancel restores
	if currentTheme.ID != "purple" || m.cfg.Settings.Theme != "" {
		t.Fatalf("cancel did not restore: %q / %q", currentTheme.ID, m.cfg.Settings.Theme)
	}

	m.openThemeForm()
	for m.form.get("theme") != "amber" {
		m = key(m, tea.KeyRight)
	}
	m = key(m, tea.KeyEnter)
	if currentTheme.ID != "amber" || m.cfg.Settings.Theme != "amber" {
		t.Fatalf("not saved: %q / %q", currentTheme.ID, m.cfg.Settings.Theme)
	}
	reloaded, _ := config.Load()
	if reloaded.Settings.Theme != "amber" {
		t.Fatal("theme not persisted")
	}
	applyTheme("purple")
	newModel(reloaded, "test")
	if currentTheme.ID != "amber" {
		t.Fatal("theme not applied at start")
	}
	// the update settings form must keep the theme
	m.openSettingsForm()
	m = key(m, tea.KeyCtrlS)
	if m.cfg.Settings.Theme != "amber" {
		t.Fatal("saving update settings lost the theme")
	}
}

func press(m Model, k string) Model {
	out, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
	return out.(Model)
}

func rowTexts(m Model) []string {
	rows, _, _ := m.rows()
	var out []string
	for _, r := range rows {
		out = append(out, strings.TrimSpace(r.text))
	}
	return out
}

func TestFolders(t *testing.T) {
	m := testModel(t) // hosts alpha (profile work), beta (port 2222)
	m.cfg.UpsertHost(config.Host{ID: "h3", Name: "gamma", Address: "10.0.0.3"})

	// N creates a folder; a on it adds a host straight into it
	m = press(m, "N")
	m = typeText(m, "production")
	m = key(m, tea.KeyEnter)
	if name, ok := m.selectedFolder(); !ok || name != "production" {
		t.Fatalf("new folder not selected: %v %q", ok, name)
	}
	m = press(m, "a")
	if m.form.get("folder") != "production" {
		t.Fatalf("add in folder: folder = %q", m.form.get("folder"))
	}
	m = typeText(m, "db1")
	m = key(m, tea.KeyDown)
	m = typeText(m, "db1.example.com")
	m = key(m, tea.KeyCtrlS)
	// move beta into the folder through its edit form
	m.selectIndex(tabHosts, 1) // beta
	m = press(m, "e")
	for m.form.focused().key != "folder" {
		m = key(m, tea.KeyDown)
	}
	m = key(m, tea.KeyRight)
	m = key(m, tea.KeyCtrlS)
	if m.cfg.HostByName("beta").Folder != "production" {
		t.Fatal("beta not moved into the folder")
	}

	rows := rowTexts(m)
	if len(rows) != 5 || !strings.HasPrefix(rows[0], "▾ production") || !strings.Contains(rows[0], "2 hosts") {
		t.Fatalf("rows: %q", rows)
	}

	// search by folder name lists the whole folder
	m.query[tabHosts] = "product"
	rows = rowTexts(m)
	if len(rows) != 3 || !strings.Contains(rows[0], "production") {
		t.Fatalf("folder search: %q", rows)
	}
	// folder + host words narrows inside the folder
	m.query[tabHosts] = "prod db1"
	rows = rowTexts(m)
	if len(rows) != 2 || !strings.Contains(rows[0], "1 of 2 hosts") || !strings.HasPrefix(rows[1], "db1") {
		t.Fatalf("narrow search: %q", rows)
	}
	// host search still finds hosts outside folders
	m.query[tabHosts] = "gamma"
	if rows = rowTexts(m); len(rows) != 1 || !strings.HasPrefix(rows[0], "gamma") {
		t.Fatalf("host search: %q", rows)
	}
	m.query[tabHosts] = ""

	// Enter on a folder closes it
	m.selectFolder(tabHosts, "production")
	m = key(m, tea.KeyEnter)
	if rows = rowTexts(m); len(rows) != 3 || !strings.HasPrefix(rows[0], "▸ production") {
		t.Fatalf("collapsed: %q", rows)
	}
	m = key(m, tea.KeyEnter)

	// rename moves the members along
	m = press(m, "e")
	m.form.field("name").input.SetValue("prod")
	m = key(m, tea.KeyEnter)
	if m.cfg.HostByName("db1").Folder != "prod" || m.cfg.FolderExists(config.HostFolders, "production") {
		t.Fatal("rename did not move hosts")
	}

	// deleting the folder keeps its hosts
	m.selectFolder(tabHosts, "prod")
	m = press(m, "d")
	m = press(m, "y")
	if m.cfg.FolderExists(config.HostFolders, "prod") || m.cfg.HostByName("db1") == nil || m.cfg.HostByName("db1").Folder != "" {
		t.Fatal("delete folder lost hosts or kept the folder")
	}
	reloaded, _ := config.Load()
	if len(reloaded.Hosts) != 4 || len(reloaded.Folders) != 0 {
		t.Fatalf("saved config: %d hosts, folders %v", len(reloaded.Hosts), reloaded.Folders)
	}
}

func TestTunnelFormAdaptsToType(t *testing.T) {
	m := testModel(t)
	m = key(m, tea.KeyRight) // Tunnels
	m = press(m, "a")
	f := m.form
	if f.field("listen").labelIn(f) != "Local port" || !f.shown(4) {
		t.Fatal("local tunnel labels")
	}
	f.field("type").cycle(1) // remote
	if f.field("listen").labelIn(f) != "Port on server" {
		t.Fatalf("remote label %q", f.field("listen").labelIn(f))
	}
	f.field("type").cycle(1) // SOCKS
	if f.shown(4) || f.shown(5) {
		t.Fatal("service host/port should be hidden for SOCKS")
	}
	f.field("listen").input.SetValue("1080")
	if p := strings.Join(strings.Fields(f.preview(f)), " "); !strings.Contains(p, "-D 127.0.0.1:1080 --") {
		t.Fatalf("preview %q", p)
	}
	// moving down skips the hidden fields
	f.setFocus(3)
	f.moveFocus(1)
	if f.focused().key != "bind" {
		t.Fatalf("focus on %q", f.focused().key)
	}
}

func TestNOpensFolderForm(t *testing.T) {
	for _, k := range []string{"n", "N"} {
		m := testModel(t)
		m = press(m, k)
		if m.form == nil || m.form.title != "New folder" || len(m.form.fields) != 1 {
			t.Fatalf("%s opened %+v", k, m.form)
		}
	}
}

func TestFoldersSeparatePerTab(t *testing.T) {
	m := testModel(t)
	m = press(m, "n") // a host folder, empty
	m = typeText(m, "servers")
	m = key(m, tea.KeyEnter)
	m.cfg.Hosts[0].Folder = "servers"
	m = key(m, tea.KeyRight) // Tunnels
	for _, r := range rowTexts(m) {
		if strings.Contains(r, "servers") {
			t.Fatalf("host folder shows on the Tunnels tab: %q", rowTexts(m))
		}
	}
	m = press(m, "n")
	m = typeText(m, "servers") // same name is fine: it is a different list
	m = key(m, tea.KeyEnter)
	if m.form != nil {
		t.Fatalf("tunnel folder not created: %s", m.form.err)
	}
	if !m.cfg.FolderExists(config.TunnelFolders, "servers") || len(m.cfg.Folders) != 1 {
		t.Fatalf("folders: hosts %v tunnels %v", m.cfg.Folders, m.cfg.TunnelFolders)
	}
	// deleting the tunnel folder leaves the host folder and its host alone
	m.selectFolder(tabTunnels, "servers")
	m = press(m, "d")
	m = press(m, "y")
	if m.cfg.FolderExists(config.TunnelFolders, "servers") || !m.cfg.FolderExists(config.HostFolders, "servers") || m.cfg.Hosts[0].Folder != "servers" {
		t.Fatal("deleting the tunnel folder touched hosts")
	}
}

func TestThemesAreComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, th := range Themes {
		if th.ID == "" || th.Label == "" || th.Accent == "" || th.Fill == "" || th.Select == "" || th.OnFill == "" || seen[th.ID] {
			t.Errorf("incomplete or duplicate theme %+v", th)
		}
		seen[th.ID] = true
	}
	if ThemeByID("nope").ID != Themes[0].ID {
		t.Error("unknown theme should fall back to the default")
	}
}

func TestExportImportForms(t *testing.T) {
	m := testModel(t)
	if err := m.cfg.CreateVault("mastermaster"); err != nil {
		t.Fatal(err)
	}
	enc, _ := m.cfg.Encrypt("pw-alpha")
	m.cfg.Hosts[0].Secret = enc
	m.cfg.Save()
	locked, _ := config.Load() // as after a restart: locked
	m.cfg = locked
	file := filepath.Join(t.TempDir(), "backup.warp")

	m.openExportForm()
	m.form.field("file").input.SetValue(file)
	m.form.field("pw").input.SetValue("export-pass")
	m.form.field("pw2").input.SetValue("export-pass")
	m = key(m, tea.KeyCtrlS)
	if m.form == nil || m.form.title != "Unlock saved passwords" {
		t.Fatal("export of saved passwords should ask for the master password")
	}
	m = typeText(m, "mastermaster")
	m = key(m, tea.KeyEnter)
	if _, err := os.Stat(file); err != nil || !strings.Contains(m.status, "Exported 2 hosts") {
		t.Fatalf("export: %v, status %q", err, m.status)
	}

	// import into another, empty machine: creates a master password
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	other, _ := config.Load()
	m.cfg = other
	m.openImportForm()
	m.form.field("file").input.SetValue(file)
	m.form.field("pw").input.SetValue("export-pass")
	m = key(m, tea.KeyCtrlS)
	if m.form == nil || m.form.title != "Create a master password" {
		t.Fatalf("import with passwords should set up a master password, got %+v", m.form)
	}
	m = typeText(m, "othermaster")
	m = key(m, tea.KeyDown)
	m = typeText(m, "othermaster")
	m = key(m, tea.KeyEnter)
	if len(m.cfg.Hosts) != 2 || !strings.Contains(m.status, "Imported 2 hosts") {
		t.Fatalf("import: %d hosts, status %q", len(m.cfg.Hosts), m.status)
	}
	if pw, _ := m.cfg.HostPassword(*m.cfg.HostByName("alpha")); pw != "pw-alpha" {
		t.Fatalf("imported password = %q", pw)
	}
}

func TestTunnelFailureStaysVisible(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := testModel(t)
	m.cfg.UpsertTunnel(config.Tunnel{ID: "t1", Name: "web", HostID: "h1", Type: config.TunnelLocal, ListenPort: 8080, TargetPort: 80})
	m.cfg.UpsertTunnel(config.Tunnel{ID: "t2", Name: "zeta", HostID: "h1", Type: config.TunnelDynamic, ListenPort: 1080})
	m = key(m, tea.KeyRight) // Tunnels, "web" selected

	out, _ := m.Update(tunnelMsg{id: "t1", name: "web", start: true, err: errors.New("Connection timed out")})
	m = out.(Model)
	if rows := rowTexts(m); !strings.Contains(rows[0], "✗ failed") {
		t.Fatalf("row: %q", rows[0])
	}
	m.setStatus("something else happened", false) // a later message...
	if v := m.View(); !strings.Contains(v, "web failed: Connection timed out") {
		t.Fatal("reason not shown while the failed tunnel is selected")
	}
	m = key(m, tea.KeyDown) // ...shows again when another tunnel is selected
	if v := m.View(); !strings.Contains(v, "something else happened") {
		t.Fatal("status of other tunnels hidden")
	}

	// a successful start clears it
	out, _ = m.Update(tunnelMsg{id: "t1", name: "web", start: true})
	m = out.(Model)
	if _, ok := m.failed["t1"]; ok {
		t.Fatal("failure not cleared by a successful start")
	}

	// a tunnel that was up and disappears without being stopped is a failure
	m.running["t2"] = true
	m.refreshTunnels() // no ssh process exists for t2
	if !strings.HasPrefix(m.failed["t2"], "stopped unexpectedly") {
		t.Fatalf("dropped tunnel: %q", m.failed["t2"])
	}
	// stopping on request is not a failure
	m.running["t1"] = true
	out, _ = m.Update(tunnelMsg{id: "t1", name: "web"})
	m = out.(Model)
	if _, ok := m.failed["t1"]; ok {
		t.Fatal("a requested stop was marked as failed")
	}
}
