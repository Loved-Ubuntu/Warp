// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package fm

import (
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"

	"github.com/Loved-Ubuntu/Warp/internal/remote"
	"github.com/Loved-Ubuntu/Warp/internal/safe"
)

// ---------------------------------------------------------------- panel

type panel struct {
	fs      FS
	path    string
	entries []Entry
	cursor  int
	offset  int
	marked  map[string]bool
	hidden  bool // hide dotfiles
	err     string
}

func newPanel(f FS) *panel {
	p := &panel{fs: f, marked: map[string]bool{}}
	start, err := f.Start()
	if err != nil {
		start = "/"
	}
	p.path = start
	p.load("")
	return p
}

func (p *panel) load(selectName string) {
	p.err = ""
	entries, err := p.fs.ReadDir(p.path)
	if err != nil {
		p.err = err.Error()
	}
	var list []Entry
	for _, e := range entries {
		if p.hidden && strings.HasPrefix(e.Name, ".") {
			continue
		}
		list = append(list, e)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Dir != list[j].Dir {
			return list[i].Dir
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
	if p.path != "/" {
		list = append([]Entry{{Name: "..", Dir: true}}, list...)
	}
	p.entries = list
	for name := range p.marked {
		if !p.has(name) {
			delete(p.marked, name)
		}
	}
	p.cursor = 0
	for i, e := range list {
		if e.Name == selectName {
			p.cursor = i
		}
	}
}

func (p *panel) has(name string) bool {
	for _, e := range p.entries {
		if e.Name == name {
			return true
		}
	}
	return false
}

func (p *panel) current() *Entry {
	if p.cursor >= 0 && p.cursor < len(p.entries) {
		return &p.entries[p.cursor]
	}
	return nil
}

func (p *panel) move(delta, rows int) {
	p.cursor += delta
	if p.cursor >= len(p.entries) {
		p.cursor = len(p.entries) - 1
	}
	if p.cursor < 0 {
		p.cursor = 0
	}
	if p.cursor < p.offset {
		p.offset = p.cursor
	}
	if rows > 0 && p.cursor >= p.offset+rows {
		p.offset = p.cursor - rows + 1
	}
}

func (p *panel) cd(dir string) {
	prev := ""
	if dir == p.fs.Dir(p.path) {
		prev = lastElem(p.path)
	}
	old := p.path
	p.path = dir
	p.offset = 0
	p.marked = map[string]bool{}
	p.load(prev)
	if p.err != "" && old != dir {
		err := p.err
		p.path = old
		p.load("")
		p.err = err
	}
}

func lastElem(p string) string {
	p = strings.TrimRight(p, "/\\")
	if i := strings.LastIndexAny(p, "/\\"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// selection is the marked names, or the entry under the cursor.
func (p *panel) selection() []string {
	var names []string
	for _, e := range p.entries {
		if p.marked[e.Name] {
			names = append(names, e.Name)
		}
	}
	if len(names) == 0 {
		if e := p.current(); e != nil && e.Name != ".." {
			names = []string{e.Name}
		}
	}
	return names
}

// ---------------------------------------------------------------- dialogs

type dialogKind int

const (
	dlgConfirm dialogKind = iota
	dlgInput
	dlgMessage
)

type dialog struct {
	kind    dialogKind
	title   string
	text    string
	input   textinput.Model
	yes     bool
	onOK    func(m *Model, value string) tea.Cmd
	onClose func(m *Model) tea.Cmd // message dialogs and "no"
	danger  bool
}

// ---------------------------------------------------------------- model

type state int

const (
	stConnecting state = iota
	stReady
	stClosed
)

type dialMsg struct {
	sess *remote.Session
	err  error
}

type jobDoneMsg struct {
	j   *job
	err error
}

type tickMsg struct{}

// ConnectedMsg tells the parent which IP the session used.
type ConnectedMsg struct{ IP string }

// Model is the file manager. It is embedded in warp's main UI and can also run on its own.
type Model struct {
	target   remote.Target
	sess     *remote.Session
	state    state
	attempts int

	width, height int
	panels        [2]*panel
	active        int
	dialog        *dialog
	job           *job
	status        string
}

// New starts connecting to the target.
func New(t remote.Target) (*Model, tea.Cmd) {
	m := &Model{target: t, active: 0}
	return m, m.dial()
}

func (m *Model) dial() tea.Cmd {
	m.state = stConnecting
	t := m.target
	return func() tea.Msg {
		s, err := remote.Dial(t)
		return dialMsg{sess: s, err: err}
	}
}

// Done reports whether the user closed the file manager.
func (m *Model) Done() bool { return m.state == stClosed }

// Close releases the connection.
func (m *Model) Close() {
	if m.job != nil {
		m.job.cancel.Store(true)
	}
	if m.sess != nil {
		m.sess.Close()
		m.sess = nil
	}
	m.state = stClosed
}

func (m *Model) quit() tea.Cmd {
	m.Close()
	return nil
}

func (m *Model) rows() int {
	// top bar, border×2, path, header, separator, info, status, keys
	r := m.height - 9
	if r < 1 {
		r = 1
	}
	return r
}

func (m *Model) message(title, text string, onClose func(m *Model) tea.Cmd) {
	m.dialog = &dialog{kind: dlgMessage, title: title, text: text, onClose: onClose}
}

func (m *Model) confirm(title, text string, danger bool, onYes func(m *Model, _ string) tea.Cmd) {
	m.dialog = &dialog{kind: dlgConfirm, title: title, text: text, yes: !danger, danger: danger, onOK: onYes}
}

func (m *Model) prompt(title, text, value string, password bool, onOK func(m *Model, value string) tea.Cmd) tea.Cmd {
	ti := textinput.New()
	ti.Prompt = ""
	ti.CharLimit = 4096
	ti.Width = 50
	ti.SetValue(value)
	ti.CursorEnd()
	if password {
		ti.EchoMode = textinput.EchoPassword
		ti.EchoCharacter = '•'
	}
	ti.Focus()
	m.dialog = &dialog{kind: dlgInput, title: title, text: text, input: ti, onOK: onOK}
	return textinput.Blink
}

// Update handles a message.
func (m *Model) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return nil
	case dialMsg:
		return m.onDial(msg)
	case jobDoneMsg:
		return m.onJobDone(msg)
	case tickMsg:
		if m.job != nil {
			return tick()
		}
		return nil
	}

	if m.dialog != nil {
		return m.updateDialog(msg)
	}
	if m.job != nil {
		if k, ok := msg.(tea.KeyMsg); ok && (k.String() == "esc" || k.String() == "ctrl+c") {
			m.job.cancel.Store(true)
		}
		if mm, ok := msg.(tea.MouseMsg); ok && isClick(mm) && zone.Get("fm-cancel").InBounds(mm) {
			m.job.cancel.Store(true)
		}
		return nil
	}
	if m.state == stConnecting {
		if k, ok := msg.(tea.KeyMsg); ok && (k.String() == "esc" || k.String() == "q") {
			return m.quit()
		}
		return nil
	}
	if m.state != stReady {
		return nil
	}

	switch msg := msg.(type) {
	case tea.KeyMsg:
		return m.handleKey(msg.String())
	case tea.MouseMsg:
		return m.handleMouse(msg)
	}
	return nil
}

func (m *Model) onDial(msg dialMsg) tea.Cmd {
	if m.state == stClosed {
		if msg.sess != nil {
			msg.sess.Close()
		}
		return nil
	}
	var hk *remote.HostKeyError
	var ae *remote.AuthError
	switch {
	case msg.err == nil:
		m.sess = msg.sess
		m.state = stReady
		m.panels[0] = newPanel(localFS{})
		label := m.target.User + "@" + m.target.Name
		m.panels[1] = newPanel(remoteFS{c: msg.sess.SFTP, label: label})
		ip := ""
		if addr, ok := msg.sess.SSH.RemoteAddr().(*net.TCPAddr); ok {
			ip = addr.IP.String()
		}
		return func() tea.Msg { return ConnectedMsg{IP: ip} }
	case errors.As(msg.err, &hk) && !hk.Mismatch:
		m.confirm("Unknown host",
			fmt.Sprintf("The authenticity of %s can't be established.\nKey fingerprint: %s\n\nTrust this host and add it to ~/.ssh/known_hosts?", hk.HostPort, hk.Fingerprint),
			false,
			func(m *Model, _ string) tea.Cmd {
				if err := remote.TrustHostKey(hk); err != nil {
					m.message("Error", err.Error(), (*Model).quit)
					return nil
				}
				return m.dial()
			})
		m.dialog.onClose = (*Model).quit
	case errors.As(msg.err, &ae) && m.attempts < 3:
		m.attempts++
		text := fmt.Sprintf("%s\n\nPassword for %s@%s:", msg.err, m.target.User, m.target.Address)
		return m.prompt("Password", text, "", true, func(m *Model, v string) tea.Cmd {
			m.target.Password = v
			return m.dial()
		})
	default:
		m.message("Connection failed", msg.err.Error(), (*Model).quit)
	}
	if m.dialog != nil && m.dialog.onClose == nil {
		m.dialog.onClose = (*Model).quit
	}
	return nil
}

func (m *Model) onJobDone(msg jobDoneMsg) tea.Cmd {
	j := msg.j
	m.job = nil
	for _, p := range m.panels {
		sel := ""
		if e := p.current(); e != nil {
			sel = e.Name
		}
		p.marked = map[string]bool{}
		p.load(sel)
		p.move(0, m.rows())
	}
	verb := "Copied"
	if j.kind == jobDelete {
		verb = "Deleted"
	}
	switch {
	case errors.Is(msg.err, errCanceled):
		m.status = "Canceled"
	case msg.err != nil:
		m.message("Error", msg.err.Error(), nil)
	default:
		m.status = fmt.Sprintf("%s %d item(s) in %s", verb, len(j.names), time.Since(j.started).Round(100*time.Millisecond))
		if n := j.skipped.Load(); n > 0 {
			m.status += fmt.Sprintf(" (skipped %d special file(s): devices, pipes or sockets)", n)
		}
	}
	return nil
}

func tick() tea.Cmd {
	return tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *Model) startJob(j *job) tea.Cmd {
	m.job = j
	return tea.Batch(tick(), func() tea.Msg { return jobDoneMsg{j: j, err: j.run()} })
}

func (m *Model) handleKey(k string) tea.Cmd {
	p := m.panels[m.active]
	rows := m.rows()
	switch k {
	case "f10", "q", "esc":
		return m.quit()
	case "tab", "shift+tab", "left", "right":
		m.active = 1 - m.active
	case "up", "k":
		p.move(-1, rows)
	case "down", "j":
		p.move(1, rows)
	case "pgup":
		p.move(-rows, rows)
	case "pgdown":
		p.move(rows, rows)
	case "home", "g":
		p.move(-1<<30, rows)
	case "end", "G":
		p.move(1<<30, rows)
	case "enter":
		m.open(p)
	case "backspace":
		p.cd(p.fs.Dir(p.path))
		p.move(0, rows)
	case " ", "insert":
		if e := p.current(); e != nil && e.Name != ".." {
			p.marked[e.Name] = !p.marked[e.Name]
			if !p.marked[e.Name] {
				delete(p.marked, e.Name)
			}
		}
		p.move(1, rows)
	case "*":
		for _, e := range p.entries {
			if e.Name == ".." {
				continue
			}
			if p.marked[e.Name] {
				delete(p.marked, e.Name)
			} else {
				p.marked[e.Name] = true
			}
		}
	case ".":
		p.hidden = !p.hidden
		sel := ""
		if e := p.current(); e != nil {
			sel = e.Name
		}
		p.load(sel)
		p.move(0, rows)
	case "ctrl+r":
		for _, pp := range m.panels {
			sel := ""
			if e := pp.current(); e != nil {
				sel = e.Name
			}
			pp.load(sel)
			pp.move(0, rows)
		}
	case "f5", "c":
		return m.copyAction()
	case "f6", "r":
		return m.renameAction()
	case "f7", "n":
		return m.mkdirAction()
	case "f8", "d", "delete":
		m.deleteAction()
	}
	return nil
}

func (m *Model) open(p *panel) {
	e := p.current()
	if e == nil || !e.Dir {
		return
	}
	if e.Name == ".." {
		p.cd(p.fs.Dir(p.path))
	} else {
		p.cd(p.fs.Join(p.path, e.Name))
	}
	p.move(0, m.rows())
}

func (m *Model) copyAction() tea.Cmd {
	src, dst := m.panels[m.active], m.panels[1-m.active]
	names := src.selection()
	if len(names) == 0 {
		return nil
	}
	what := fmt.Sprintf("%q", names[0])
	if len(names) > 1 {
		what = fmt.Sprintf("%d items", len(names))
	}
	return m.prompt("Copy", fmt.Sprintf("Copy %s from %s to (%s):", what, src.fs.Label(), dst.fs.Label()), dst.path, false,
		func(m *Model, dir string) tea.Cmd {
			dir = strings.TrimSpace(dir)
			if dir == "" {
				return nil
			}
			if !dst.fs.IsAbs(dir) {
				dir = dst.fs.Join(dst.path, dir)
			}
			if e, err := dst.fs.Stat(dir); err != nil || !e.Dir {
				m.message("Error", dir+" is not a directory on "+dst.fs.Label(), nil)
				return nil
			}
			j := &job{kind: jobCopy, src: src.fs, dst: dst.fs, srcDir: src.path, dstDir: dir, names: names}
			var clash []string
			for _, n := range names {
				if exists(dst.fs, dst.fs.Join(dir, n)) {
					clash = append(clash, n)
				}
			}
			if len(clash) == 0 {
				return m.startJob(j)
			}
			list := strings.Join(clash, ", ")
			if len(clash) > 5 {
				list = strings.Join(clash[:5], ", ") + fmt.Sprintf(" and %d more", len(clash)-5)
			}
			m.confirm("Overwrite?", "Already exists in the destination:\n"+list+"\n\nOverwrite?", true,
				func(m *Model, _ string) tea.Cmd { return m.startJob(j) })
			return nil
		})
}

func (m *Model) renameAction() tea.Cmd {
	p := m.panels[m.active]
	e := p.current()
	if e == nil || e.Name == ".." {
		return nil
	}
	old := e.Name
	return m.prompt("Rename / move", fmt.Sprintf("Rename %q to (name or path on %s):", old, p.fs.Label()), old, false,
		func(m *Model, v string) tea.Cmd {
			v = strings.TrimSpace(v)
			if v == "" || v == old {
				return nil
			}
			to := v
			if !p.fs.IsAbs(to) {
				to = p.fs.Join(p.path, v)
			}
			if de, err := p.fs.Stat(to); err == nil && de.Dir {
				to = p.fs.Join(to, old) // moving into a directory
			}
			if err := p.fs.Rename(p.fs.Join(p.path, old), to); err != nil {
				m.message("Error", err.Error(), nil)
				return nil
			}
			p.load(lastElem(to))
			p.move(0, m.rows())
			m.status = "Renamed " + old
			return nil
		})
}

func (m *Model) mkdirAction() tea.Cmd {
	p := m.panels[m.active]
	return m.prompt("Make directory", "New directory in "+p.path+":", "", false, func(m *Model, v string) tea.Cmd {
		v = strings.TrimSpace(v)
		if v == "" {
			return nil
		}
		if err := p.fs.Mkdir(p.fs.Join(p.path, v)); err != nil {
			m.message("Error", err.Error(), nil)
			return nil
		}
		p.load(lastElem(v))
		p.move(0, m.rows())
		return nil
	})
}

func (m *Model) deleteAction() {
	p := m.panels[m.active]
	names := p.selection()
	if len(names) == 0 {
		return
	}
	what := fmt.Sprintf("%q", names[0])
	if len(names) > 1 {
		what = fmt.Sprintf("%d items", len(names))
	}
	m.confirm("Delete", fmt.Sprintf("Delete %s on %s?\nDirectories are deleted with everything in them.", what, p.fs.Label()), true,
		func(m *Model, _ string) tea.Cmd {
			return m.startJob(&job{kind: jobDelete, src: p.fs, srcDir: p.path, names: names})
		})
}

func isClick(msg tea.MouseMsg) bool {
	return msg.Action == tea.MouseActionRelease && msg.Button == tea.MouseButtonLeft
}

func (m *Model) handleMouse(msg tea.MouseMsg) tea.Cmd {
	rows := m.rows()
	switch msg.Button {
	case tea.MouseButtonWheelUp, tea.MouseButtonWheelDown:
		d := 3
		if msg.Button == tea.MouseButtonWheelUp {
			d = -3
		}
		for i := range m.panels {
			if zone.Get(fmt.Sprintf("fm-panel-%d", i)).InBounds(msg) {
				m.active = i
			}
		}
		m.panels[m.active].move(d, rows)
		return nil
	}
	if !isClick(msg) {
		return nil
	}
	for _, f := range fkeys {
		if zone.Get("fm-key-" + f.key).InBounds(msg) {
			return m.handleKey(f.key)
		}
	}
	for i, p := range m.panels {
		for r := p.offset; r < len(p.entries) && r < p.offset+rows; r++ {
			if zone.Get(fmt.Sprintf("fm-%d-%d", i, r)).InBounds(msg) {
				if m.active == i && p.cursor == r {
					m.open(p)
				} else {
					m.active = i
					p.cursor = r
					p.move(0, rows)
				}
				return nil
			}
		}
		if zone.Get(fmt.Sprintf("fm-panel-%d", i)).InBounds(msg) {
			m.active = i
		}
	}
	return nil
}

func (m *Model) updateDialog(msg tea.Msg) tea.Cmd {
	d := m.dialog
	ok := func() tea.Cmd {
		m.dialog = nil
		if d.kind == dlgMessage {
			if d.onClose != nil {
				return d.onClose(m)
			}
			return nil
		}
		if d.onOK != nil {
			return d.onOK(m, d.input.Value())
		}
		return nil
	}
	cancel := func() tea.Cmd {
		m.dialog = nil
		if d.onClose != nil {
			return d.onClose(m)
		}
		return nil
	}
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "esc":
			return cancel()
		case "enter":
			if d.kind == dlgConfirm && !d.yes {
				return cancel()
			}
			return ok()
		}
		if d.kind == dlgConfirm {
			switch msg.String() {
			case "y":
				return ok()
			case "n":
				return cancel()
			case "left", "right", "tab", "shift+tab":
				d.yes = !d.yes
			}
			return nil
		}
		if d.kind == dlgInput {
			var cmd tea.Cmd
			d.input, cmd = d.input.Update(msg)
			return cmd
		}
	case tea.MouseMsg:
		if isClick(msg) {
			if zone.Get("fm-dlg-ok").InBounds(msg) {
				return ok()
			}
			if zone.Get("fm-dlg-cancel").InBounds(msg) {
				return cancel()
			}
		}
	}
	return nil
}

