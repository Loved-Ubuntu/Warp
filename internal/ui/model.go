// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

// Package ui is Warp's interactive terminal interface.
package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"

	"github.com/Loved-Ubuntu/Warp/internal/clip"
	"github.com/Loved-Ubuntu/Warp/internal/config"
	"github.com/Loved-Ubuntu/Warp/internal/fm"
	"github.com/Loved-Ubuntu/Warp/internal/safe"
	"github.com/Loved-Ubuntu/Warp/internal/sshx"
	"github.com/Loved-Ubuntu/Warp/internal/tunnel"
	"github.com/Loved-Ubuntu/Warp/internal/update"
)

type screen int

const (
	screenMain screen = iota
	screenForm
	screenConfirm
	screenOutput
	screenPicker
	screenFM
)

type tabID int

const (
	tabHosts tabID = iota
	tabTunnels
	tabProfiles
	tabSettings
	tabCount
)

var tabNames = [tabCount]string{"Hosts", "Tunnels", "Profiles", "Settings"}

const (
	actUpdate = iota
	actEditSettings
	actMaster
	actTheme
	actExport
	actImport
	actAbout
)

var settingsItems = []struct{ title, desc string }{
	{"Update Warp", "git pull the source and rebuild this binary"},
	{"Update settings", "repository URL, branch and source directory"},
	{"Master password", "create or change the password that encrypts saved passwords"},
	{"Theme", "colour scheme"},
	{"Export config", "save everything to an encrypted file"},
	{"Import config", "load an encrypted export (merge or replace)"},
	{"About", "version, file locations and security notes"},
}

type button struct {
	id, label string
}

// Model is the root Bubble Tea model.
type Model struct {
	cfg     *config.Config
	version string

	width, height int
	screen        screen
	tab           tabID
	cursor        [tabCount]int
	offset        [tabCount]int

	// search (ctrl+r) on the Hosts and Tunnels tabs
	query     [tabCount]string
	searching bool
	search    textinput.Model

	collapsed [tabCount]map[string]bool // folders closed in the list

	running map[string]bool   // tunnel id -> ssh process alive
	failed  map[string]string // tunnel id -> why its last start failed or it stopped
	busy    map[string]bool   // tunnel id -> start/stop in progress

	form    *form
	picker  *picker
	confirm *confirmDialog
	output  outputView

	fm         *fm.Model
	fmHostID   string
	standalone bool  // started by `warp sftp`: quit when the file manager closes
	exitErr    error // why a standalone run ended, if it failed

	status    string
	statusErr bool
}

type confirmDialog struct {
	message string
	yes     bool
	onYes   func(m *Model) tea.Cmd
}

type outputView struct {
	title   string
	body    string
	running bool
	failed  bool
}

type sshDoneMsg struct {
	host   string
	err    error
	detail string // last line ssh wrote to stderr
}

type updateDoneMsg struct {
	log string
	res update.Result
	err error
}

type lastIPMsg struct{ hostID, ip string }

type tunnelMsg struct {
	id, name string
	start    bool
	err      error
}

type refreshMsg struct{}

type copiedMsg struct {
	title, command, via string
	err                 error
}

func newModel(cfg *config.Config, version string) Model {
	si := textinput.New()
	si.Prompt = ""
	si.Placeholder = "name, folder, address, user…"
	si.CharLimit = 100
	applyTheme(cfg.Settings.Theme)
	m := Model{cfg: cfg, version: version, search: si, running: map[string]bool{}, busy: map[string]bool{}, failed: map[string]string{}}
	for t := range m.collapsed {
		m.collapsed[t] = map[string]bool{}
	}
	m.refreshTunnels()
	if cfg.HasPlaintext() {
		const migrate = "Your config has passwords saved in plain text. Warp now encrypts them with a master password. " +
			"Better still: stop using passwords and use an SSH key."
		m.requestUnlock(migrate, nil,
			func(m *Model) tea.Cmd {
				m.setStatus("Passwords are still stored in plain text; warp will ask again next time", true)
				return nil
			}, migrate)
	}
	return m
}

// Run starts the interface.
func Run(cfg *config.Config, version string) error {
	zone.NewGlobal()
	p := tea.NewProgram(newModel(cfg, version), tea.WithAltScreen(), tea.WithMouseCellMotion())
	_, err := p.Run()
	return err
}

// RunSFTP opens the file manager for one host directly.
func RunSFTP(cfg *config.Config, version string, h config.Host) error {
	zone.NewGlobal()
	m := newModel(cfg, version)
	m.standalone = true
	cmd := m.openFM(h)
	p := tea.NewProgram(startModel{m, cmd}, tea.WithAltScreen(), tea.WithMouseCellMotion())
	final, err := p.Run()
	if err != nil {
		return err
	}
	if s, ok := final.(Model); ok && s.exitErr != nil {
		return s.exitErr
	}
	return nil
}

// startModel runs an initial command, then hands over to Model.
type startModel struct {
	m    Model
	init tea.Cmd
}

func (s startModel) Init() tea.Cmd                           { return tea.Batch(s.init, s.m.Init()) }
func (s startModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) { return s.m.Update(msg) }
func (s startModel) View() string                            { return s.m.View() }

func (m Model) Init() tea.Cmd { return refreshTick() }

func refreshTick() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return refreshMsg{} })
}

// refreshTunnels checks which tunnels run. One that was up and has stopped
// without being asked to is marked as failed, with ssh's last words.
func (m *Model) refreshTunnels() {
	for _, t := range m.cfg.Tunnels {
		_, ok := tunnel.Running(t.ID)
		if m.running[t.ID] && !ok && !m.busy[t.ID] {
			reason := tunnel.LastLogLine(t.ID)
			if reason == "" {
				reason = "ssh exited"
			}
			m.failed[t.ID] = "stopped unexpectedly: " + reason
		}
		m.running[t.ID] = ok
	}
}

// setStatus shows a message; it may contain server or ssh output, so it is sanitised.
func (m *Model) setStatus(s string, isErr bool) { m.status, m.statusErr = safe.Line(s), isErr }

func (m *Model) save() bool {
	if err := m.cfg.Save(); err != nil {
		m.setStatus("could not save config: "+err.Error(), true)
		return false
	}
	return true
}

// ---------------------------------------------------------------- list contents

