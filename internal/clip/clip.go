// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

// Package clip copies text to the system clipboard.
package clip

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Copy puts text on the clipboard and says how: through clip.exe (WSL),
// wl-copy, xclip or xsel, or else through the terminal (OSC 52), which most
// modern terminals, including Windows Terminal, support.
func Copy(text string) (string, error) {
	type tool struct {
		name string
		args []string
		when bool
	}
	tools := []tool{
		{"clip.exe", nil, isWSL()},
		{"wl-copy", nil, os.Getenv("WAYLAND_DISPLAY") != ""},
		{"xclip", []string{"-selection", "clipboard"}, os.Getenv("DISPLAY") != ""},
		{"xsel", []string{"--clipboard", "--input"}, os.Getenv("DISPLAY") != ""},
	}
	for _, t := range tools {
		if !t.when {
			continue
		}
		path, err := exec.LookPath(t.name)
		if err != nil {
			continue
		}
		cmd := exec.Command(path, t.args...)
		cmd.Stdin = strings.NewReader(text)
		if err := cmd.Run(); err == nil {
			return t.name, nil
		}
	}
	if err := osc52(text); err != nil {
		return "", errors.New("no clipboard available")
	}
	return "terminal", nil
}

func isWSL() bool {
	if os.Getenv("WSL_DISTRO_NAME") != "" {
		return true
	}
	data, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return strings.Contains(strings.ToLower(string(data)), "microsoft")
}

// osc52 asks the terminal itself to set the clipboard.
func osc52(text string) error {
	tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer tty.Close()
	seq := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x07"
	if os.Getenv("TMUX") != "" { // tmux passes it on only inside a DCS wrapper
		seq = "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
	}
	_, err = fmt.Fprint(tty, seq)
	return err
}
