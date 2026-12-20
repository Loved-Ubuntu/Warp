// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package safe

import "testing"

func TestLine(t *testing.T) {
	cases := map[string]string{
		"normal name.txt":         "normal name.txt",
		"\x1b]52;c;ZXZpbA==\x07x": "�]52;c;ZXZpbA==�x", // OSC 52 clipboard write
		"\x1b[2J\x1b[31mred":      "�[2J�[31mred",
		"a\nb\rc\td":              "a b c d",
		"invoice\u202Etxt.exe":    "invoice�txt.exe", // right-to-left override spoofing
		"\u009b31m":               "�31m",            // 8-bit CSI
		"emoji 👩‍💻 ok":            "emoji 👩‍💻 ok",
		string([]byte{0xff, 'a'}): "�a",
	}
	for in, want := range cases {
		if got := Line(in); got != want {
			t.Errorf("Line(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Text("a\r\nb\x1b"); got != "a\nb�" {
		t.Errorf("Text = %q", got)
	}
}

func TestName(t *testing.T) {
	for _, n := range []string{"", ".", "..", "a/b", "../x", "/etc", "a\x00b"} {
		if Name(n) {
			t.Errorf("Name(%q) accepted", n)
		}
	}
	for _, n := range []string{"a", ".bashrc", "...", "a\\b", "file name"} {
		if !Name(n) {
			t.Errorf("Name(%q) rejected", n)
		}
	}
}
