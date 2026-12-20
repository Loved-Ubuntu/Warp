// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

// Package safe neutralises untrusted text (remote file names, server and ssh
// messages) before it is drawn, so it cannot inject terminal escape sequences
// or spoof its appearance with bidirectional-override characters.
package safe

import (
	"strings"
	"unicode"
)

func clean(s string, keepNewlines bool) string {
	clean := true
	for _, r := range s {
		if bad(r, keepNewlines) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\t' || (!keepNewlines && (r == '\n' || r == '\r')):
			b.WriteByte(' ')
		case bad(r, keepNewlines):
			b.WriteRune('�')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func bad(r rune, keepNewlines bool) bool {
	if keepNewlines && r == '\n' {
		return false
	}
	switch {
	case r == utf8RuneError:
		return true
	case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f: // C0, DEL, C1 (ESC, CSI, OSC, ...)
		return true
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0x200e, r == 0x200f, r == 0x061c:
		return true // bidirectional controls
	}
	return unicode.Is(unicode.Cf, r) && r != 0x200d // other invisible format characters, but keep ZWJ for emoji
}

const utf8RuneError = '\uFFFD'

// Line makes s safe to print on one line.
func Line(s string) string { return clean(s, false) }

// Text makes s safe to print, keeping line breaks.
func Text(s string) string {
	return clean(strings.ReplaceAll(s, "\r\n", "\n"), true)
}

// Name reports whether a directory entry name from a server is safe to use as a
// path element: not empty, not "." or "..", and without separators or NUL.
func Name(n string) bool {
	return n != "" && n != "." && n != ".." && !strings.ContainsAny(n, "/\x00")
}
