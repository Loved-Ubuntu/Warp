// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

// Warp is a terminal UI for picking and connecting to SSH hosts.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/Loved-Ubuntu/Warp/internal/backup"
	"github.com/Loved-Ubuntu/Warp/internal/config"
	"github.com/Loved-Ubuntu/Warp/internal/sshx"
	"github.com/Loved-Ubuntu/Warp/internal/tunnel"
	"github.com/Loved-Ubuntu/Warp/internal/ui"
	"github.com/Loved-Ubuntu/Warp/internal/update"

	"golang.org/x/term"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `warp - pick an SSH host and connect

Usage:
  warp              open the interactive menu
  warp <host>       connect to a saved host by name
  warp sftp <host>  open the two-panel file manager for a host
  warp cmd <name>   print the ssh command for a host or tunnel
  warp list         list saved hosts
  warp export <file> [--no-keys]    save everything to an encrypted file
  warp import <file> [--replace]    load an export (merge, or replace)
  warp tunnel list            list tunnels and whether they run
  warp tunnel start <name>    start a tunnel in the background
  warp tunnel stop <name>     stop a tunnel
  warp update       download the latest release (checksum-verified)
  warp update --source        git pull the source and rebuild instead
  warp version      print the version
`

const legal = `Copyright (C) 2026 Loved-Ubuntu and Warp contributors
License GPL-3.0-or-later <https://www.gnu.org/licenses/gpl-3.0.html>
This is free software: you are free to change and redistribute it, as long as
your version is open source under the same license. There is NO WARRANTY.
Source: https://github.com/Loved-Ubuntu/Warp`

func main() {
	// ssh calls us back as SSH_ASKPASS to fetch a stored password.
	if os.Getenv(sshx.AskpassEnv) == "1" {
		os.Exit(sshx.Askpass(os.Args[1:]))
	}

	cfg, err := config.Load()
	if err != nil {
		fail(err)
	}

	if len(os.Args) > 1 {
		if cfg.HasPlaintext() {
			fmt.Fprintln(os.Stderr, "warp: warning: some passwords are still saved in plain text; open `warp` once to encrypt them")
		}
		switch arg := os.Args[1]; arg {
		case "-h", "--help", "help":
			fmt.Print(usage)
		case "-v", "--version", "version":
			fmt.Println("warp", version)
			fmt.Println(legal)
		case "list", "ls":
			for _, h := range cfg.Hosts {
				fmt.Printf("%-24s %s\n", h.Name, sshx.Destination(cfg, h))
			}
		case "sftp":
			if len(os.Args) < 3 {
				fail(errors.New("usage: warp sftp <host>"))
			}
			h := cfg.HostByName(os.Args[2])
			if h == nil {
				fail(fmt.Errorf("no host named %q (see `warp list`)", os.Args[2]))
			}
			unlockForCLI(cfg, *h)
			if err := ui.RunSFTP(cfg, version, *h); err != nil {
				fail(err)
			}
		case "cmd":
			if len(os.Args) < 3 {
				fail(errors.New("usage: warp cmd <host or tunnel>"))
			}
			var line string
			var err error
			if h := cfg.HostByName(os.Args[2]); h != nil {
				line, err = sshx.CommandLine(cfg, *h)
			} else if t := cfg.TunnelByName(os.Args[2]); t != nil {
				line, err = sshx.TunnelCommandLine(cfg, *t)
			} else {
				err = fmt.Errorf("no host or tunnel named %q", os.Args[2])
			}
			if err != nil {
				fail(err)
			}
			fmt.Println(line)
		case "export":
			exportCmd(cfg, os.Args[2:])
		case "import":
			importCmd(cfg, os.Args[2:])
		case "tunnel", "tunnels":
			tunnelCmd(cfg, os.Args[2:])
		case "update":
			method := cfg.Settings.UpdateMethod
			for _, a := range os.Args[2:] {
				switch a {
				case "--source":
					method = update.MethodSource
				case "--release":
					method = update.MethodRelease
				default:
					fail(fmt.Errorf("unknown option %q (use --source or --release)", a))
				}
			}
			_, err := update.Run(update.Options{
				Method:    method,
				RepoURL:   cfg.RepoURL(),
				Branch:    cfg.Settings.Branch,
				SourceDir: cfg.SourceDir(),
				Out:       os.Stdout,
			})
			if err != nil {
				fail(err)
			}
		default:
			h := cfg.HostByName(arg)
			if h == nil {
				fail(fmt.Errorf("no host named %q (see `warp list`)", arg))
			}
			unlockForCLI(cfg, *h)
			cmd, err := sshx.Command(cfg, *h)
			if err != nil {
				fail(err)
			}
			if err := cmd.Run(); err != nil {
				var exitErr *exec.ExitError
				if errors.As(err, &exitErr) {
					os.Exit(exitErr.ExitCode())
				}
				fail(err)
			}
		}
		return
	}

	if err := ui.Run(cfg, version); err != nil {
		fail(err)
	}
}