// listRow is one line of a list: a folder or an item (host, tunnel, ...).
type listRow struct {
	isFolder bool
	folder   string // folder rows: its name; item rows: the item's folder
	idx      int    // item rows: index into the config slice
	shown    int    // folder rows: members listed
	total    int    // folder rows: members on this tab
}

func foldersOn(t tabID) bool { return t == tabHosts || t == tabTunnels }

// folderKind is which folders a tab shows.
func folderKind(t tabID) config.FolderKind {
	if t == tabTunnels {
		return config.TunnelFolders
	}
	return config.HostFolders
}

func (m Model) itemTotal(t tabID) int {
	switch t {
	case tabHosts:
		return len(m.cfg.Hosts)
	case tabTunnels:
		return len(m.cfg.Tunnels)
	case tabProfiles:
		return len(m.cfg.Profiles)
	default:
		return len(settingsItems)
	}
}

func (m Model) folderOf(t tabID, i int) string {
	switch t {
	case tabHosts:
		return m.cfg.Hosts[i].Folder
	case tabTunnels:
		return m.cfg.Tunnels[i].Folder
	}
	return ""
}

// listRows builds the rows of a tab. With a search, an item is listed when all
// words match it (its folder name counts), and a folder whose name matches
// lists all its members.
func (m Model) listRows(t tabID) []listRow {
	words := strings.Fields(strings.ToLower(m.query[t]))
	match := func(s string) bool {
		s = strings.ToLower(s)
		for _, w := range words {
			if !strings.Contains(s, w) {
				return false
			}
		}
		return true
	}
	n := m.itemTotal(t)
	var out []listRow
	if !foldersOn(t) {
		for i := 0; i < n; i++ {
			if len(words) == 0 || match(m.searchText(t, i)) {
				out = append(out, listRow{idx: i})
			}
		}
		return out
	}
	searching := len(words) > 0
	for _, name := range m.cfg.FolderNames(folderKind(t)) {
		var members []int
		for i := 0; i < n; i++ {
			if m.folderOf(t, i) == name {
				members = append(members, i)
			}
		}
		folderHit := searching && match(name)
		var show []int
		for _, i := range members {
			if !searching || folderHit || match(m.searchText(t, i)) {
				show = append(show, i)
			}
		}
		if searching && len(show) == 0 && !folderHit {
			continue
		}
		out = append(out, listRow{isFolder: true, folder: name, shown: len(show), total: len(members)})
		if searching || !m.collapsed[t][name] {
			for _, i := range show {
				out = append(out, listRow{folder: name, idx: i})
			}
		}
	}
	for i := 0; i < n; i++ {
		if m.folderOf(t, i) == "" && (!searching || match(m.searchText(t, i))) {
			out = append(out, listRow{idx: i})
		}
	}
	return out
}

func (m Model) searchText(t tabID, i int) string {
	switch t {
	case tabHosts:
		h := m.cfg.Hosts[i]
		s := h.Name + " " + sshx.Destination(m.cfg, h) + " " + h.LastIP + " " + h.Folder
		if p := m.cfg.Profile(h.ProfileID); p != nil {
			s += " " + p.Name
		}
		return s
	case tabTunnels:
		tn := m.cfg.Tunnels[i]
		opens, goes := m.tunnelEnds(tn)
		s := tn.Name + " " + tunnelKind(tn) + " " + opens + " " + goes + " " + tn.Folder
		if h := m.cfg.Host(tn.HostID); h != nil {
			s += " " + h.Name + " " + h.Address
		}
		return s
	}
	return ""
}

func searchable(t tabID) bool { return t == tabHosts || t == tabTunnels }

func (m Model) itemCount(t tabID) int { return len(m.listRows(t)) }

func (m Model) listHeight() int {
	// tabs, search line, column header | list | blank, status, buttons, help
	h := m.height - 7
	if h < 3 {
		h = 3
	}
	return h
}

func (m *Model) clampCursor() {
	t := m.tab
	n := m.itemCount(t)
	if m.cursor[t] >= n {
		m.cursor[t] = n - 1
	}
	if m.cursor[t] < 0 {
		m.cursor[t] = 0
	}
	lh := m.listHeight()
	if m.cursor[t] < m.offset[t] {
		m.offset[t] = m.cursor[t]
	}
	if m.cursor[t] >= m.offset[t]+lh {
		m.offset[t] = m.cursor[t] - lh + 1
	}
	if m.offset[t] < 0 {
		m.offset[t] = 0
	}
}

func (m *Model) move(delta int) {
	m.cursor[m.tab] += delta
	m.clampCursor()
}

func (m *Model) switchTab(t tabID) {
	m.stopSearch(true)
	m.tab = (t + tabCount) % tabCount
	m.clampCursor()
}

func (m *Model) startSearch() tea.Cmd {
	if !searchable(m.tab) {
		return nil
	}
	m.searching = true
	m.search.SetValue(m.query[m.tab])
	m.search.CursorEnd()
	return m.search.Focus()
}

func (m *Model) stopSearch(clear bool) {
	m.searching = false
	m.search.Blur()
	if clear {
		m.query[m.tab] = ""
		m.search.SetValue("")
		m.clampCursor()
	}
}

// selectIndex puts the cursor on config index i of tab t, opening its folder if needed.
func (m *Model) selectIndex(t tabID, i int) {
	if foldersOn(t) && i >= 0 && i < m.itemTotal(t) {
		delete(m.collapsed[t], m.folderOf(t, i))
	}
	for pos, r := range m.listRows(t) {
		if !r.isFolder && r.idx == i {
			m.cursor[t] = pos
		}
	}
	m.clampCursor()
}

// selectFolder puts the cursor on a folder row.
func (m *Model) selectFolder(t tabID, name string) {
	for pos, r := range m.listRows(t) {
		if r.isFolder && r.folder == name {
			m.cursor[t] = pos
		}
	}
	m.clampCursor()
}

func (m Model) selectedRow(t tabID) (listRow, bool) {
	rows := m.listRows(t)
	if c := m.cursor[t]; c >= 0 && c < len(rows) {
		return rows[c], true
	}
	return listRow{}, false
}

// selectedIndex is the config index of the selected item, or -1 (also on a folder row).
func (m Model) selectedIndex(t tabID) int {
	if r, ok := m.selectedRow(t); ok && !r.isFolder {
		return r.idx
	}
	return -1
}