// ---------------------------------------------------------------- view

type fkey struct{ num, key, label string }

var fkeys = []fkey{
	{"5", "f5", "Copy"},
	{"6", "f6", "RenMov"},
	{"7", "f7", "Mkdir"},
	{"8", "f8", "Delete"},
	{"", "tab", "Switch"},
	{"", "ctrl+r", "Reload"},
	{"10", "f10", "Quit"},
}

var (
	cBlue    = lipgloss.Color("4")
	cCyan    = lipgloss.Color("6")
	cBlack   = lipgloss.Color("0")
	cWhite   = lipgloss.Color("15")
	cGray    = lipgloss.Color("7")
	cYellow  = lipgloss.Color("11")
	cGreen   = lipgloss.Color("10")
	sBase    = lipgloss.NewStyle().Background(cBlue).Foreground(cGray)
	sDir     = sBase.Foreground(cWhite).Bold(true)
	sExec    = sBase.Foreground(cGreen).Bold(true)
	sMarked  = sBase.Foreground(cYellow).Bold(true)
	sHead    = sBase.Foreground(cYellow).Bold(true)
	sCursor  = lipgloss.NewStyle().Background(cCyan).Foreground(cBlack)
	sCurMark = sCursor.Foreground(cYellow).Bold(true)
	sPathAct = lipgloss.NewStyle().Background(cCyan).Foreground(cBlack).Bold(true)
	sBar     = lipgloss.NewStyle().Background(cCyan).Foreground(cBlack)
	sKeyNum  = lipgloss.NewStyle().Foreground(cWhite).Bold(true)
	sKeyLbl  = lipgloss.NewStyle().Background(cCyan).Foreground(cBlack)
	sDlg     = lipgloss.NewStyle().Background(lipgloss.Color("7")).Foreground(cBlack)
	sDlgRed  = lipgloss.NewStyle().Background(lipgloss.Color("1")).Foreground(cWhite)
	sBtn     = lipgloss.NewStyle().Padding(0, 1)
	sBtnAct  = sBtn.Background(cCyan).Foreground(cBlack).Bold(true)
)

