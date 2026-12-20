#!/usr/bin/env sh
# SPDX-License-Identifier: GPL-3.0-or-later
# Install warp: clone (or pull) the source and build it into ~/.local/bin.
# `warp update` later reuses the same checkout.
set -eu

REPO="${WARP_REPO:-https://github.com/Loved-Ubuntu/Warp.git}"
SRC="${WARP_SRC:-${XDG_DATA_HOME:-$HOME/.local/share}/warp/src}"
BIN_DIR="${BIN_DIR:-$HOME/.local/bin}"

need() { command -v "$1" >/dev/null 2>&1 || { echo "warp install: '$1' is required" >&2; exit 1; }; }
need git
need ssh
if ! command -v go >/dev/null 2>&1; then
  for p in "$HOME/.local/go/bin" /usr/local/go/bin; do
    [ -x "$p/go" ] && PATH="$p:$PATH" && break
  done
fi
need go

if [ -d "$SRC/.git" ]; then
  echo "Updating $SRC"
  git -C "$SRC" fetch --force --tags origin # the rolling "latest" tag moves on every push
  git -C "$SRC" pull --ff-only
else
  echo "Cloning $REPO into $SRC"
  mkdir -p "$(dirname "$SRC")"
  git clone "$REPO" "$SRC"
fi

VERSION="$(git -C "$SRC" describe --tags --always --dirty --exclude latest 2>/dev/null || echo dev)"
mkdir -p "$BIN_DIR"
(cd "$SRC" && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$BIN_DIR/warp" .)
echo "Installed $BIN_DIR/warp ($VERSION)"

case ":$PATH:" in
  *":$BIN_DIR:"*) ;;
  *) echo "Note: add $BIN_DIR to your PATH, e.g.  echo 'export PATH=\"$BIN_DIR:\$PATH\"' >> ~/.bashrc" ;;
esac