// selectedFolder is the name of the selected folder row, if a folder is selected.
func (m Model) selectedFolder() (string, bool) {
	if r, ok := m.selectedRow(m.tab); ok && r.isFolder {
		return r.folder, true
	}
	return "", false
}

// currentFolder is the folder the cursor is in: the selected folder, or the selected item's folder.
func (m Model) currentFolder() string {
	if r, ok := m.selectedRow(m.tab); ok && foldersOn(m.tab) {
		return r.folder
	}
	return ""
}

func (m Model) selectedHost() *config.Host {
	if i := m.selectedIndex(tabHosts); i >= 0 {
		h := m.cfg.Hosts[i]
		return &h
	}
	return nil
}

func (m Model) selectedTunnel() *config.Tunnel {
	if i := m.selectedIndex(tabTunnels); i >= 0 {
		t := m.cfg.Tunnels[i]
		return &t
	}
	return nil
}

func (m Model) selectedProfile() *config.Profile {
	if i := m.selectedIndex(tabProfiles); i >= 0 {
		p := m.cfg.Profiles[i]
		return &p
	}
	return nil
}

// ---------------------------------------------------------------- update

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.clampCursor()
		if m.fm != nil {
			m.fm.Update(msg)
		}
		return m, nil
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" && m.screen != screenFM {
			return m, tea.Quit
		}
	case refreshMsg:
		m.refreshTunnels()
		return m, refreshTick()
	case copiedMsg:
		via := msg.via
		if via == "terminal" {
			via = "through your terminal"
		}
		note := "Copied to the clipboard (" + via + ")."
		if msg.err != nil {
			note = "Could not copy to the clipboard (" + msg.err.Error() + "); select the command above to copy it."
		}
		m.screen = screenOutput
		m.output = outputView{title: msg.title, body: msg.command + "\n\n" + note}
		return m, nil
	case sshDoneMsg:
		m.onSSHDone(msg)
		return m, nil
	case lastIPMsg:
		m.recordIP(msg.hostID, msg.ip)
		return m, nil
	case sftpReadyMsg:
		return m.onSFTPReady(msg)
	case tunnelMsg:
		delete(m.busy, msg.id)
		delete(m.failed, msg.id)
		if !msg.start {
			m.running[msg.id] = false // stopped on request: not a failure
		}
		m.refreshTunnels()
		switch {
		case msg.err != nil:
			m.failed[msg.id] = msg.err.Error()
			m.setStatus(fmt.Sprintf("Tunnel %s: %s", msg.name, msg.err), true)
		case msg.start:
			m.setStatus("Tunnel "+msg.name+" is up (it keeps running after you quit warp)", false)
			for _, t := range m.cfg.Tunnels {
				if t.ID == msg.id {
					m.markUsed(t.HostID)
				}
			}
		default:
			m.setStatus("Tunnel "+msg.name+" stopped", false)
		}
		return m, nil
	case updateDoneMsg:
		m.output.running = false
		body := msg.log
		if msg.err != nil {
			m.output.failed = true
			body += "\n" + "Update failed: " + msg.err.Error()
		} else {
			if !msg.res.UpToDate {
				body += "\nUpdated to " + msg.res.Version + ". Restart warp to use the new version."
			}
		}
		m.output.body = body
		return m, nil
	}

	switch m.screen {
	case screenForm:
		return m.updateForm(msg)
	case screenConfirm:
		return m.updateConfirm(msg)
	case screenOutput:
		return m.updateOutput(msg)
	case screenPicker:
		return m.updatePicker(msg)
	case screenFM:
		cmd := m.fm.Update(msg)
		if m.fm.Done() {
			m.fm.Close()
			m.fm, m.screen = nil, screenMain
			if m.standalone {
				return m, tea.Quit
			}
		}
		return m, cmd
	}
	return m.updateMain(msg)
}

func (m *Model) onSSHDone(msg sshDoneMsg) {
	var exitErr *exec.ExitError
	switch {
	case msg.err == nil:
		m.setStatus("Disconnected from "+msg.host, false)
	case errors.As(msg.err, &exitErr) && exitErr.ExitCode() == 255:
		reason := "ssh exit 255"
		if msg.detail != "" {
			reason = msg.detail
		}
		m.setStatus(fmt.Sprintf("Connection to %s failed: %s", msg.host, reason), true)
	case errors.As(msg.err, &exitErr):
		m.setStatus(fmt.Sprintf("Disconnected from %s (exit %d)", msg.host, exitErr.ExitCode()), false)
	default:
		m.setStatus(msg.err.Error(), true)
	}
}

func (m *Model) markUsed(hostID string) {
	for i := range m.cfg.Hosts {
		if m.cfg.Hosts[i].ID == hostID {
			m.cfg.Hosts[i].LastUsed = time.Now().Unix()
			_ = m.cfg.Save()
		}
	}
}

// ago formats a unix time as a short relative time.
func ago(unix int64, now time.Time) string {
	if unix == 0 {
		return "never"
	}
	t := time.Unix(unix, 0)
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	case t.Year() == now.Year():
		return t.Format("Jan 02")
	default:
		return t.Format("Jan 02 2006")
	}
}

// hostColumns sizes the host list to the terminal: LAST IP and LAST USED always
// fit, the destination column takes what is left, and PROFILE is dropped first.
func (m Model) hostColumns() (name, dest, prof, ip, used int) {
	name, prof, ip, used = 20, 14, 17, 12
	w := m.width - 2 // row prefix
	dest = w - name - prof - ip - used
	if dest < 20 {
		prof = 0
		dest = w - name - ip - used
	}
	if dest < 14 {
		name = 14
		dest = max(10, w-name-ip-used)
	}
	if dest > 40 {
		dest = 40
	}
	return
}

func (m *Model) recordIP(hostID, ip string) {
	if ip == "" {
		return
	}
	for i := range m.cfg.Hosts {
		h := &m.cfg.Hosts[i]
		if h.ID == hostID && h.LastIP != ip && net.ParseIP(h.Address) == nil {
			h.LastIP = ip
			_ = m.cfg.Save()
		}
	}
}

// resolve looks up a host's DNS name so the list can show the IP last used.
func resolve(h config.Host) tea.Cmd {
	if net.ParseIP(h.Address) != nil {
		return nil
	}
	id, addr := h.ID, h.Address
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		ips, err := net.DefaultResolver.LookupHost(ctx, addr)
		if err != nil || len(ips) == 0 {
			return nil
		}
		return lastIPMsg{hostID: id, ip: ips[0]}
	}
}