// View renders the file manager.
func (m *Model) View() string {
	if m.width == 0 {
		return ""
	}
	var main string
	if m.state == stConnecting || m.panels[0] == nil {
		main = lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center,
			sDlg.Padding(1, 3).Render(fmt.Sprintf("Connecting to %s@%s:%d …\n\nesc to cancel", m.target.User, m.target.Address, m.target.Port)),
			lipgloss.WithWhitespaceBackground(cBlue))
	} else {
		main = m.mainView()
	}
	if m.dialog != nil {
		return overlay(main, m.dialogView(), m.width, m.height)
	}
	if m.job != nil {
		return overlay(main, m.jobView(), m.width, m.height)
	}
	return main
}

func (m *Model) mainView() string {
	top := sBar.Width(m.width).Render(truncate(fmt.Sprintf(" warp sftp · %s@%s  —  F5 copy · F6 rename · F7 mkdir · F8 delete · space mark · . hidden", m.target.User, m.target.Name), m.width))
	lw := m.width / 2
	rw := m.width - lw
	left := zone.Mark("fm-panel-0", m.panelView(0, lw))
	right := zone.Mark("fm-panel-1", m.panelView(1, rw))
	body := lipgloss.JoinHorizontal(lipgloss.Top, left, right)

	status := m.status
	if p := m.panels[m.active]; p.err != "" {
		status = "error: " + p.err
	}
	statusLine := truncate(safe.Line(status), m.width)

	var keys []string
	for _, f := range fkeys {
		label := f.num
		if label == "" {
			label = f.key
		}
		keys = append(keys, zone.Mark("fm-key-"+f.key, sKeyNum.Render(label)+sKeyLbl.Render(f.label)))
	}
	keyLine := strings.Join(keys, " ")
	return lipgloss.JoinVertical(lipgloss.Left, top, body, statusLine, keyLine)
}

