# Contributing to API Cupboard

Thank you for your interest. This file tells you how to report problems and send changes.

## Before you start

- Join the [PulseEngine Discord](https://discord.gg/VU8RUByEeG) to see open issues on the commission board and to ask questions. To claim an issue, comment on it here on GitHub. You can hold at most two issues at a time. When a pull request for one of them is merged, you can claim another.
- Read [`docs/project-plan.md`](docs/project-plan.md). It defines the scope.
- Features that are out of scope (tray app, key rotation, rate limits, macOS, sync) go in a `v2-ideas` issue. Do not send a pull request for them.
- For security problems, do not open a public issue. Read [`SECURITY.md`](SECURITY.md).

## Report a bug

Open an issue and include:

1. Your OS and version (for example, Windows 11 or Arch Linux).
2. The output of `cupboard --version`.
3. The steps to reproduce the problem.
4. What you expected and what happened.

Do not paste API keys, tokens or the contents of your keychain.

## Set up the project

Requirements:

- Go (the version in `go.mod`)
- Git
- On Linux: a running Secret Service (for example `gnome-keyring` or `kwallet`)

```sh
git clone https://github.com/<owner>/api-cupboard.git
cd api-cupboard
go build ./...
go test ./...
```

## Send a change

1. Fork the repository and create a branch from `main`.
2. Keep each pull request to one change.
3. Run these commands before you push:

   ```sh
   gofmt -l .
   go vet ./...
   go test ./...
   ```

4. Add tests for new behavior. Changes to `internal/proxy` or `internal/ui` must include tests for the security checks they touch.
5. Write a clear pull request title and describe what changed and why.

## Code rules

- Use the Go standard library first. Add a dependency only if there is a strong reason, and explain it in the pull request.
- Keep functions small and names clear.
- Keep comments short.
- Never log, print or return secrets in errors.
- Do not weaken a security check to make a test pass.

## Changes that always wait for a maintainer

A pull request waits for a maintainer's own review, however small it is, when it does one of these things:

- It changes `.github/`, dependency files, shell scripts, a Makefile, test setup such as `conftest.py`, `LICENSE`, `SECURITY.md`, this file or `docs/project-plan.md`.
- It changes crypto, authentication or key handling.
- It changes more than 600 lines.
- It contains text that a person cannot see on GitHub, such as zero-width or direction-override characters. The `Hidden text` check fails such a pull request.
- Its description, comments, commit messages or code address an AI tool or try to give instructions to a reviewer.

Write your pull request for the people who read it. Text that tries to steer a review counts against the pull request.

## Commit messages

Use a short summary line in the imperative mood, for example:

```text
proxy: reject requests with unknown Host header
```

## License

When you contribute, you agree that your contribution is licensed under the [MIT License](LICENSE).
