// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package ui

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	zone "github.com/lrstanley/bubblezone"

	"github.com/Loved-Ubuntu/Warp/internal/config"
	"github.com/Loved-Ubuntu/Warp/internal/safe"
)

type pickEntry struct {
	name   string
	dir    bool
	key    bool // looks like a private key
	public bool // .pub file
	mode   os.FileMode
}

// picker is a modal file browser for choosing a private key.
type picker struct {
	dir        string
	entries    []pickEntry
	cursor     int
	offset     int
	showHidden bool
	anyFile    bool // choosing any file (an export), not a private key
	warn       string
	confirm    string // path that needs a second Enter because it isn't a key
}

type pickResult int

const (
	pickContinue pickResult = iota
	pickSelected
	pickCancel
)

// newPicker opens in the folder of the current value, else ~/.ssh (keys) or home.
func newPicker(current string, anyFile bool) *picker {
	home, _ := os.UserHomeDir()
	dir := home
	if st, err := os.Stat(filepath.Join(home, ".ssh")); err == nil && st.IsDir() && !anyFile {
		dir = filepath.Join(home, ".ssh")
	}
	p := &picker{dir: dir, anyFile: anyFile}
	sel := ""
	if current != "" {
		c := config.ExpandHome(current)
		if st, err := os.Stat(filepath.Dir(c)); err == nil && st.IsDir() {
			p.dir, sel = filepath.Dir(c), filepath.Base(c)
		}
	}
	p.load(sel)
	return p
}

func (p *picker) load(selectName string) {
	p.entries, p.warn, p.confirm = nil, "", ""
	p.cursor, p.offset = 0, 0
	if p.dir != "/" {
		p.entries = append(p.entries, pickEntry{name: "..", dir: true})
	}
	items, err := os.ReadDir(p.dir)
	if err != nil {
		p.warn = err.Error()
	}
	var dirs, files []pickEntry
	for _, it := range items {
		name := it.Name()
		if !p.showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(p.dir, name)
		st, err := os.Stat(full) // follow symlinks
		if err != nil {
			continue
		}
		e := pickEntry{name: name, dir: st.IsDir(), mode: st.Mode().Perm()}
		if e.dir {
			dirs = append(dirs, e)
			continue
		}
		e.public = strings.HasSuffix(name, ".pub")
		// only peek into regular files: opening a FIFO or device could block forever
		e.key = !e.public && st.Mode().IsRegular() && looksLikePrivateKey(full)
		files = append(files, e)
	}
	byName := func(s []pickEntry) {
		sort.Slice(s, func(i, j int) bool { return strings.ToLower(s[i].name) < strings.ToLower(s[j].name) })
	}
	byName(dirs)
	byName(files)
	// keys first, then other files
	sort.SliceStable(files, func(i, j int) bool { return files[i].key && !files[j].key })
	p.entries = append(p.entries, dirs...)
	p.entries = append(p.entries, files...)

	for i, e := range p.entries {
		preferred := e.key
		if p.anyFile {
			preferred = strings.HasSuffix(e.name, ".warp")
		}
		if (selectName != "" && e.name == selectName) || (selectName == "" && preferred) {
			p.cursor = i
			break
		}
	}
}

func looksLikePrivateKey(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 128)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	return bytes.Contains(head, []byte("PRIVATE KEY")) || bytes.HasPrefix(head, []byte("PuTTY-User-Key-File"))
}

func (p *picker) move(delta, height int) {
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
	if p.cursor >= p.offset+height {
		p.offset = p.cursor - height + 1
	}
	p.confirm = ""
}

func (p *picker) cd(dir string) {
	prev := filepath.Base(p.dir)
	up := dir == filepath.Dir(p.dir)
	p.dir = filepath.Clean(dir)
	if up {
		p.load(prev)
	} else {
		p.load("")
	}
}

// open enters a directory or chooses a file. It returns the chosen path, if any.
func (p *picker) open(height int) (string, bool) {
	if p.cursor < 0 || p.cursor >= len(p.entries) {
		return "", false
	}
	e := p.entries[p.cursor]
	if e.dir {
		p.cd(filepath.Join(p.dir, e.name))
		p.move(0, height)
		return "", false
	}
	full := filepath.Join(p.dir, e.name)
	if !e.key && !p.anyFile && p.confirm != full {
		p.confirm = full
		if e.public {
			p.warn = e.name + " is a public key; ssh needs the private key. Enter again to use it anyway."
		} else {
			p.warn = e.name + " does not look like a private key. Enter again to use it anyway."
		}
		return "", false
	}
	return compactHome(full), true
}

func compactHome(path string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(path, home+string(os.PathSeparator)) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}