func (m *Model) panelView(i, width int) string {
	p := m.panels[i]
	inner := width - 2
	if inner < 20 {
		inner = 20
	}
	rows := m.rows()
	sizeW, timeW := 8, 12
	nameW := inner - sizeW - timeW - 2

	var lines []string
	title := safe.Line(" " + p.fs.Label() + ": " + p.path + " ")
	if m.active == i {
		lines = append(lines, sPathAct.Width(inner).Render(truncateLeft(title, inner)))
	} else {
		lines = append(lines, sBase.Width(inner).Render(truncateLeft(title, inner)))
	}
	lines = append(lines, sHead.Width(inner).Render(pad("Name", nameW)+"│"+padLeft("Size", sizeW)+"│"+pad("Modified", timeW)))

	for r := p.offset; r < p.offset+rows; r++ {
		if r >= len(p.entries) {
			lines = append(lines, sBase.Width(inner).Render(strings.Repeat(" ", nameW)+"│"+strings.Repeat(" ", sizeW)+"│"))
			continue
		}
		e := p.entries[r]
		name := safe.Line(e.Name)
		prefix := " "
		switch {
		case e.Dir && e.Name != "..":
			prefix = "/"
		case e.Link:
			prefix = "@"
		case e.Mode&0o111 != 0:
			prefix = "*"
		}
		if p.marked[e.Name] {
			prefix = "✓"
		}
		size := humanSize(e.Size)
		if e.Dir {
			size = "<DIR>"
			if e.Name == ".." {
				size = "<UP>"
			}
		}
		mod := ""
		if !e.ModTime.IsZero() {
			mod = fmtTime(e.ModTime)
		}
		text := pad(prefix+name, nameW) + "│" + padLeft(size, sizeW) + "│" + pad(mod, timeW)
		st := sBase
		switch {
		case p.marked[e.Name]:
			st = sMarked
		case e.Dir:
			st = sDir
		case e.Mode&0o111 != 0:
			st = sExec
		}
		if r == p.cursor && m.active == i {
			st = sCursor
			if p.marked[e.Name] {
				st = sCurMark
			}
		}
		lines = append(lines, zone.Mark(fmt.Sprintf("fm-%d-%d", i, r), st.Width(inner).Render(text)))
	}

	lines = append(lines, sBase.Foreground(cCyan).Render(strings.Repeat("─", inner)))
	info := ""
	if n := len(p.marked); n > 0 {
		var total int64
		for _, e := range p.entries {
			if p.marked[e.Name] && !e.Dir {
				total += e.Size
			}
		}
		info = fmt.Sprintf("%d marked, %s", n, humanSize(total))
	} else if e := p.current(); e != nil {
		info = fmt.Sprintf("%s  %s", e.Mode.String(), safe.Line(e.Name))
	}
	lines = append(lines, sBase.Width(inner).Render(truncate(info, inner)))

	box := lipgloss.NewStyle().Border(lipgloss.DoubleBorder()).BorderForeground(cCyan).BorderBackground(cBlue)
	return box.Render(strings.Join(lines, "\n"))
}

