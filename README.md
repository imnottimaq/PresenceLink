# PresenceLink

Play on Linux or Windows and show your game on Discord running on a separate Linux or Windows PC. PresenceLink forwards native Rich Presence over your LAN. For games without built-in support, it can show the game title and elapsed playtime.

| PC | Run | What it does |
| --- | --- | --- |
| Linux gaming PC | `presencelink` | Forwards Unix socket activity and detects games, including Steam launches |
| Windows gaming PC | `GamingPC.exe` | Receives game activity, detects running games and finds the paired host |
| Linux Discord PC | `presencelink --server` | Connects to native Discord, Discord Flatpak or Vesktop |
| Windows Discord PC | `DiscordPC.exe` | Passes activity to the signed-in Discord desktop app |

Sign in to Discord on the receiving PC. Connect both PCs to the same trusted LAN. Both platforms support the system tray. The Linux client runs in a terminal or as a systemd user service. No Discord token, bot or port forwarding is required.

## Pair without typing a code

1. Start `DiscordPC.exe` on Windows or `./presencelink --server` on Linux. In the tray, choose **Settings and pairing** and click **Allow pairing**.
2. On the gaming PC, start the client and press Enter at the pairing prompt within 90 seconds. Discovery uses UDP 47836. If broadcasts are blocked, use the original private code and a fallback IPv4 address.
3. Compare the entire fingerprint on both screens. Approve only an exact match from the expected PC within 60 seconds, then confirm with `y` on the gaming PC. Decline unexpected requests. Both PCs save the same private key material used for manual pairing. Anyone with the key can pair, so keep it private.

Existing pairs continue working. On Linux stop the client before running `./presencelink --pair` to replace a saved pairing.

## Settings and updates

**Settings and pairing** opens a local page in your browser. Only the local loopback interface is used. Keep its temporary URL private. **Diagnose connection** checks the authenticated connection and whether the server can open Discord IPC. Opening the endpoint does not guarantee that Discord will display activity. Connection notifications can be muted in settings.

Choose **Stable** or **Nightly**, save preferences, then use **Check now** or **Install update**. Automatic app updates are opt-in and run on startup and every 12 hours. Stable uses the latest published stable GitHub release. Nightly tracks the rolling prerelease. Switching channels can install an older version. PresenceLink verifies the archive against GitHub's SHA-256 digest and replaces only the current executable in its writable installation directory. Restart the app to activate it. Run the full installer to refresh shortcuts or installer metadata.

## Linux Discord PC

Use the Linux archive below. Start Discord or Vesktop and enable its RPC support. Run `./presencelink --server` as the same desktop user, or install the receiving service with `./install.sh --server`. Allow inbound TCP 47835 from the trusted LAN. The receiver checks the current user's native socket and the Flatpak runtime directories for [Discord](https://github.com/flathub/com.discordapp.Discord/blob/master/discord.sh) and [Vesktop](https://github.com/flathub/dev.vencord.Vesktop/blob/master/README.md). Run one Discord client at a time. Keep `~/.config/presencelink/host-key` private.

## Linux gaming PC