func (m Model) updateMain(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		k := msg.String()
		if m.searching {
			switch k {
			case "esc":
				m.stopSearch(true)
				return m, nil
			case "ctrl+r":
				m.stopSearch(false)
				return m, nil
			case "up", "down", "pgup", "pgdown", "tab", "shift+tab", "enter", "ctrl+j":
				// handled below like any other key
			default:
				var cmd tea.Cmd
				m.search, cmd = m.search.Update(msg)
				m.query[m.tab] = m.search.Value()
				m.cursor[m.tab], m.offset[m.tab] = 0, 0
				m.clampCursor()
				return m, cmd
			}
		}
		switch k {
		case "ctrl+r", "/":
			return m, m.startSearch()
		case "esc":
			if m.query[m.tab] != "" {
				m.stopSearch(true)
				return m, nil
			}
			return m, tea.Quit
		case "q":
			return m, tea.Quit
		case "left", "h", "shift+tab":
			m.switchTab(m.tab - 1)
		case "right", "l", "tab":
			m.switchTab(m.tab + 1)
		case "1", "2", "3", "4":
			m.switchTab(tabID(k[0] - '1'))
		case "up", "k":
			m.move(-1)
		case "down", "j":
			m.move(1)
		case "pgup":
			m.move(-m.listHeight())
		case "pgdown":
			m.move(m.listHeight())
		case "home", "g":
			m.move(-1 << 30)
		case "end", "G":
			m.move(1 << 30)
		case "enter":
			return m.activate()
		case "ctrl+j", "f": // most terminals send ctrl+enter as ctrl+j
			return m.press("sftp")
		case "s":
			return m.press("toggle")
		case " ":
			if _, ok := m.selectedFolder(); ok {
				return m.activate()
			}
		case "c":
			return m.press("copy")
		case "n", "N":
			return m.press("folder")
		case "a":
			return m.press("add")
		case "e":
			return m.press("edit")
		case "d", "delete", "x":
			return m.press("delete")
		case "L":
			return m.press("log")
		case "u":
			return m.startUpdate()
		}
	case tea.MouseMsg:
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			m.move(-1)
			return m, nil
		case tea.MouseButtonWheelDown:
			m.move(1)
			return m, nil
		}
		if msg.Action != tea.MouseActionRelease || msg.Button != tea.MouseButtonLeft {
			return m, nil
		}
		for t := tabID(0); t < tabCount; t++ {
			if zone.Get(fmt.Sprintf("tab-%d", t)).InBounds(msg) {
				m.switchTab(t)
				return m, nil
			}
		}
		if zone.Get("search").InBounds(msg) {
			return m, m.startSearch()
		}
		for _, b := range m.buttons() {
			if zone.Get("btn-" + b.id).InBounds(msg) {
				return m.press(b.id)
			}
		}
		lh := m.listHeight()
		for i := m.offset[m.tab]; i < m.offset[m.tab]+lh && i < m.itemCount(m.tab); i++ {
			if zone.Get(fmt.Sprintf("item-%d", i)).InBounds(msg) {
				if m.cursor[m.tab] == i {
					return m.activate() // second click opens
				}
				m.cursor[m.tab] = i
				m.clampCursor()
				return m, nil
			}
		}
	}
	return m, nil
}

func (m Model) buttons() []button {
	switch m.tab {
	case tabHosts, tabTunnels:
		if _, ok := m.selectedFolder(); ok {
			return []button{{"connect", "⏎ Open/close"}, {"add", "a Add here"}, {"folder", "n New folder"}, {"edit", "e Rename"}, {"delete", "d Delete folder"}}
		}
		if m.tab == tabHosts {
			return []button{{"connect", "⏎ Connect"}, {"sftp", "f SFTP"}, {"copy", "c Copy cmd"}, {"add", "a Add"}, {"folder", "n Folder"}, {"edit", "e Edit"}, {"delete", "d Delete"}}
		}
		label := "⏎ Start"
		if t := m.selectedTunnel(); t != nil && m.running[t.ID] {
			label = "⏎ Stop"
		}
		return []button{{"toggle", label}, {"copy", "c Copy cmd"}, {"add", "a Add"}, {"folder", "n Folder"}, {"edit", "e Edit"}, {"delete", "d Delete"}, {"log", "L Log"}}
	case tabProfiles:
		return []button{{"add", "a Add"}, {"edit", "⏎ Edit"}, {"delete", "d Delete"}, {"quit", "q Quit"}}
	default:
		return []button{{"select", "⏎ Select"}, {"update", "u Update"}, {"quit", "q Quit"}}
	}
}

func (m Model) press(id string) (tea.Model, tea.Cmd) {
	switch id {
	case "quit":
		return m, tea.Quit
	case "connect", "select", "toggle":
		if id == "toggle" && m.tab != tabTunnels {
			return m, nil
		}
		return m.activate()
	case "sftp":
		if m.tab != tabHosts {
			return m, nil
		}
		if h := m.selectedHost(); h != nil {
			m.stopSearch(false)
			host := *h
			return m, m.withHostUnlocked(host, func(m *Model) tea.Cmd { return m.openFM(host) })
		}
	case "search":
		return m, m.startSearch()
	case "copy":
		return m, m.copyCommand()
	case "folder":
		if foldersOn(m.tab) {
			m.openFolderForm("")
		}
	case "update":
		return m.startUpdate()
	case "log":
		if t := m.selectedTunnel(); t != nil && m.tab == tabTunnels {
			data, err := os.ReadFile(tunnel.LogFile(t.ID))
			body := strings.TrimSpace(string(data))
			if err != nil {
				body = "No log yet: the tunnel has not been started."
			} else if body == "" {
				body = "(empty: ssh has not written anything)"
			}
			m.screen = screenOutput
			m.output = outputView{title: "Tunnel log: " + t.Name, body: body}
		}
	case "add":
		switch m.tab {
		case tabHosts:
			m.openHostForm(nil, m.currentFolder())
		case tabTunnels:
			m.openTunnelForm(nil, m.currentFolder())
		case tabProfiles:
			m.openProfileForm(nil)
		}
	case "edit":
		if name, ok := m.selectedFolder(); ok {
			m.openFolderForm(name)
			break
		}
		switch m.tab {
		case tabHosts:
			if h := m.selectedHost(); h != nil {
				m.openHostForm(h, "")
			}
		case tabTunnels:
			if t := m.selectedTunnel(); t != nil {
				m.openTunnelForm(t, "")
			}
		case tabProfiles:
			if p := m.selectedProfile(); p != nil {
				m.openProfileForm(p)
			}
		}
	case "delete":
		m.askDelete()
	}
	return m, nil
}

