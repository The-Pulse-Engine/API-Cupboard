<p align="center">
  <img src="assets/logo.png" alt="API Cupboard logo" width="160">
</p>

<h1 align="center">API Cupboard</h1>

<p align="center">
  A local API cupboard for your laptop.<br>
  Store your API keys once. Use them in every project. Keep them out of your repos.
</p>

<p align="center">
  <img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-blue.svg">
  <img alt="Platforms" src="https://img.shields.io/badge/platform-Windows%20%7C%20Linux-lightgrey.svg">
  <img alt="Status: stable" src="https://img.shields.io/badge/status-stable-brightgreen.svg">
</p>

<p align="center">
  <img src="assets/demo.gif" alt="API Cupboard demo showing cupboard add, cupboard run, and the web UI">
</p>

---

## Why

You copy the same OpenAI, Stripe or GitHub keys into `.env` files in many projects. Each copy is a chance to commit a secret by mistake. When a key changes, you must update every copy.

API Cupboard keeps each key in one place: your OS keychain. Your projects get the keys only when they run.

## Features

- **One store for all keys.** Keys stay in Windows Credential Manager or Linux Secret Service, not in plaintext files.
- **Inject mode.** `cupboard run -- <command>` starts your command with the keys as environment variables.
- **Proxy mode.** Your app calls `127.0.0.1:9090/<shelf>/...`. The proxy adds the key and forwards the request. Your app never sees the key.
- **Streaming support.** Server-sent events (for example, LLM streaming) pass through the proxy.
- **Web UI.** Add, edit and delete keys, and see a log of recent requests. One click on the desktop icon opens it in your browser.
- **Single binary.** Written in Go. No runtime to install.
- **Local only.** No account, no cloud, no telemetry.

## How it works

```mermaid
flowchart LR
    subgraph Inject mode
        A[You run<br/>cupboard run -- cmd] --> B[cupboard run<br/>reads cupboard.toml]
        B --> C[Your app process<br/>keys as env vars]
    end
    UI[Web UI] -- writes --> K[(OS keychain)]
    K -- key --> B
    K -- key --> E
    subgraph Proxy mode
        D[Your app<br/>calls 127.0.0.1:9090] --> E[cupboard serve<br/>checks Host, adds key]
        E --> F[Upstream API<br/>https only]
    end
```

## Install