func tunnelCmd(cfg *config.Config, args []string) {
	if len(args) == 0 || args[0] == "list" || args[0] == "ls" {
		for _, t := range cfg.Tunnels {
			state := "stopped"
			if pid, ok := tunnel.Running(t.ID); ok {
				state = fmt.Sprintf("running (pid %d)", pid)
			}
			via := "?"
			if h := cfg.Host(t.HostID); h != nil {
				via = h.Name
			}
			fmt.Printf("%-20s %-3s %-36s via %-16s %s\n", t.Name, t.Flag(), t.Spec(), via, state)
		}
		return
	}
	if len(args) < 2 {
		fail(errors.New("usage: warp tunnel start|stop <name>"))
	}
	t := cfg.TunnelByName(args[1])
	if t == nil {
		fail(fmt.Errorf("no tunnel named %q (see `warp tunnel list`)", args[1]))
	}
	switch args[0] {
	case "start", "up":
		if h := cfg.Host(t.HostID); h != nil {
			unlockForCLI(cfg, *h)
		}
		if err := tunnel.Start(cfg, *t); err != nil {
			fail(err)
		}
		fmt.Println("started", t.Name)
	case "stop", "down":
		if err := tunnel.Stop(t.ID); err != nil {
			fail(err)
		}
		fmt.Println("stopped", t.Name)
	default:
		fail(fmt.Errorf("unknown tunnel command %q", args[0]))
	}
}

// unlockForCLI asks for the master password on the terminal when h has an encrypted password.
func unlockForCLI(cfg *config.Config, h config.Host) {
	if cfg.NeedsUnlock(h) {
		unlockMaster(cfg)
	}
}

// readSecret reads a password from the terminal without echoing it.
func readSecret(prompt string) string {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		fail(errors.New("a password is needed: run this in a terminal"))
	}
	fmt.Fprint(os.Stderr, prompt)
	pw, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		fail(err)
	}
	return string(pw)
}

// newSecret asks for a new password twice.
func newSecret(prompt string) string {
	pw := readSecret(prompt + ": ")
	if pw != readSecret("Repeat: ") {
		fail(errors.New("the two passwords do not match"))
	}
	return pw
}

// unlockMaster unlocks saved passwords, creating a master password if there is none yet.
func unlockMaster(cfg *config.Config) {
	if cfg.Unlocked() {
		return
	}
	if !cfg.HasVault() {
		fmt.Fprintln(os.Stderr, "Saved passwords are encrypted with a master password. Choose one (it cannot be recovered).")
		if err := cfg.CreateVault(newSecret("New master password")); err != nil {
			fail(err)
		}
		return
	}
	for attempt := 0; attempt < 3; attempt++ {
		err := cfg.Unlock(readSecret("Master password: "))
		if err == nil {
			return
		}
		if !errors.Is(err, config.ErrWrongMaster) {
			fail(err)
		}
		fmt.Fprintln(os.Stderr, "Wrong master password.")
	}
	fail(config.ErrWrongMaster)
}

func exportCmd(cfg *config.Config, args []string) {
	file, keys := "", true
	for _, a := range args {
		switch {
		case a == "--no-keys":
			keys = false
		case strings.HasPrefix(a, "-"):
			fail(fmt.Errorf("unknown option %q", a))
		default:
			file = a
		}
	}
	if file == "" {
		fail(errors.New("usage: warp export <file> [--no-keys]"))
	}
	if cfg.HasSecrets() {
		unlockMaster(cfg)
	}
	fmt.Fprintln(os.Stderr, "Choose a password for the export (needed to import it; it cannot be recovered).")
	data, res, err := backup.Export(cfg, newSecret("Export password"), keys, version)
	if err != nil {
		fail(err)
	}
	if err := backup.WriteFile(file, data); err != nil {
		fail(err)
	}
	fmt.Printf("Exported %s, %s, %s, %s and %s to %s\n", count(res.Hosts, "host"), count(res.Profiles, "profile"),
		count(res.Tunnels, "tunnel"), count(res.Passwords, "password"), count(res.Keys, "key"), file)
	if len(res.MissingKeys) > 0 {
		fmt.Println("Key files not found (not exported):", strings.Join(res.MissingKeys, ", "))
	}
}

func importCmd(cfg *config.Config, args []string) {
	file, replace := "", false
	for _, a := range args {
		switch {
		case a == "--replace":
			replace = true
		case strings.HasPrefix(a, "-"):
			fail(fmt.Errorf("unknown option %q", a))
		default:
			file = a
		}
	}
	if file == "" {
		fail(errors.New("usage: warp import <file> [--replace]"))
	}
	b, err := backup.ReadFile(file, readSecret("Export password: "))
	if err != nil {
		fail(err)
	}
	if b.HasPasswords() {
		unlockMaster(cfg)
	}
	res, err := backup.Apply(cfg, b, replace)
	if err != nil {
		fail(err)
	}
	if err := cfg.Save(); err != nil {
		fail(err)
	}
	fmt.Printf("Imported %s, %s and %s", count(res.Hosts, "host"), count(res.Profiles, "profile"), count(res.Tunnels, "tunnel"))
	if res.Skipped > 0 {
		fmt.Printf(" (%d already here, kept)", res.Skipped)
	}
	fmt.Println()
	if len(res.KeysWritten) > 0 {
		fmt.Println("Keys restored:", strings.Join(res.KeysWritten, ", "))
	}
	if res.Backup != "" {
		fmt.Println("Previous config saved as", res.Backup)
	}
}

func count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "warp:", err)
	os.Exit(1)
}
