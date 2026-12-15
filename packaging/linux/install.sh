#!/bin/sh
set -eu
cd "$(dirname "$0")"
if [ "$(id -u)" = 0 ]; then
    echo "Run as the desktop user without sudo." >&2
    exit 1
fi
unit_dir="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"
bin="$HOME/.local/bin/presencelink"
install -d "$HOME/.local/bin" "$unit_dir"
install -m 755 presencelink "$bin"
install -m 644 presencelink.service "$unit_dir/presencelink.service"
if [ "${1:-}" = --server ]; then
    sed -i '/^ExecStart=/s/$/ --server/' "$unit_dir/presencelink.service"
elif [ ! -s "${XDG_CONFIG_HOME:-$HOME/.config}/presencelink/pairing" ]; then
    "$bin" --pair
fi
systemctl --user daemon-reload
systemctl --user enable presencelink.service
systemctl --user restart presencelink.service
echo "PresenceLink installed. Check status with systemctl --user status presencelink"