func (m Model) activate() (tea.Model, tea.Cmd) {
	m.stopSearch(false)
	if name, ok := m.selectedFolder(); ok {
		if m.query[m.tab] == "" { // while searching, folders are always open
			m.collapsed[m.tab][name] = !m.collapsed[m.tab][name]
			m.clampCursor()
		}
		return m, nil
	}
	switch m.tab {
	case tabHosts:
		h := m.selectedHost()
		if h == nil {
			if m.query[tabHosts] == "" {
				m.openHostForm(nil, "")
			}
			return m, nil
		}
		if m.cfg.NeedsUnlock(*h) {
			return m, m.withHostUnlocked(*h, func(m *Model) tea.Cmd {
				nm, cmd := m.activate()
				*m = nm.(Model)
				return cmd
			})
		}
		cmd, err := sshx.Command(m.cfg, *h)
		if err != nil {
			m.setStatus(err.Error(), true)
			return m, nil
		}
		name := h.Name
		tail := &lastLine{}
		cmd.Stderr = io.MultiWriter(os.Stderr, tail)
		m.setStatus("Connecting to "+name+"…", false)
		m.markUsed(h.ID)
		return m, tea.Batch(resolve(*h), tea.ExecProcess(cmd, func(err error) tea.Msg {
			return sshDoneMsg{host: name, err: err, detail: tail.String()}
		}))
	case tabTunnels:
		t := m.selectedTunnel()
		if t == nil {
			if m.query[tabTunnels] == "" {
				m.openTunnelForm(nil, "")
			}
			return m, nil
		}
		return m, m.toggleTunnel(*t)
	case tabProfiles:
		if p := m.selectedProfile(); p != nil {
			m.openProfileForm(p)
		} else {
			m.openProfileForm(nil)
		}
	case tabSettings:
		switch m.selectedIndex(tabSettings) {
		case actUpdate:
			return m.startUpdate()
		case actEditSettings:
			m.openSettingsForm()
		case actMaster:
			return m, m.openMasterPasswordForm()
		case actTheme:
			m.openThemeForm()
		case actExport:
			m.openExportForm()
		case actImport:
			m.openImportForm()
		case actAbout:
			m.screen = screenOutput
			m.output = outputView{title: "About Warp", body: fmt.Sprintf(
				"Version:     %s\nConfig file: %s\nTunnel logs: %s\nSource dir:  %s\nRepository:  %s\n\n"+
					"SECURITY: do not use passwords. Use an SSH key instead, ideally with a\n"+
					"passphrase and ssh-agent, and turn off password login on your servers.\n\n"+
					"If you do save a password, warp encrypts it with your master password\n"+
					"(Argon2id + XChaCha20-Poly1305); it is never written in plain text.\n"+
					"While a session or tunnel runs, ssh receives it via its environment.\n\n"+
					"Free software under the GNU GPL v3 or later: you may use, copy, change\n"+
					"and share it, but changed versions must stay open source under the same\n"+
					"license. It comes with ABSOLUTELY NO WARRANTY. See the LICENSE file.",
				m.version, m.cfg.FilePath(), tunnel.LogFile("<id>"), m.cfg.SourceDir(), m.cfg.RepoURL())}
		}
	}
	return m, nil
}

// copyCommand copies the ssh command of the selected host or tunnel and shows it.
func (m *Model) copyCommand() tea.Cmd {
	var line, title string
	var err error
	var hasPassword bool
	switch m.tab {
	case tabHosts:
		h := m.selectedHost()
		if h == nil {
			m.setStatus("Select a host to copy its ssh command", true)
			return nil
		}
		line, err = sshx.CommandLine(m.cfg, *h)
		title, hasPassword = "ssh command for "+h.Name, m.cfg.HostHasPassword(*h)
	case tabTunnels:
		t := m.selectedTunnel()
		if t == nil {
			m.setStatus("Select a tunnel to copy its ssh command", true)
			return nil
		}
		line, err = sshx.TunnelCommandLine(m.cfg, *t)
		title = "ssh command for tunnel " + t.Name
		if h := m.cfg.Host(t.HostID); h != nil {
			hasPassword = m.cfg.HostHasPassword(*h)
		}
	default:
		return nil
	}
	if err != nil {
		m.setStatus(err.Error(), true)
		return nil
	}
	copyText := line
	if hasPassword {
		line += "\n\n(The saved password is not part of the command: ssh will ask for it.)"
	}
	return func() tea.Msg {
		via, err := clip.Copy(copyText)
		return copiedMsg{title: title, command: line, via: via, err: err}
	}
}

func (m *Model) toggleTunnel(t config.Tunnel) tea.Cmd {
	if m.busy[t.ID] {
		return nil
	}
	m.busy[t.ID] = true
	cfg := m.cfg
	if m.running[t.ID] {
		m.setStatus("Stopping "+t.Name+"…", false)
		return func() tea.Msg { return tunnelMsg{id: t.ID, name: t.Name, err: tunnel.Stop(t.ID)} }
	}
	if h := cfg.Host(t.HostID); h != nil && cfg.NeedsUnlock(*h) {
		delete(m.busy, t.ID)
		return m.withHostUnlocked(*h, func(m *Model) tea.Cmd { return m.toggleTunnel(t) })
	}
	m.setStatus("Starting "+t.Name+"…", false)
	var cmds []tea.Cmd
	if h := cfg.Host(t.HostID); h != nil {
		cmds = append(cmds, resolve(*h))
	}
	cmds = append(cmds, func() tea.Msg { return tunnelMsg{id: t.ID, name: t.Name, start: true, err: tunnel.Start(cfg, t)} })
	return tea.Batch(cmds...)
}