Download the latest archive for your platform from [GitHub Releases](https://github.com/The-Pulse-Engine/API-Cupboard/releases) and verify its SHA-256 hash against `checksums.txt`.

### Windows (amd64)

Download `cupboard_<version>_windows_amd64.zip`, verify the checksum, and extract `cupboard.exe` into a folder on your `PATH`:

```powershell
Get-FileHash .\cupboard_<version>_windows_amd64.zip -Algorithm SHA256
Expand-Archive .\cupboard_<version>_windows_amd64.zip -DestinationPath "$env:LOCALAPPDATA\Programs\cupboard"
```

Add `"$env:LOCALAPPDATA\Programs\cupboard"` to your user `Path` if it is not already there, then check:

```powershell
cupboard --version
```

### Linux (amd64 / arm64)

Read [Platform notes](#platform-notes) for Secret Service requirements first. Download `cupboard_<version>_linux_amd64.tar.gz` (or `linux_arm64.tar.gz`), verify the checksum, and install the binary into a folder on your `PATH` (for example `~/.local/bin`):

```sh
sha256sum -c checksums.txt --ignore-missing
tar -xzf cupboard_<version>_linux_amd64.tar.gz
install -Dm755 cupboard ~/.local/bin/cupboard
cupboard --version
```

### Build from source

With [Go](https://go.dev/dl/) 1.27 or later installed:

```sh
go install github.com/The-Pulse-Engine/API-Cupboard/cmd/cupboard@latest
```

The `cupboard` binary goes into the `bin` folder of `go env GOPATH`.

## Quick start

### 1. Add a key

```sh
cupboard add openai
# Prompts for the key and the upstream URL, for example https://api.openai.com
```

### 2a. Use inject mode

Add a `cupboard.toml` file to your project. It contains no secrets, so you can commit it.

```toml
[env]
OPENAI_API_KEY = "openai"
STRIPE_SECRET_KEY = "stripe"
```

Run your project through the cupboard:

```sh
cupboard run -- npm run dev
```

### 2b. Use proxy mode

Start the proxy:

```sh
cupboard serve
```

Point your SDK at the cupboard. Most SDKs need a key value, so give a dummy value:

```python
from openai import OpenAI

client = OpenAI(base_url="http://127.0.0.1:9090/openai/v1", api_key="unused")
```

The proxy removes the dummy key and adds the real key. Streaming works through the proxy, and each token arrives as soon as the upstream sends it:

```python
stream = client.chat.completions.create(
    model="gpt-4o-mini",
    messages=[{"role": "user", "content": "Count from 1 to 10."}],
    stream=True,
)
for chunk in stream:
    if chunk.choices:
        print(chunk.choices[0].delta.content or "", end="", flush=True)
print()
```

The proxy refuses calls from web pages (requests with an `Origin` header) with 403. If a page of your own must call a shelf, add its origin to the shelf's `allow_origins` list in `shelves.json`, for example `"allow_origins": ["http://localhost:3000"]`.

See [`examples/`](examples/) for complete Node.js and Python examples using both modes.

### 3. Open the UI

Start `cupboard serve` and open the link that it prints, for example `http://127.0.0.1:9090/?token=...`. The token changes each time `cupboard serve` starts. If the output goes to a file and not to a console, `cupboard serve` prints the path of the `ui-link` file instead, which holds the same link. `cupboard open` does both steps: it starts `cupboard serve` in the background if no cupboard runs on the port, then opens the link in your browser.

When you change the upstream URL of a shelf, the UI asks you to confirm, because the key then goes to the new server.

## Commands

Global flags: `--version` prints the version, and `-h` / `--help` prints usage on `cupboard` and every command.

| Command | Flags | Description |
| --- | --- | --- |
| `cupboard add <shelf>` | `--upstream URL`, `--inject bearer\|basic\|header\|query` (default `bearer`), `--header NAME`, `--query NAME`, `--stdin`, `--force` | Save a key and its shelf settings |
| `cupboard completion <shell>` | — | Print a completion script for `bash`, `zsh` or `powershell` |
| `cupboard doctor` | `--port N` (default `9090`) | Check the keychain, shelves file, keys and port |
| `cupboard install-shortcut` | — | Make a desktop and Start menu shortcut (Windows) |
| `cupboard list` | `--json` | Show all shelves (never shows key values) |
| `cupboard open` | `--notify`, `--port N` (default `9090`) | Open the UI in the browser, start `serve` first if needed |
| `cupboard remove <shelf>` | — | Delete a shelf and its key |
| `cupboard rename <old> <new>` | — | Rename a shelf and move its key |
| `cupboard run -- <command> [args...]` | — | Start a command with the keys from `cupboard.toml` as env vars |
| `cupboard serve` | `--port N` (default `9090`) | Start the local proxy and the web UI |

### Shell completion

The Tab key can complete the commands, and shelf names after `remove` and `rename`. Add one line to the startup file of your shell, then open a new terminal.

Bash, in `~/.bashrc`:

```sh
eval "$(cupboard completion bash)"
```

Zsh, in `~/.zshrc`, after the line that runs `compinit`:

```sh
eval "$(cupboard completion zsh)"
```

PowerShell, in the file that `$PROFILE` names:

```powershell
cupboard completion powershell | Out-String | Invoke-Expression
```

## Security

- Keys are stored in the OS keychain.
- The proxy and UI listen only on `127.0.0.1`.
- The proxy rejects unknown `Host` headers and browser requests, to stop DNS rebinding and malicious websites.
- The UI needs a session token that changes each time `cupboard serve` starts, and it accepts changes only from its own page.
- A change to a shelf's upstream URL in the UI needs a confirm step.
- Keys go only to `https://` upstreams and never appear in logs.

**Known limit:** any program that runs as your user account can call the proxy or `cupboard run`. API Cupboard protects your keys from your repos, logs and network. It does not protect them from malware on your machine.

Read [`docs/threat-model.md`](docs/threat-model.md) for the full threat model. To report a vulnerability, read [`SECURITY.md`](SECURITY.md).

## Platform notes

### Windows 11

Run this once to make an "API Cupboard" shortcut with the icon on the desktop and in the Start menu:

```powershell
cupboard install-shortcut
```

The shortcut runs `cupboard open --notify` to show a dialog if the UI cannot open. Run `cupboard install-shortcut` again to update an existing shortcut or after moving `cupboard.exe`. The dialog gives the launch failure reason; run `cupboard open` in a terminal for system details or file paths.

In Git Bash (mintty), standard input is a pipe rather than a console, so `cupboard add <shelf>` cannot hide the key prompt. Run it with `winpty`, use PowerShell or Windows Terminal, or pipe the key with `--stdin` and `--upstream`:

```sh
winpty cupboard add openai
```

### Linux

A Secret Service provider (`gnome-keyring` or `kwallet`) must be running. On Arch Linux, install and start `gnome-keyring` in your graphical session:

```sh
sudo pacman -S --needed gnome-keyring
eval "$(gnome-keyring-daemon --start --components=secrets)"
```

Then retry the `cupboard` command.

The launcher uses `cupboard open --notify`. If the UI cannot open, it shows the launch failure reason when `notify-send` is installed. Run `cupboard open` in a terminal for the full error or if notifications are unavailable.

To add API Cupboard to your app launcher (rofi, wofi or your desktop's menu), copy the shortcut and the icon from the extracted release archive (or from a clone of this repo):

```sh
install -Dm644 assets/api-cupboard.desktop ~/.local/share/applications/api-cupboard.desktop
install -Dm644 assets/logo.png ~/.local/share/icons/hicolor/512x512/apps/api-cupboard.png
```

The `.desktop` file runs `cupboard open`, so the folder with `cupboard` (for example `~/.local/bin` or `~/go/bin`) must be on the `PATH` of your desktop session, not only of your shell. If it is not, change `Exec=` in the copied file to the full path.

## Out of scope

Tray app, key rotation, rate limits, signed-request APIs (AWS SigV4, HMAC), macOS support and sync between machines.

## Contributing

Read [`CONTRIBUTING.md`](CONTRIBUTING.md). To claim an issue or ask a question, join the [PulseEngine Discord](https://discord.gg/VU8RUByEeG).

## License

[MIT](LICENSE) © 2026 PulseEngine
