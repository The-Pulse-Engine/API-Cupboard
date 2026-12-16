# Threat Model

API Cupboard keeps your API keys in one place on your laptop so you do not have to copy them into `.env` files across projects. This page explains in plain terms what it protects against, how the two modes differ, and what it cannot protect against.

## What API Cupboard protects against

API Cupboard protects your keys from accidental commits in git repositories, from plain-text files on disk, from websites open in your browser, from other machines on your network, and from leaking into logs or error messages.

### Security checks and tests

| # | Protection | What it stops | Where it is tested |
| --- | --- | --- | --- |
| 1 | Keys stay in the OS keychain (Windows Credential Manager or Linux Secret Service), not in `shelves.json` or URLs with userinfo | Casual file reads, syncing plaintext `.env` files, and committing keys to git | `TestKeys`, `TestRejectedShelves` in `internal/store/store_test.go`; `TestAddStdinAndFlags`, `TestAddKeyInUpstream` in `cmd/cupboard/shelves_test.go` |
| 2 | The proxy and UI bind only to `127.0.0.1` | Other devices on the same Wi-Fi or local network reaching the proxy or UI | `TestListenOnlyOnLoopback` in `internal/proxy/server_test.go` |
| 3 | Requests whose `Host` header is not `127.0.0.1:<port>` or `localhost:<port>` are rejected (`421`) | DNS rebinding attacks where a website maps a domain name to `127.0.0.1` | `TestHostCheck`, `TestHostCheckPort80` in `internal/proxy/server_test.go` |
| 4 | Proxy requests with a browser `Origin` header (or `Sec-Fetch-Site: cross-site`) are rejected (`403`) unless the shelf explicitly lists that origin in `allow_origins` | Websites open in your browser quietly calling `127.0.0.1:9090` to spend your API quota | `TestOriginCheck`, `TestPreflight` in `internal/proxy/proxy_test.go` |
| 5 | Every UI API request requires a random per-session `X-Cupboard-Token` header, and write requests must originate from the UI page itself (with `frame-ancestors 'none'`) | Cross-site request forgery (CSRF) or another page reading your shelves or changing settings | `TestAPINeedsTheToken`, `TestWritesNeedTheCupboardOrigin`, `TestClearLog`, `TestPageAndRouting` in `internal/ui/ui_test.go` |
| 6 | Changing a shelf's upstream URL in the UI requires `confirm_upstream: true` via a confirmation dialog | A script or accidental edit redirecting an existing key to a different server | `TestUpstreamChangeNeedsConfirm` in `internal/ui/ui_test.go` |
| 7 | Upstream URLs must start with `https://` and have a host | Sending API keys unencrypted over plain HTTP | `TestRejectedShelves` in `internal/store/store_test.go`; `TestNeverForwardsInClearText` in `internal/proxy/proxy_test.go` |
| 8 | Keys, query parameters, and upstream URLs are kept out of logs, the UI request log, and error messages | Keys leaking into terminal output, log files, or the UI | `TestEntryFields` in `internal/reqlog/reqlog_test.go`; `TestLogHasNoKey`, `TestRefusesBadShelves` in `internal/ui/ui_test.go`; `TestUpstreamDownHidesTheURL`, `TestUpstreamDownHidesTheQueryKey` in `internal/proxy/proxy_test.go`; `TestList` in `cmd/cupboard/shelves_test.go`; `TestDoctorAllOK` in `cmd/cupboard/doctor_test.go` |
| 9 | Incoming `Authorization`, `Proxy-Authorization`, and `Cookie` headers are stripped before injecting the real key, and query injection replaces any client copy | Header smuggling or client credentials reaching the upstream server | `TestInjectsKeyAndStripsClientCredentials`, `TestInjectsQueryParameter` in `internal/proxy/proxy_test.go` |
| 10 | Shelf names allow only lowercase `a-z`, `0-9`, and `-` (never starting with `-`), and `.` or `..` path segments are rejected | Path traversal across shelves or into `/_ui/` routes | `TestBadNames` in `internal/store/store_test.go`; `TestRefusesBadPaths` in `internal/proxy/proxy_test.go` |

## Inject mode vs. proxy mode

API Cupboard can give keys to your projects in two ways, with a different exposure boundary:

- **Inject mode (`cupboard run -- <command>`):** `cupboard run` reads the keys listed in `cupboard.toml` from your OS keychain and passes them to the child process as environment variables. Because the app receives the real keys in its environment, **the app holds the key in memory** while it runs (and could read, log, or send it elsewhere if a dependency in the app is malicious).
- **Proxy mode (`cupboard serve`):** Your app receives a dummy key and sends requests to `http://127.0.0.1:9090/<shelf>/...`. The proxy adds the real key right before forwarding over HTTPS. In this mode, **the app does not hold the key** in memory or environment variables, and never sees it unless an upstream server echoes it back.

## Known limit

Any program that runs under your own OS user account can call the local proxy at `127.0.0.1:9090` or invoke `cupboard run` on its own. API Cupboard protects your keys from your repositories, logs, browser pages, and the local network. It does not protect keys from malware or untrusted programs already running as your user on the machine.

The same limit covers the UI token. `cupboard serve` writes the UI link, with its token, to the `ui-link` file next to `shelves.json`, inside your own user folder. `cupboard open` passes that link to the browser on the command line (`rundll32` on Windows, `xdg-open` on Linux), so a program that runs as your user can read the token from the process list while the browser starts.

## Out of scope

The following threats are outside what API Cupboard tries to solve:

- **Other users with administrator or root rights:** An admin or root account on the machine can read process memory, inspect your user session, or access your unlocked keychain.
- **A compromised OS keychain:** API Cupboard relies on Windows Credential Manager and Linux Secret Service to store and protect secrets at rest.
- **A compromised upstream API:** Once a key is sent to the configured `https://` upstream server, that server sees the key.
- **Physical access to an unlocked machine:** Anyone sitting at your unlocked session can run `cupboard` commands or open the UI.

To report a security issue in any of the in-scope checks above, see [`SECURITY.md`](../SECURITY.md).