func (m *Model) dialogView() string {
	d := m.dialog
	st := sDlg
	if d.danger {
		st = sDlgRed
	}
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Bold(true).Render(d.title) + "\n\n")
	b.WriteString(safe.Text(d.text))
	if d.kind == dlgInput {
		b.WriteString("\n" + lipgloss.NewStyle().Background(cCyan).Foreground(cBlack).Width(52).Render(d.input.View()))
	}
	b.WriteString("\n\n")
	switch d.kind {
	case dlgMessage:
		b.WriteString(zone.Mark("fm-dlg-ok", sBtnAct.Render("[ OK ]")))
	case dlgConfirm:
		yes, no := sBtn, sBtnAct
		if d.yes {
			yes, no = sBtnAct, sBtn
		}
		b.WriteString(zone.Mark("fm-dlg-ok", yes.Render("[ Yes ]")) + "  " + zone.Mark("fm-dlg-cancel", no.Render("[ No ]")))
	default:
		b.WriteString(zone.Mark("fm-dlg-ok", sBtnAct.Render("[ OK ]")) + "  " + zone.Mark("fm-dlg-cancel", sBtn.Render("[ Cancel ]")))
	}
	w := m.width * 2 / 3
	if w > 80 {
		w = 80
	}
	return st.Padding(1, 2).Border(lipgloss.NormalBorder()).BorderBackground(st.GetBackground()).Width(w).Render(b.String())
}