// openFM connects SFTP through the system ssh. Like a normal connection,
// warp hands the terminal to ssh while it connects, so ssh can show security
// key prompts ("touch your key", PIN), ask about the host key or a password.
func (m *Model) openFM(h config.Host) tea.Cmd {
	cmd, err := sshx.SFTPCommand(m.cfg, h)
	if err != nil {
		m.setStatus(err.Error(), true)
		if m.standalone {
			m.exitErr = err
			return tea.Quit
		}
		return nil
	}
	m.setStatus("Connecting to "+h.Name+" for SFTP…", false)
	m.markUsed(h.ID)
	e := &sftpExec{cmd: cmd, name: h.Name}
	host := h
	return tea.Batch(resolve(h), tea.Exec(e, func(err error) tea.Msg {
		return sftpReadyMsg{exec: e, host: host, err: err}
	}))
}

func (m Model) onSFTPReady(msg sftpReadyMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil && msg.err.Error() == "canceled" && !m.standalone {
		m.setStatus("SFTP to "+msg.host.Name+" canceled", false)
		return m, nil
	}
	if msg.err != nil {
		m.setStatus("SFTP to "+msg.host.Name+" failed: "+msg.err.Error(), true)
		if m.standalone {
			m.exitErr = fmt.Errorf("sftp to %s: %w", msg.host.Name, msg.err)
			return m, tea.Quit
		}
		return m, nil
	}
	conn := msg.exec.conn
	user := sshx.Resolve(m.cfg, msg.host).User
	f := fm.New(conn.Client, conn.Close, user, msg.host.Name)
	m.fm, m.fmHostID, m.screen = f, msg.host.ID, screenFM
	m.setStatus("", false)
	f.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
	return m, tea.WindowSize()
}

func (m Model) startUpdate() (tea.Model, tea.Cmd) {
	m.screen = screenOutput
	opts := update.Options{
		Method:    m.cfg.Settings.UpdateMethod,
		RepoURL:   m.cfg.RepoURL(),
		Branch:    m.cfg.Settings.Branch,
		SourceDir: m.cfg.SourceDir(),
	}
	body := "Downloading the latest release…"
	if opts.Method == update.MethodSource {
		body = "Pulling " + opts.RepoURL + " and rebuilding…"
	}
	m.output = outputView{title: "Updating Warp", running: true, body: body}
	return m, func() tea.Msg {
		var buf bytes.Buffer
		opts.Out = &buf
		res, err := update.Run(opts)
		return updateDoneMsg{log: buf.String(), res: res, err: err}
	}
}

// ---------------------------------------------------------------- confirm

func (m *Model) askDelete() {
	if name, ok := m.selectedFolder(); ok {
		kind, what := folderKind(m.tab), "host(s)"
		if m.tab == tabTunnels {
			what = "tunnel(s)"
		}
		msg := fmt.Sprintf("Delete folder %q?", name)
		if n := m.cfg.FolderMembers(kind, name); n > 0 {
			msg += fmt.Sprintf("\nIts %d %s are kept, outside any folder.", n, what)
		}
		m.confirm = &confirmDialog{message: msg, onYes: func(m *Model) tea.Cmd {
			m.cfg.DeleteFolder(kind, name)
			if m.save() {
				m.setStatus("Deleted folder "+name, false)
			}
			return nil
		}}
		m.screen = screenConfirm
		return
	}
	switch m.tab {
	case tabHosts:
		h := m.selectedHost()
		if h == nil {
			return
		}
		id, name := h.ID, h.Name
		msg := fmt.Sprintf("Delete host %q?", name)
		if n := m.cfg.TunnelsUsing(id); n > 0 {
			msg += fmt.Sprintf("\nIts %d tunnel(s) will be stopped and deleted too.", n)
		}
		m.confirm = &confirmDialog{message: msg, onYes: func(m *Model) tea.Cmd {
			for _, t := range append([]config.Tunnel(nil), m.cfg.Tunnels...) {
				if t.HostID == id {
					_ = tunnel.Stop(t.ID)
					m.cfg.DeleteTunnel(t.ID)
				}
			}
			m.cfg.DeleteHost(id)
			if m.save() {
				m.setStatus("Deleted "+name, false)
			}
			return nil
		}}
	case tabTunnels:
		t := m.selectedTunnel()
		if t == nil {
			return
		}
		id, name := t.ID, t.Name
		msg := fmt.Sprintf("Delete tunnel %q?", name)
		if m.running[id] {
			msg += "\nIt is running and will be stopped."
		}
		m.confirm = &confirmDialog{message: msg, onYes: func(m *Model) tea.Cmd {
			_ = tunnel.Stop(id)
			os.Remove(tunnel.LogFile(id))
			m.cfg.DeleteTunnel(id)
			if m.save() {
				m.setStatus("Deleted "+name, false)
			}
			m.refreshTunnels()
			return nil
		}}
	case tabProfiles:
		p := m.selectedProfile()
		if p == nil {
			return
		}
		id, name := p.ID, p.Name
		msg := fmt.Sprintf("Delete profile %q?", name)
		if n := m.cfg.HostsUsing(id); n > 0 {
			msg += fmt.Sprintf("\n%d host(s) use it and will be left without a profile.", n)
		}
		m.confirm = &confirmDialog{message: msg, onYes: func(m *Model) tea.Cmd {
			m.cfg.DeleteProfile(id)
			if m.save() {
				m.setStatus("Deleted "+name, false)
			}
			return nil
		}}
	default:
		return
	}
	m.screen = screenConfirm
}

func (m Model) updateConfirm(msg tea.Msg) (tea.Model, tea.Cmd) {
	decide := func(yes bool) (tea.Model, tea.Cmd) {
		var cmd tea.Cmd
		if yes {
			cmd = m.confirm.onYes(&m)
		}
		m.confirm, m.screen = nil, screenMain
		m.clampCursor()
		return m, cmd
	}
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "y":
			return decide(true)
		case "n", "esc", "q":
			return decide(false)
		case "left", "right", "tab", "shift+tab", "h", "l":
			m.confirm.yes = !m.confirm.yes
		case "enter":
			return decide(m.confirm.yes)
		}
	case tea.MouseMsg:
		if msg.Action == tea.MouseActionRelease && msg.Button == tea.MouseButtonLeft {
			if zone.Get("confirm-yes").InBounds(msg) {
				return decide(true)
			}
			if zone.Get("confirm-no").InBounds(msg) {
				return decide(false)
			}
		}
	}
	return m, nil
}