func (p *picker) update(msg tea.Msg, height int) (pickResult, string) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "esc", "q":
			return pickCancel, ""
		case "up", "k":
			p.move(-1, height)
		case "down", "j":
			p.move(1, height)
		case "pgup":
			p.move(-height, height)
		case "pgdown":
			p.move(height, height)
		case "home", "g":
			p.move(-1<<30, height)
		case "end", "G":
			p.move(1<<30, height)
		case "backspace", "left", "h":
			p.cd(filepath.Dir(p.dir))
			p.move(0, height)
		case "right", "l":
			if p.cursor < len(p.entries) && p.entries[p.cursor].dir {
				p.open(height)
			}
		case "~":
			home, _ := os.UserHomeDir()
			p.cd(home)
		case ".":
			p.showHidden = !p.showHidden
			sel := ""
			if p.cursor < len(p.entries) {
				sel = p.entries[p.cursor].name
			}
			p.load(sel)
			p.move(0, height)
		case "enter":
			if path, ok := p.open(height); ok {
				return pickSelected, path
			}
		}
	case tea.MouseMsg:
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			p.move(-1, height)
			return pickContinue, ""
		case tea.MouseButtonWheelDown:
			p.move(1, height)
			return pickContinue, ""
		}
		if msg.Action != tea.MouseActionRelease || msg.Button != tea.MouseButtonLeft {
			return pickContinue, ""
		}
		switch {
		case zone.Get("pick-select").InBounds(msg):
			if path, ok := p.open(height); ok {
				return pickSelected, path
			}
			return pickContinue, ""
		case zone.Get("pick-up").InBounds(msg):
			p.cd(filepath.Dir(p.dir))
			p.move(0, height)
			return pickContinue, ""
		case zone.Get("pick-hidden").InBounds(msg):
			p.showHidden = !p.showHidden
			p.load("")
			return pickContinue, ""
		case zone.Get("pick-cancel").InBounds(msg):
			return pickCancel, ""
		}
		for i := p.offset; i < len(p.entries) && i < p.offset+height; i++ {
			if zone.Get(fmt.Sprintf("pick-%d", i)).InBounds(msg) {
				if p.cursor == i {
					if path, ok := p.open(height); ok {
						return pickSelected, path
					}
				} else {
					p.cursor = i
					p.move(0, height)
				}
				break
			}
		}
	}
	return pickContinue, ""
}

func (p *picker) view(width, height int) string {
	w := width - 8
	if w > 90 {
		w = 90
	}
	if w < 30 {
		w = 30
	}
	var b strings.Builder
	title := "Select private key"
	if p.anyFile {
		title = "Select file"
	}
	b.WriteString(titleStyle.Render(title) + "\n")
	b.WriteString(dimStyle.Render(truncate(safe.Line(compactHome(p.dir)), w)) + "\n\n")

	lines := 0
	for i := p.offset; i < len(p.entries) && i < p.offset+height; i++ {
		e := p.entries[i]
		name, tag := safe.Line(e.name), ""
		switch {
		case e.dir:
			name += "/"
		case e.key && e.mode&0o077 != 0:
			tag = fmt.Sprintf("private key · mode %04o is too open, run chmod 600", e.mode)
		case e.key:
			tag = "private key"
		case e.public:
			tag = "public key"
		}
		text := cols(name, 30, tag, w-32)
		st, prefix := rowStyle, "  "
		if i == p.cursor {
			st, prefix = rowSelectedStyle, "▸ "
		} else if !e.dir && !e.key {
			st = dimStyle
		}
		b.WriteString(zone.Mark(fmt.Sprintf("pick-%d", i), st.Width(w).Render(truncate(prefix+text, w))) + "\n")
		lines++
	}
	for ; lines < height; lines++ {
		b.WriteString("\n")
	}

	b.WriteString("\n")
	if p.warn != "" {
		b.WriteString(errStyle.Render(truncate(safe.Line(p.warn), w)))
	}
	b.WriteString("\n")
	hidden := "show hidden"
	if p.showHidden {
		hidden = "hide hidden"
	}
	b.WriteString(zone.Mark("pick-select", buttonActiveStyle.Render("⏎ Select")) + " " +
		zone.Mark("pick-up", buttonStyle.Render("← Up")) + " " +
		zone.Mark("pick-hidden", buttonStyle.Render(". "+hidden)) + " " +
		zone.Mark("pick-cancel", buttonStyle.Render("esc Cancel")) + "\n\n")
	b.WriteString(dimStyle.Render("↑/↓ move · enter open/select · ←/backspace up · ~ home · click to select, click again to open"))
	return boxStyle.Render(b.String())
}
