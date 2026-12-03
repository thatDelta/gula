# Gula

Terminal menu sniper for the VIT Chennai Foodpark (Proodle). Log in, pick the items you want, and it
watches the menu and buys each item the moment it comes in stock.

## How it works

1. Log in with your Login ID and PIN.
2. Pick a session (Breakfast / Lunch / Snacks / Dinner).
3. Pick item 1 and a quantity, then item 2, and so on. Out-of-stock items are shown too. Press `s` at any point to skip ahead.
4. Gula checks that your wallet covers the total.
5. It polls the menu about every 10 s (jittered, backs off if the server is slow or erroring) and buys items as they appear.
6. Each item is its own order, so you get a desktop notification, a sound and a celebration per purchase. Close it any time and go pick up what you have.
7. A reminder fires 30 min before the session cutoff if you have bought anything.

If a payment response is unclear, the item is marked `CHECK ORDERS` and never retried automatically.

## Install and run

Pick whichever fits. No Nix needed anywhere.

**npm** (Windows, macOS, Linux; downloads a prebuilt binary, no Go needed):

```bash
npm install -g gula-tui
gula
```

**Go** (any platform with Go 1.24+):

```bash
go install github.com/thatDelta/gula@latest
gula
```

Make sure Go's bin folder is on your PATH (`~/go/bin`, or `%USERPROFILE%\go\bin` on Windows).

**Android (Termux):**

```bash
pkg install golang termux-api
go install github.com/thatDelta/gula@latest
~/go/bin/gula
```

`termux-api` (plus the Termux:API app) gives real notifications, vibration and sound. Without it you still get the terminal bell. Use `go install` here rather than a downloaded binary, because Go's prebuilt Linux binaries can't resolve DNS on Android.

**From source:**

```bash
git clone https://github.com/thatDelta/gula
cd gula
go build -o gula .
./gula
```

NixOS without Go installed: `nix-shell -p go --run 'go build -o gula .'`

Options (environment variables):

| Variable | Effect |
|---|---|
| `GULA_ID`, `GULA_PIN` | Prefill the login screen |
| `GULA_INTERVAL` | Base poll interval in seconds (default 10, minimum 3) |
| `GULA_MUTE=1` | No sound, popups or bell |
| `GULA_BASE` | Override the API base URL (used by tests) |

Keys: `↑/↓` move, `enter` select, `s` skip to next stage, `r` refresh, `b` back, `q` quit.

Notifications and sound per platform:

| Platform | Popup | Sound |
|---|---|---|
| Linux | `notify-send` | `pw-play`, `paplay`, `aplay` or `ffplay` |
| macOS | `osascript` | `afplay` |
| Windows | PowerShell toast | PowerShell `SoundPlayer` |
| Termux | `termux-notification` | `termux-media-player` + vibrate |
| All | terminal bell | |

Sounds are synthesised at runtime, so there are no audio files to ship.

## Session times

Defined in `schedule.go` (IST). Ordering opens 15 min before the start; on weekends breakfast and lunch run 30 min later and sniping stops 20 min before their end.

| Session | Weekday | Weekend |
|---|---|---|
| Breakfast | 07:00-09:00 | 07:30-09:30 |
| Lunch | 12:00-14:00 | 12:30-14:30 |
| Snacks | 17:00-18:30 | same |
| Dinner | 19:00-21:00 | same |

## Tech stack (for reuse in other TUI projects)

- **Language:** Go
- **TUI:** [Bubble Tea](https://github.com/charmbracelet/bubbletea) (Elm-style model / update / view) with [Lip Gloss](https://github.com/charmbracelet/lipgloss) for styling
- **Networking:** standard library `net/http` plus `encoding/json`, no third-party HTTP client
- **Concurrency:** a background engine goroutine sends events over a channel to the UI, which reads them through a `tea.Cmd`
- **Audio:** WAV samples generated in Go at runtime, played by shelling out to a system player
- **Notifications:** shell out per OS (`notify-send`, `osascript`, PowerShell toast, `termux-notification`) plus the terminal bell as a universal fallback
- **Cross-platform:** OS differences (notifications, audio) live in one file with a `switch` on `runtime.GOOS`; everything else is portable
- **Tests:** `net/http/httptest` mock server, `go test -race`; the TUI is driven in tests by feeding `tea.Msg` values into `Update` and reading `View`
- **Distribution:** one static binary per OS/arch (`CGO_ENABLED=0 go build`), built by GitHub Actions on a `v*` tag and attached to the release. The `npm/` folder is a thin wrapper package that downloads the matching binary on install (Node built-ins only, SHA-256 checked). Termux builds from source with `go install`.

Layout:

| File | Role |
|---|---|
| `main.go` | Entry point, env config |
| `ui.go` | Bubble Tea model, screens and key handling |
| `sniper.go` | Polling and buying engine (no UI code) |
| `api.go` | Proodle API client |
| `schedule.go` | Session windows |
| `notify.go` | Desktop notifications and synthesised sounds |
| `engine_test.go` | Mock server and tests |
| `npm/` | npm wrapper (`install.js` downloads the binary, `bin/gula.js` launches it) |
| `.github/workflows/release.yml` | Cross-compile and publish release binaries |

## Credits

API shapes taken from [FoodParkCC](https://github.com/Sarvesh-K-E/FoodParkCC). Unofficial and not affiliated with Proodle or VIT Chennai.

## Releasing (maintainer)

```bash
git tag v0.1.0 && git push origin v0.1.0     # Actions builds and publishes the binaries
cd npm && npm publish                         # after the release exists; keep npm/package.json version == tag
```