func (m Model) updateOutput(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.output.running {
		return m, nil
	}
	back := false
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "enter", "esc", "q", " ":
			back = true
		}
	case tea.MouseMsg:
		back = msg.Action == tea.MouseActionRelease && msg.Button == tea.MouseButtonLeft &&
			zone.Get("output-back").InBounds(msg)
	}
	if back {
		m.screen = screenMain
	}
	return m, nil
}

// ---------------------------------------------------------------- view

func (m Model) View() string {
	if m.width == 0 {
		return ""
	}
	var v string
	switch m.screen {
	case screenForm:
		v = m.center(m.form.view())
	case screenConfirm:
		v = m.center(m.confirmView())
	case screenOutput:
		v = m.center(m.outputView())
	case screenPicker:
		v = m.center(m.picker.view(m.width, m.pickerHeight()))
	case screenFM:
		v = m.fm.View()
	default:
		v = m.mainView()
	}
	return zone.Scan(v)
}

func (m Model) center(s string) string {
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, s)
}

func (m Model) mainView() string {
	var b strings.Builder

	tabs := []string{logoStyle.Render("⚡ warp")}
	for t := tabID(0); t < tabCount; t++ {
		st := tabStyle
		if t == m.tab {
			st = tabActiveStyle
		}
		label := fmt.Sprintf("%d %s", t+1, tabNames[t])
		if t == tabTunnels {
			if n := m.runningCount(); n > 0 {
				label += fmt.Sprintf(" (%d up)", n)
			}
		}
		tabs = append(tabs, zone.Mark(fmt.Sprintf("tab-%d", t), st.Render(label)))
	}
	b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, tabs...) + "\n")

	switch {
	case m.searching:
		b.WriteString(zone.Mark("search", searchStyle.Render(" search ")+" "+m.search.View()) + "\n")
	case m.query[m.tab] != "":
		b.WriteString(zone.Mark("search", dimStyle.Render(fmt.Sprintf(" filter: %q  (ctrl+r to edit, esc to clear)", m.query[m.tab]))) + "\n")
	default:
		b.WriteString("\n")
	}

	rows, header, empty := m.rows()
	b.WriteString(headerStyle.Render(truncate(header, m.width)) + "\n")
	lh := m.listHeight()
	lines := 0
	if len(rows) == 0 {
		if m.query[m.tab] != "" {
			empty = "Nothing matches the filter."
		}
		b.WriteString(dimStyle.Render("  "+empty) + "\n")
		lines++
	}
	start := m.offset[m.tab]
	for i := start; i < len(rows) && i < start+lh; i++ {
		st := rowStyle
		if rows[i].folder {
			st = folderStyle
		}
		prefix := "  "
		if i == m.cursor[m.tab] {
			st = rowSelectedStyle
			prefix = "› "
		}
		line := st.Width(m.width).Render(truncate(prefix+safe.Line(rows[i].text), m.width))
		b.WriteString(zone.Mark(fmt.Sprintf("item-%d", i), line) + "\n")
		lines++
	}
	for ; lines < lh; lines++ {
		b.WriteString("\n")
	}

	b.WriteString("\n")
	status, isErr := m.status, m.statusErr
	if m.tab == tabTunnels { // a selected failed tunnel keeps saying why
		if t := m.selectedTunnel(); t != nil && !m.busy[t.ID] && !m.running[t.ID] {
			if reason, ok := m.failed[t.ID]; ok {
				status, isErr = safe.Line(t.Name+" failed: "+reason+" · L shows the ssh log"), true
			}
		}
	}
	if isErr {
		b.WriteString(errStyle.Render(truncate(status, m.width)))
	} else {
		b.WriteString(okStyle.Render(truncate(status, m.width)))
	}
	b.WriteString("\n")

	var btns []string
	for _, bt := range m.buttons() {
		btns = append(btns, zone.Mark("btn-"+bt.id, buttonStyle.Render(bt.label)), " ")
	}
	b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, btns...) + "\n")
	help := "←/→ tabs · ↑/↓ select · enter open · click to select, click again to open · q quit"
	if searchable(m.tab) {
		help = "←/→ tabs · ↑/↓ select · ctrl+r search hosts & folders · click twice to open · q quit"
	}
	b.WriteString(dimStyle.Render(truncate(help, m.width)))
	return b.String()
}

func (m Model) runningCount() int {
	n := 0
	for _, t := range m.cfg.Tunnels {
		if m.running[t.ID] {
			n++
		}
	}
	return n
}

// tunnelKind names a tunnel type in plain words.
func tunnelKind(t config.Tunnel) string {
	switch t.Type {
	case config.TunnelRemote:
		return "to this PC"
	case config.TunnelDynamic:
		return "SOCKS proxy"
	default:
		return "to server"
	}
}

func showBind(b string) string {
	switch b {
	case "", "127.0.0.1", "localhost", "::1":
		return "localhost"
	case "0.0.0.0", "*", "::":
		return "all interfaces"
	}
	return b
}

// tunnelEnds says where a tunnel opens a port and where connections to it end up.
func (m Model) tunnelEnds(t config.Tunnel) (opens, goes string) {
	via := "(missing host)"
	if h := m.cfg.Host(t.HostID); h != nil {
		via = h.Name
	}
	target := t.TargetHost
	if target == "" {
		target = "localhost"
	}
	switch t.Type {
	case config.TunnelRemote:
		opens = fmt.Sprintf("%s:%d", via, t.ListenPort)
		if b := showBind(t.BindAddr); b != "localhost" {
			opens = fmt.Sprintf("%s %s:%d", via, b, t.ListenPort)
		}
		return opens, fmt.Sprintf("%s:%d via this PC", target, t.TargetPort)
	case config.TunnelDynamic:
		return fmt.Sprintf("%s:%d", showBind(t.BindAddr), t.ListenPort), "anywhere, via " + via
	default:
		return fmt.Sprintf("%s:%d", showBind(t.BindAddr), t.ListenPort),
			fmt.Sprintf("%s:%d via %s", target, t.TargetPort, via)
	}
}

// rowText is a rendered list line.
type rowText struct {
	text   string
	folder bool
}