func (m *Model) jobView() string {
	j := m.job
	total, done := j.total.Load(), j.done.Load()
	pct := 0.0
	if total > 0 {
		pct = float64(done) / float64(total)
	}
	if pct > 1 {
		pct = 1
	}
	barW := 40
	filled := int(pct * float64(barW))
	bar := strings.Repeat("█", filled) + strings.Repeat("░", barW-filled)
	var line string
	title := "Copying"
	if j.kind == jobDelete {
		title = "Deleting"
		line = fmt.Sprintf("%d / %d items", done, total)
	} else {
		speed := ""
		if el := time.Since(j.started).Seconds(); el > 0.5 {
			speed = "  " + humanSize(int64(float64(done)/el)) + "/s"
		}
		line = fmt.Sprintf("%s / %s%s", humanSize(done), humanSize(total), speed)
	}
	body := fmt.Sprintf("%s\n\n%s\n%s %3.0f%%\n%s\n\n%s", lipgloss.NewStyle().Bold(true).Render(title),
		truncate(safe.Line(j.Current()), barW+6), bar, pct*100, line, zone.Mark("fm-cancel", sBtnAct.Render("[ Cancel ]")))
	return sDlg.Padding(1, 2).Border(lipgloss.NormalBorder()).BorderBackground(sDlg.GetBackground()).Render(body)
}

