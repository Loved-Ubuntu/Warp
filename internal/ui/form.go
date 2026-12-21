// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"

	"github.com/Loved-Ubuntu/Warp/internal/safe"
)

type fieldKind int

const (
	fieldText fieldKind = iota
	fieldPassword
	fieldChoice
	fieldKeyPath // text input plus a Browse button that opens the file picker
)

const inputWidth = 40

type field struct {
	key, label, hint string
	kind             fieldKind
	input            textinput.Model
	options          []string // labels shown for a choice field
	values           []string // values stored for a choice field
	choice           int
	saved            bool // password field: a password is already saved (never shown)
	clear            bool // password field: remove the saved password on save
	pickAny          bool // path field: Browse picks any file, not just keys

	// Optional: label, hint and visibility that depend on other fields.
	labelFn func(f *form) string
	hintFn  func(f *form) string
	showFn  func(f *form) bool
}

func (fl *field) labelIn(f *form) string {
	if fl.labelFn != nil {
		return fl.labelFn(f)
	}
	return fl.label
}

func (fl *field) hintIn(f *form) string {
	if fl.hintFn != nil {
		return fl.hintFn(f)
	}
	return fl.hint
}

func textField(key, label, value, hint string) *field {
	ti := textinput.New()
	ti.Prompt = ""
	ti.CharLimit = 1024
	ti.Width = inputWidth
	ti.SetValue(value)
	return &field{key: key, label: label, hint: hint, kind: fieldText, input: ti}
}

func passwordField(key, label, value, hint string) *field {
	f := textField(key, label, value, hint)
	f.kind = fieldPassword
	f.input.EchoMode = textinput.EchoPassword
	f.input.EchoCharacter = '•'
	return f
}

// savedPasswordField edits a password without ever showing the saved one:
// leave it empty to keep it, type to replace it, ctrl+d to remove it.
func savedPasswordField(key, label string, saved bool, hint string) *field {
	f := passwordField(key, label, "", hint)
	f.saved = saved
	f.updatePlaceholder()
	return f
}

func (f *field) updatePlaceholder() {
	switch {
	case f.saved && f.clear:
		f.input.Placeholder = "(will be removed on save)"
	case f.saved:
		f.input.Placeholder = "•••••• saved · type to replace · ctrl+d to remove"
	default:
		f.input.Placeholder = ""
	}
}

func keyPathField(key, label, value, hint string) *field {
	f := textField(key, label, value, hint)
	f.kind = fieldKeyPath
	return f
}

// fileField is a path with a Browse button that picks any file.
func fileField(key, label, value, hint string) *field {
	f := keyPathField(key, label, value, hint)
	f.pickAny = true
	return f
}

func choiceField(key, label, hint string, options, values []string, current string) *field {
	f := &field{key: key, label: label, hint: hint, kind: fieldChoice, options: options, values: values}
	for i, v := range values {
		if v == current {
			f.choice = i
		}
	}
	return f
}

func (f *field) value() string {
	if f.kind == fieldChoice {
		if len(f.values) == 0 {
			return ""
		}
		return f.values[f.choice]
	}
	return strings.TrimSpace(f.input.Value())
}

func (f *field) cycle(delta int) {
	if n := len(f.options); n > 0 {
		f.choice = (f.choice + delta + n) % n
	}
}

// form is a modal editor made of fields plus Save/Cancel buttons.
type form struct {
	title  string
	intro  string // optional text under the title
	fields []*field
	focus  int // index into fields; len(fields) = Save, len(fields)+1 = Cancel
	err    string
	onSave func(m *Model, f *form) error
	// after runs once the form has closed after a successful save.
	after func(m *Model) tea.Cmd
	// onCancel runs instead of returning to the main screen.
	onCancel func(m *Model) tea.Cmd
	// onChange runs after every edit, for live previews.
	onChange func(f *form)
	// preview, when set, is drawn under the fields and redrawn on every edit.
	preview func(f *form) string
	// lockedReason is shown when saving needs the master password first.
	lockedReason string
}

// shown reports whether field i is currently visible.
func (f *form) shown(i int) bool {
	fl := f.fields[i]
	return fl.showFn == nil || fl.showFn(f)
}

// moveFocus moves to the next (delta 1) or previous (-1) visible field or button.
func (f *form) moveFocus(delta int) {
	n := len(f.fields) + 2
	i := f.focus
	for k := 0; k < n; k++ {
		i = (i + delta + n) % n
		if i >= len(f.fields) || f.shown(i) {
			break
		}
	}
	f.setFocus(i)
}

func (f *form) lastShown() int {
	for i := len(f.fields) - 1; i >= 0; i-- {
		if f.shown(i) {
			return i
		}
	}
	return -1
}

func (f *form) field(key string) *field {
	for _, fl := range f.fields {
		if fl.key == key {
			return fl
		}
	}
	return nil
}

// removed reports whether the user asked to remove a saved password.
func (f *form) removed(key string) bool {
	fl := f.field(key)
	return fl != nil && fl.clear && fl.value() == ""
}

func newForm(title string, fields []*field, onSave func(m *Model, f *form) error) *form {
	f := &form{title: title, fields: fields, onSave: onSave}
	f.setFocus(0)
	return f
}

func (f *form) get(key string) string {
	for _, fl := range f.fields {
		if fl.key == key {
			return fl.value()
		}
	}
	return ""
}

func (f *form) saveIdx() int   { return len(f.fields) }
func (f *form) cancelIdx() int { return len(f.fields) + 1 }

func (f *form) setFocus(i int) {
	n := len(f.fields) + 2
	f.focus = (i + n) % n
	for idx, fl := range f.fields {
		if idx == f.focus && fl.kind != fieldChoice {
			fl.input.Focus()
		} else {
			fl.input.Blur()
		}
	}
}

