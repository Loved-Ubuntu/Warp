# warp

A terminal UI for Linux to manage SSH hosts, tunnels and file transfers.
Use the arrow keys and Enter, or click around with the mouse.

- Hosts with reusable credential profiles, connect with Enter
- Folders for hosts and tunnels; search finds folders and hosts
- Midnight Commander style SFTP file manager (`f` or Ctrl+Enter), running over
  your normal `ssh`, so `~/.ssh/config`, agents, jump hosts and security keys
  such as a YubiKey work just like when you connect
- Saved `-L`/`-R`/`-D` tunnels that run in the background
- Copy the exact ssh command of a host or tunnel (`c`)
- Search with Ctrl+R, last used time and last resolved IP per host
- Saved passwords are encrypted with a master password
- Encrypted export and import of the whole config (to back up or move machines)

## Install

Download the latest build (amd64; use `warp-linux-arm64` on ARM):

```sh
mkdir -p ~/.local/bin
curl -fL -o ~/.local/bin/warp https://github.com/Loved-Ubuntu/Warp/releases/download/latest/warp-linux-amd64
chmod +x ~/.local/bin/warp
```

Or build from source (needs `git` and Go 1.26+, see [Updating](#updating)):

```sh
curl -fsSL https://raw.githubusercontent.com/Loved-Ubuntu/Warp/main/install.sh | sh
```

Requires OpenSSH 8.4+. Make sure `~/.local/bin` is in your `PATH`.

## Updating

`warp update` (or Settings → Update Warp) downloads the latest release, checks
it against the release's `SHA256SUMS`, makes sure it runs, and only then
replaces itself. Nothing else is needed.

`warp update --source` pulls the git source and rebuilds instead, for example
to run a fork or branch (set them, or make it the default, under Settings →
Update settings). That needs `git` and Go 1.26+; install whichever is missing:

```sh
# git (Debian/Ubuntu; use dnf or pacman on other distros)
command -v git || sudo apt install -y git

# Go, into ~/.local/go (no root needed; use linux-arm64 on ARM)
command -v go || ~/.local/go/bin/go version 2>/dev/null || {
  V=$(curl -fsSL "https://go.dev/VERSION?m=text" | head -1)
  mkdir -p ~/.local && curl -fsSL "https://go.dev/dl/$V.linux-amd64.tar.gz" | tar -C ~/.local -xz
}
```

## Usage

```
warp                      open the menu
warp <host>               ssh to a saved host
warp sftp <host>          file manager for a host
warp cmd <name>           print the ssh command for a host or tunnel
warp export <file>        save everything to an encrypted file (--no-keys: without SSH keys)
warp import <file>        load an export, adding what is missing (--replace: replace all)
warp tunnel list|start|stop <name>
warp update [--source]    update to the latest release (or rebuild from source)
```

Main keys: `←/→` tabs, `Enter` open, `a`/`e`/`d` add/edit/delete, `f` SFTP,
`c` copy ssh command, `n` new folder, `Ctrl+R` search, `q` quit. On a folder,
`Enter` opens or closes it, `e` renames and `d` deletes it (its hosts stay). In the file manager: `Tab` switch panel, `Space`
mark, `F5` copy, `F6` rename, `F7` mkdir, `F8` delete, `F10` back.

## Security

**Use SSH keys, not passwords.** If you do save a password, it is encrypted
(Argon2id + XChaCha20-Poly1305) with a master password that is never stored.
Config: `~/.config/warp/config.json`.

## Contributing

Pull requests are welcome. Run `make test` before sending one. Contributions
are licensed under the GPL-3.0-or-later, like the rest of the project.

## License

[GPL-3.0-or-later](LICENSE): free to use, copy and change; if you distribute a
changed version, it must stay open source under the same license.