// overlay draws box centred on top of base.
func overlay(base, box string, width, height int) string {
	baseLines := strings.Split(base, "\n")
	for len(baseLines) < height {
		baseLines = append(baseLines, "")
	}
	boxLines := strings.Split(box, "\n")
	bw := lipgloss.Width(box)
	top := (height - len(boxLines)) / 2
	left := (width - bw) / 2
	if top < 0 {
		top = 0
	}
	if left < 0 {
		left = 0
	}
	for i, bl := range boxLines {
		y := top + i
		if y >= len(baseLines) {
			break
		}
		baseLines[y] = strings.Repeat(" ", left) + bl
	}
	return strings.Join(baseLines, "\n")
}

// ---------------------------------------------------------------- helpers

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%c", float64(n)/float64(div), "KMGTPE"[exp])
}

func fmtTime(t time.Time) string {
	if time.Since(t) > 180*24*time.Hour || t.After(time.Now().Add(24*time.Hour)) {
		return t.Format("Jan 02  2006")
	}
	return t.Format("Jan 02 15:04")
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

func truncateLeft(s string, w int) string {
	r := []rune(s)
	if len(r) <= w || w < 2 {
		return s
	}
	return "…" + string(r[len(r)-w+1:])
}

func pad(s string, w int) string {
	s = truncate(s, w)
	return s + strings.Repeat(" ", max(0, w-lipgloss.Width(s)))
}

func padLeft(s string, w int) string {
	s = truncate(s, w)
	return strings.Repeat(" ", max(0, w-lipgloss.Width(s))) + s
}