func (f *form) focused() *field {
	if f.focus < len(f.fields) {
		return f.fields[f.focus]
	}
	return nil
}

type formResult int

const (
	formContinue formResult = iota
	formSave
	formCancel
	formBrowse // open the file picker for the focused field
)

func (f *form) update(msg tea.Msg) (formResult, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		fl := f.focused()
		switch msg.String() {
		case "esc":
			return formCancel, nil
		case "ctrl+s":
			return formSave, nil
		case "ctrl+o":
			if fl != nil && fl.kind == fieldKeyPath {
				return formBrowse, nil
			}
			return formContinue, nil
		case "up", "shift+tab":
			f.moveFocus(-1)
			return formContinue, nil
		case "down", "tab":
			f.moveFocus(1)
			return formContinue, nil
		case "enter":
			switch {
			case f.focus == f.saveIdx():
				return formSave, nil
			case f.focus == f.cancelIdx():
				return formCancel, nil
			case f.focus == f.lastShown(): // Enter on the last field saves
				return formSave, nil
			default:
				f.moveFocus(1)
				return formContinue, nil
			}
		case "ctrl+d":
			if fl != nil && fl.kind == fieldPassword && fl.saved {
				fl.clear = !fl.clear
				fl.input.SetValue("")
				fl.updatePlaceholder()
			}
			return formContinue, nil
		case "ctrl+r":
			if fl != nil && fl.kind == fieldPassword {
				if fl.input.EchoMode == textinput.EchoPassword {
					fl.input.EchoMode = textinput.EchoNormal
				} else {
					fl.input.EchoMode = textinput.EchoPassword
				}
			}
			return formContinue, nil
		case "left", "right", " ":
			delta := 1
			if msg.String() == "left" {
				delta = -1
			}
			if fl == nil && msg.String() != " " { // on the buttons
				if f.focus == f.saveIdx() {
					f.setFocus(f.cancelIdx())
				} else {
					f.setFocus(f.saveIdx())
				}
				return formContinue, nil
			}
			if fl != nil && fl.kind == fieldChoice {
				fl.cycle(delta)
				return formContinue, nil
			}
		}
		if fl != nil && fl.kind != fieldChoice {
			var cmd tea.Cmd
			fl.input, cmd = fl.input.Update(msg)
			return formContinue, cmd
		}

	case tea.MouseMsg:
		if msg.Action != tea.MouseActionRelease || msg.Button != tea.MouseButtonLeft {
			return formContinue, nil
		}
		if zone.Get("form-save").InBounds(msg) {
			return formSave, nil
		}
		if zone.Get("form-cancel").InBounds(msg) {
			return formCancel, nil
		}
		for i, fl := range f.fields {
			if !f.shown(i) {
				continue
			}
			if fl.kind == fieldKeyPath && zone.Get(fmt.Sprintf("browse-%d", i)).InBounds(msg) {
				f.setFocus(i)
				return formBrowse, nil
			}
			if zone.Get(fmt.Sprintf("field-%d", i)).InBounds(msg) {
				if fl.kind == fieldChoice && f.focus == i {
					fl.cycle(1)
				}
				f.setFocus(i)
				return formContinue, textinput.Blink
			}
		}
	}
	return formContinue, nil
}

func (f *form) view() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render(f.title) + "\n\n")
	if f.intro != "" {
		b.WriteString(lipgloss.NewStyle().Width(16+inputWidth+12).Render(f.intro) + "\n\n")
	}

	for i, fl := range f.fields {
		if !f.shown(i) {
			continue
		}
		focused := i == f.focus
		label := labelStyle.Render(fl.labelIn(f))
		box := inputBoxStyle
		if focused {
			label = labelFocusStyle.Render(fl.labelIn(f))
			box = inputFocusStyle
		}
		var val string
		if fl.kind == fieldChoice {
			text := "(none)"
			if len(fl.options) > 0 {
				text = fl.options[fl.choice]
			}
			val = box.Width(inputWidth + 2).Render("‹ " + text + " ›")
		} else {
			val = box.Width(inputWidth + 2).Render(fl.input.View())
		}
		row := lipgloss.JoinHorizontal(lipgloss.Top, label, val)
		if fl.kind == fieldKeyPath {
			bst := buttonStyle
			if focused {
				bst = buttonActiveStyle
			}
			row = lipgloss.JoinHorizontal(lipgloss.Top, row, " ",
				zone.Mark(fmt.Sprintf("browse-%d", i), bst.Padding(0, 1).Render("Browse…")))
		}
		b.WriteString(zone.Mark(fmt.Sprintf("field-%d", i), row) + "\n\n")
	}

	// Only the focused field's hint is shown, to keep the form compact.
	hint := ""
	if fl := f.focused(); fl != nil {
		hint = fl.hintIn(f)
	}
	b.WriteString(strings.Repeat(" ", 16) + dimStyle.Render(hint) + "\n\n")
	if f.preview != nil {
		b.WriteString(f.preview(f) + "\n\n") // the preview wraps its own lines
	}

	save, cancel := buttonStyle, buttonStyle
	if f.focus == f.saveIdx() {
		save = buttonActiveStyle
	}
	if f.focus == f.cancelIdx() {
		cancel = buttonActiveStyle
	}
	b.WriteString(zone.Mark("form-save", save.Render("Save")) + " " +
		zone.Mark("form-cancel", cancel.Render("Cancel")))

	if f.err != "" {
		b.WriteString("\n\n" + errStyle.Render(safe.Line(f.err)))
	}
	b.WriteString("\n\n" + dimStyle.Render("↑/↓ move · ←/→ change option · ctrl+o browse · ctrl+r show · ctrl+s save · esc cancel"))
	return boxStyle.Render(b.String())
}
