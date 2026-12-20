# warp

A terminal UI for Linux to manage SSH hosts, tunnels and file transfers.
Use the arrow keys and Enter, or click around with the mouse.

- Hosts with reusable credential profiles, connect with Enter
- Midnight Commander style SFTP file manager (`f` or Ctrl+Enter)
- Saved `-L`/`-R`/`-D` tunnels that run in the background
- Search with Ctrl+R, last used time and last resolved IP per host
- Saved passwords are encrypted with a master password

## Install

Download the latest build (amd64; use `warp-linux-arm64` on ARM):

```sh
mkdir -p ~/.local/bin
curl -fL -o ~/.local/bin/warp https://github.com/Loved-Ubuntu/Warp/releases/download/latest/warp-linux-amd64
chmod +x ~/.local/bin/warp
```

Or build from source (needs `git` and Go 1.26+), which also enables `warp update`:

```sh
curl -fsSL https://raw.githubusercontent.com/Loved-Ubuntu/Warp/main/install.sh | sh
```

Requires OpenSSH 8.4+. Make sure `~/.local/bin` is in your `PATH`.

## Usage

```
warp                      open the menu
warp <host>               ssh to a saved host
warp sftp <host>          file manager for a host
warp tunnel list|start|stop <name>
warp update               git pull and rebuild
```

Main keys: `←/→` tabs, `Enter` open, `a`/`e`/`d` add/edit/delete, `f` SFTP,
`Ctrl+R` search, `q` quit. In the file manager: `Tab` switch panel, `Space`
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