Start the receiver on the Discord PC first. Download the Linux [x64 archive](https://github.com/imnottimaq/PresenceLink/releases/download/nightly/PresenceLink-nightly-linux-x64.tar.gz) or [ARM64 archive](https://github.com/imnottimaq/PresenceLink/releases/download/nightly/PresenceLink-nightly-linux-arm64.tar.gz). Quit Discord and other RPC bridges on the gaming PC. Run as your desktop user without sudo.

For x64, extract the archive and run the client from a terminal.

```sh
mkdir -p presencelink-linux
tar xzf PresenceLink-nightly-linux-x64.tar.gz -C presencelink-linux --strip-components=1
cd presencelink-linux
./presencelink
```

Enter the private pairing code or press Enter to discover an open request. The client listens for local Discord RPC connections at `$XDG_RUNTIME_DIR/discord-ipc-0`, falling back to a temporary directory when needed. Start the game after the socket is ready. Use Ctrl+C to stop.

- **System tray** Open the PresenceLink icon to check the connection, toggle game detection, Steam matching or startup database updates, or quit. Amber means searching or connecting, blue means the host is ready, and green means activity is connected. The icon uses StatusNotifierItem over D-Bus. On GNOME you may need the [AppIndicator extension](https://extensions.gnome.org/extension/615/appindicator-support/). The client works without a panel. Use `--no-tray` to disable the icon.
- **Autostart and recovery** ? Stop the foreground client and run `./install.sh` from the extracted directory on desktops with systemd. It installs to `~/.local/bin`, prompts for pairing if needed and enables a user service. Check logs with `journalctl --user -u presencelink -f`. Stop autostart with `systemctl --user disable --now presencelink`.
- **Pairing** ? Run `./presencelink --pair` to replace the saved code. Use `./presencelink --host 192.168.1.10` to save a fallback host address or `--host auto` to clear it. Restart the service after changing settings.
- **Privacy** ? Settings and the private pairing file live under `$XDG_CONFIG_HOME/presencelink` (normally `~/.config/presencelink`). Create `steam.off` or `updates.off` there to disable Steam matching or startup downloads. Use `--native-only` to skip process detection and database updates entirely.
- **Detection** ? The client checks the user's processes under `/proc`. It recognizes Steam's `reaper SteamLaunch` AppID for native and Proton games and checks supported native executable paths. It prefers the newest Steam launch, then the newest matching executable. Steam games without a Discord mapping can display their local manifest title. Sandbox restrictions may hide the socket or processes. Use the included Wine adapter below for native RPC in Windows games.

### Wine and Proton

Start the normal Linux gaming client. In another terminal, run the adapter in the **same prefix and Wine or Proton version** as the game before launching it. Leave the adapter running. These examples assume a 64-bit prefix and an x64 Wine runtime. Change the paths and Steam AppID for your game.

```sh
WINEPREFIX="$HOME/.wine" ./presencelink --wine

export STEAM_COMPAT_CLIENT_INSTALL_PATH="$HOME/.local/share/Steam"
export STEAM_COMPAT_DATA_PATH="$STEAM_COMPAT_CLIENT_INSTALL_PATH/steamapps/compatdata/123456"
./presencelink --wine "$STEAM_COMPAT_CLIENT_INSTALL_PATH/steamapps/common/Proton - Experimental/proton" run
```

The bundled Windows helper creates the Discord named pipe inside the prefix. The adapter uses a private random cookie on loopback and forwards the game's RPC to the Linux Unix socket. Sandboxes, separate Wine servers and incompatible Proton runtimes can prevent access. Steam detection still works independently.

To build Linux archives from source, run `sh packaging/build-linux.sh` on Linux with Go 1.27.5+, Python 3.10+, x86_64-w64-mingw32-gcc, tar and coreutils. Both architectures are packaged under `dist/`.

## Windows quick start

Download a Windows x64 package from [Releases](https://github.com/imnottimaq/PresenceLink/releases). Choose a stable release when available or try the [nightly build](https://github.com/imnottimaq/PresenceLink/releases/tag/nightly).

[Download nightly installer](https://github.com/imnottimaq/PresenceLink/releases/download/nightly/PresenceLink-nightly-windows-x64-setup.exe) ? [Portable ZIP](https://github.com/imnottimaq/PresenceLink/releases/download/nightly/PresenceLink-nightly-windows-x64-portable.zip) ? [SHA-256](https://github.com/imnottimaq/PresenceLink/releases/download/nightly/SHA256SUMS.txt)

- **Installer** ? Run the same `*-setup.exe` on each PC. Select **Discord PC** on one and **Gaming PC** on the other. The installer creates a Start menu shortcut for the current user. Quit any running bridge from the tray before installing or upgrading.
- **Portable** ? Extract `*-portable.zip` to a permanent folder and run the executable for that PC.

The packages are unsigned. You can verify each package with `Get-FileHash` and the included `SHA256SUMS.txt`, or [build from source](#build-from-source).

1. **On the Discord PC**, sign in to Discord desktop and enable activity sharing. Run `DiscordPC.exe` and keep the private pairing code handy.
2. **On the gaming PC**, quit Discord completely, including its tray icon. Run `GamingPC.exe` and enter the pairing code or press Enter for pairing by approval.
3. **Press Enter for automatic discovery.** If your network blocks broadcasts, enter the Discord PC's private IPv4 address as a fallback. Use Settings to change the saved address or clear it.
4. **Launch a game.** Hover over the gaming PC's tray icon to check the connection. A blue dot means ready, green means connected, and amber means searching or connecting.

Leave both apps running. To launch them silently after signing in, select **Start at sign-in** on each PC. Use **Quit bridge** to stop the app until you launch it again or sign back in.

## How activity is selected

Native Rich Presence takes priority. If the game sends its own activity, PresenceLink forwards its details and can replay the latest update after a brief disconnect.

With **Automatic game detection** enabled, the gaming PC checks the current user?s processes every three seconds. It chooses an activity in this order after native Rich Presence.

1. **Steam AppID.** If Steam reports a running title and Discord lists its Steam ID, PresenceLink uses the corresponding Discord game, even when the executable name is unknown.
2. **Executable match.** For other titles, PresenceLink checks executable names and paths. On Windows the foreground match wins, followed by the most recently started game.
3. **Steam title fallback.** If neither method finds a Discord game, PresenceLink looks for the active app's title in Steam's local library manifests, including additional library drives. Discord can show **Steam** with the title in the activity details. Apps launched through Steam may include software as well as games.

The timer uses the matching process start time when available. Otherwise it starts when PresenceLink first sees the Steam AppID. Steam integration reads local system state and requires no Steam Web API key or public Steam profile. Disabling it leaves executable detection and native RPC available. To opt out before the first launch, create an empty `steam.off` file in `%LOCALAPPDATA%\DiscordLANBridge` on the gaming PC.

Detection can miss launchers, games identified only by command-line arguments, and unknown or ambiguous executables. A shared executable name can also cause a false match. Turn off detection to use native Rich Presence alone.

## Windows tray controls

| Menu item | Where | Behavior |
| --- | --- | --- |
| Start at sign-in | Both PCs | Starts the current executable for your Windows user. Toggle it off before moving the file and back on afterward. |
| Automatic game detection | Gaming PC | Enables the local fallback for games without native activity. On by default. |
| Steam integration | Gaming PC | Uses the running Steam AppID and local library titles during automatic detection. On by default. |
| Update game database at startup | Gaming PC | Checks [Discord's public catalog](https://discord.com/api/v9/applications/detectable) over HTTPS in the background. On by default. |
| Open log / Open bridge folder | Both PCs | Opens local diagnostics or the settings directory. |
| Quit bridge | Both PCs | Stops the bridge and its recovery process without changing sign-in preferences. |

The client starts with cached or bundled data. If a download fails validation, the existing catalog stays in use. To opt out before the first launch, create an empty `updates.off` file in `%LOCALAPPDATA%\DiscordLANBridge` on the gaming PC. Catalog updates only change game data.

**Crash recovery** runs in a second process. After an unexpected exit, it restarts the worker after two seconds. Repeated failures double the delay up to one minute. Two processes in Task Manager are expected.

## Network and privacy

| Inbound port | Allow on | Purpose |
| --- | --- | --- |
| UDP 47836 | Gaming PC | Authenticated discovery broadcasts every two seconds |
| TCP 47835 | Discord PC | Mutually authenticated TLS 1.3 for activity and a separate approval handshake while pairing is open |

Limit firewall rules to your private network and local subnet. Discovery announcements expire after six seconds. Keep the two system clocks within two minutes of each other.

Process matching stays on the gaming PC. PresenceLink does not upload your process list or executable paths. Native activity may contain details supplied by the game. Discord controls who sees your activity.

The project still uses `%LOCALAPPDATA%\DiscordLANBridge` for compatibility. **Keep `Host.txt` and `Game.txt` private.** They store the pairing code in plain text. To rotate it, quit both apps, delete `Host.txt` on the Discord PC and `Game.txt` on the gaming PC, then pair again.

## Troubleshooting

| Symptom | What to check |
| --- | --- |
| The host never appears | Check UDP 47836, the clocks and Wi-Fi client isolation. Try the host's private IPv4 address as a fallback. |
| The host appears but the game never connects | Check TCP 47835 and confirm Discord desktop is running on the host. Restart the game after the bridge is ready. |
| The gaming client cannot open its pipe | Quit Discord and any other RPC bridge on the gaming PC. |
| Connected but no activity appears | Check Discord's activity sharing settings. Open the tray logs on both PCs to see whether Discord acknowledged the activity. |

PresenceLink supports the Linux Unix socket or Windows named pipe `discord-ipc-0` and the `SET_ACTIVITY` command. Games requiring other RPC commands may fail. Browser WebSocket RPC, voice, overlay and login are outside its scope.

## Repository layout

| Directory | Contents |
| --- | --- |
| `cmd/presencelink/` | Windows app, RPC bridge, discovery, process detection, tray and startup |
| `internal/catalog/` | Game catalog generator and update logic |
| `packaging/` | Build script, Inno Setup project and installer tests |
| `licenses/` | Third-party license notices |
| `.github/workflows/` | Cross-platform CI and release publishing |

Go tests live beside the code they exercise. Local builds write to `dist/` and keep compiler tools in `.build/`.

## Build from source

Use Windows x64, Go 1.27.5 or later and Python 3.10 or later. From the repository root, run the following in PowerShell.

```powershell
.\packaging\build.ps1 -BinariesOnly
```

The build downloads Discord's public game catalog, validates the Windows, Linux and Steam rules, and embeds the generated index in the binaries under `dist/`. Omit `-BinariesOnly` to also produce the installer, portable ZIP and checksums. The generated `internal/catalog/games.tsv` stays out of Git. The installed apps can detect games offline and require no Python runtime.

For direct Go commands, generate the index first. CI uses the same snapshot for testing and packaging.

```powershell
python internal/catalog/catalog.py
go test -timeout 60s ./...
go vet ./...
```

## Windows packaging

The shared build workflow tests the Go code, runs vet, builds the installer and portable ZIP, and tests installation and removal of both roles. Each run keeps its artifacts for 30 days. Release downloads remain available separately.

- **Nightly** runs on pushes to `main` and daily at 00:17 UTC. A successful build of the current branch tip replaces the `nightly` prerelease and moves its tag. Pull requests and manual runs of **Build PresenceLink** only produce test artifacts.
- **Stable** runs only when a maintainer opens [Actions ? Stable Release](https://github.com/imnottimaq/PresenceLink/actions/workflows/stable.yml), selects **Run workflow**, chooses `main` and enters a new version such as `1.0.0`. The workflow builds that commit, verifies checksums and publishes `v1.0.0` as the latest release with generated notes. Existing tags are rejected.

To create the same packages locally on Windows x64, run the following from the repository root.

```powershell
.\packaging\build.ps1 -Version 0.1.0
```

The script downloads a pinned Inno Setup compiler, verifies its SHA-256 checksum and extracts it in portable mode under `.build`. The installer, portable ZIP and checksums appear in `dist`. Uninstalling keeps the pairing files in `%LOCALAPPDATA%\DiscordLANBridge`.

## License

PresenceLink's original code is available under the [MIT License](LICENSE). Third-party notices are included for [Go](licenses/go-LICENSE.txt), [golang.org/x/sys](licenses/sys-LICENSE.txt), [go-winio](licenses/winio-LICENSE.txt), [systray](licenses/systray-LICENSE.txt) and [godbus](licenses/dbus-LICENSE.txt). The game catalog comes from Discord. Game names and trademarks belong to their respective owners.

PresenceLink is an independent project and is not affiliated with Discord.