// rows returns the lines of the current tab, a column header and an empty-state message.
func (m Model) rows() ([]rowText, string, string) {
	var out []rowText
	list := m.listRows(m.tab)
	folderLine := func(r listRow, what string) rowText {
		arrow := "▾"
		if m.collapsed[m.tab][r.folder] && m.query[m.tab] == "" {
			arrow = "▸"
		}
		noun := what
		if r.total == 1 {
			noun = strings.TrimSuffix(what, "s")
		}
		count := fmt.Sprintf("%d %s", r.total, noun)
		switch {
		case r.total == 0:
			count = "empty"
		case r.shown != r.total && m.query[m.tab] != "":
			count = fmt.Sprintf("%d of %d %s", r.shown, r.total, what)
		}
		return rowText{text: arrow + " " + r.folder + "  ·  " + count, folder: true}
	}
	indent := func(r listRow, name string) string {
		if r.folder != "" {
			return "   " + name
		}
		return name
	}
	switch m.tab {
	case tabHosts:
		nw, dw, pw, iw, uw := m.hostColumns()
		now := time.Now()
		for _, r := range list {
			if r.isFolder {
				out = append(out, folderLine(r, "hosts"))
				continue
			}
			h := m.cfg.Hosts[r.idx]
			prof := ""
			if p := m.cfg.Profile(h.ProfileID); p != nil {
				prof = p.Name
			}
			lastIP := h.LastIP
			if lastIP == "" && net.ParseIP(h.Address) != nil {
				lastIP = h.Address
			}
			if lastIP == "" {
				lastIP = "-"
			}
			out = append(out, rowText{text: cols(indent(r, h.Name), nw, sshx.Destination(m.cfg, h), dw, prof, pw, lastIP, iw, ago(h.LastUsed, now), uw)})
		}
		return out, "  " + cols("NAME", nw, "DESTINATION", dw, "PROFILE", pw, "LAST IP", iw, "LAST USED", uw),
			"No hosts yet. Press a (or click Add) to create one, or n for a folder."
	case tabTunnels:
		ow := 24
		for _, r := range list {
			if r.isFolder {
				out = append(out, folderLine(r, "tunnels"))
				continue
			}
			t := m.cfg.Tunnels[r.idx]
			state := "○ off"
			switch {
			case m.busy[t.ID]:
				state = "… wait"
			case m.running[t.ID]:
				state = "● on"
			case m.failed[t.ID] != "":
				state = "✗ failed"
			}
			opens, goes := m.tunnelEnds(t)
			out = append(out, rowText{text: cols(indent(r, t.Name), 20, state, 10, tunnelKind(t), 13, opens, ow) + "→ " + goes})
		}
		return out, "  " + cols("NAME", 20, "STATE", 10, "TYPE", 13, "OPENS AT", ow) + "  GOES TO",
			"No tunnels yet. Press a (or click Add) to create one, or n for a folder."
	case tabProfiles:
		for _, r := range list {
			p := m.cfg.Profiles[r.idx]
			auth := []string{}
			if p.KeyPath != "" {
				auth = append(auth, "key "+p.KeyPath)
			}
			if p.Secret != "" || p.LegacyPassword != "" {
				auth = append(auth, "password")
			}
			used := fmt.Sprintf("%d host(s)", m.cfg.HostsUsing(p.ID))
			out = append(out, rowText{text: cols(p.Name, 20, p.User, 16, strings.Join(auth, " + "), 40) + used})
		}
		return out, "  " + cols("NAME", 20, "USER", 16, "AUTH", 40) + "USED BY",
			"No profiles yet. Profiles hold a username, key and/or password you can reuse across hosts."
	default:
		for _, r := range list {
			si := settingsItems[r.idx]
			desc := si.desc
			if r.idx == actTheme {
				desc = "colour scheme · now " + currentTheme.Label
			}
			out = append(out, rowText{text: cols(si.title, 22, desc, 60)})
		}
		return out, "", ""
	}
}

func (m Model) confirmView() string {
	yes, no := buttonStyle, buttonActiveStyle
	if m.confirm.yes {
		yes, no = buttonActiveStyle, buttonStyle
	}
	return boxStyle.Render(titleStyle.Render("Confirm") + "\n\n" + safe.Text(m.confirm.message) + "\n\n" +
		zone.Mark("confirm-yes", yes.Render("y Yes")) + " " + zone.Mark("confirm-no", no.Render("n No")))
}

func (m Model) outputView() string {
	body := safe.Text(m.output.body) // git and ssh output can contain server-sent text
	maxLines := m.height - 12
	if maxLines < 5 {
		maxLines = 5
	}
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	if len(lines) > maxLines {
		lines = append([]string{dimStyle.Render("…")}, lines[len(lines)-maxLines:]...)
	}
	maxW := m.width - 10
	for i, l := range lines {
		lines[i] = truncate(l, maxW)
	}
	body = strings.Join(lines, "\n")

	footer := dimStyle.Render("Working, please wait…")
	if !m.output.running {
		footer = zone.Mark("output-back", buttonActiveStyle.Render("⏎ Back"))
	}
	title := titleStyle.Render(m.output.title)
	if m.output.failed {
		title = errStyle.Bold(true).Render(m.output.title + " — failed")
	}
	return boxStyle.Render(title + "\n\n" + body + "\n\n" + footer)
}

// ---------------------------------------------------------------- helpers

// lastLine is an io.Writer that remembers the last non-empty line written to it.
type lastLine struct {
	buf  []byte
	last string
}

func (l *lastLine) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			break
		}
		if line := strings.TrimSpace(string(l.buf[:i])); line != "" {
			l.last = line
		}
		l.buf = l.buf[i+1:]
	}
	if len(l.buf) > 4096 {
		l.buf = l.buf[len(l.buf)-4096:]
	}
	return len(p), nil
}

func (l *lastLine) String() string {
	if line := strings.TrimSpace(string(l.buf)); line != "" {
		return line
	}
	return l.last
}

// cols lays out pairs of (text, width) as fixed-width columns.
func cols(parts ...any) string {
	var b strings.Builder
	for i := 0; i+1 < len(parts); i += 2 {
		s, _ := parts[i].(string)
		w, _ := parts[i+1].(int)
		s = truncate(s, w-1)
		b.WriteString(s + strings.Repeat(" ", max(0, w-lipgloss.Width(s))))
	}
	return b.String()
}

func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	if w == 1 {
		return "…"
	}
	return string(r[:w-1]) + "…"
}
