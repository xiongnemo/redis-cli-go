# AGENTS.md

The rules for working on this repository. CLAUDE.md and any other agent file
point here; change a rule here, not in a copy.

## Goal

redis-cli-go is `redis-cli` reimplemented in Go, and behaves exactly like the
real one: the same options and their parsing, the same output byte for byte
(to a terminal and to a pipe), the same exit codes, the same interactive mode
(prompt, hints, completion, history, multi-line input), the same special modes
(`--stat`, `--latency*`, `--bigkeys`, `--memkeys`, `--hotkeys`, `--scan`,
`--pipe`, `--rdb`, `--functions-rdb`, `--cluster`, `--eval`, ...), RESP2 and
RESP3, TLS, Unix sockets and URIs. Where the real one is odd, this one is odd in
the same way.

- **Reference version:** the redis-cli of Redis 8.12.0 (released 2026-11-22).
  Move it on only deliberately, in a commit of its own.
- **Known, deliberate differences** are listed here and nowhere else:
  - The command is `redis-cli-go` (see "Name").
  - It calls itself by the name it was run as (see "Name"), wherever the real
    one prints `redis-cli`.
  - `-v` / `--version` prints `<name> <version> (<go version>, <os>/<arch>)`,
    `<name>` as above. The version must stay the second word: release.yml and
    the package repository's install tests read it. Wherever else the real
    one shows its own version (the first line of `--help`, the interactive
    `help`), this one shows its own.
  - Without a server that answers `COMMAND DOCS` (not connected, or an old
    server), help, hints and completion know Redis 7.2's commands only (see
    "Licensing").
  - TLS is Go's crypto/tls, not OpenSSL: `--tls-ciphers` takes the OpenSSL
    names of the suites Go has (others are an error), `--tls-ciphersuites`
    is checked but cannot change TLS 1.3's suites, `--tls-groups` knows
    X25519, the NIST curves and X25519MLKEM768, and a failed handshake reads
    "SSL_connect failed: " with the nearest OpenSSL reason (for instance
    "certificate verify failed"), not always the same words.
  - Errors read as glibc words them (Linux's), on every system, as the
    reference prints them on Linux.

## Per-user files

As the real redis-cli: history in `~/.rediscli_history` and preferences read
from `~/.redisclirc`, moved by `REDISCLI_HISTFILE` / `REDISCLI_RCFILE`, with
every other detail of the real one's rules (when each file is read and
written, what an empty variable, an unset `HOME` or `/dev/null` means). `~` is
`$HOME`, read as the real one reads it; on Windows it is `%USERPROFILE%`.

This is a deliberate exception to the XDG layout the owner's other tools use
(nemosh has one too), so there is no `migrate` command.

## Name

The command, the binary and the packages are `redis-cli-go`, never
`redis-cli`: `/usr/bin/redis-cli` belongs to the distributions' `redis-tools`,
`redis` and `valkey` packages, and both must install side by side. No package
installs a `redis-cli`, and the Scoop manifest adds no `redis-cli` shim. The
README, and the Scoop manifest's notes, tell users this and how to alias it.

In its own text (usage, `--help`, error messages, `--version`) the program
calls itself by the name it was run as: the basename of argv[0], without
`.exe` on Windows, and `redis-cli-go` if that is empty. Wherever the real one
prints `redis-cli`, this one prints that name, so a link named `redis-cli`
reads exactly like the real one.

## Licensing

Redis is RSALv2/SSPLv1 since 7.4 and also AGPLv3 since 8.0: none of its code is
copied into this repository. Behaviour comes from the documentation and from
running the real redis-cli. Redis 7.2 and earlier, Valkey, hiredis and linenoise
are BSD licensed and may be read; anything ported from them keeps its notice in
a THIRD_PARTY_NOTICES.md. The repository has no licence of its own yet (the
owner's choice).

The built-in command table (help, hints and completion when no server answers
`COMMAND DOCS`) is generated from Redis 7.2's command docs, with Valkey's where
useful, never from a later Redis.

## Testing

- Behaviour is proved against the real redis-cli by `internal/conformance`:
  each case runs through the reference redis-cli and through redis-cli-go,
  each against a fresh redis-server on the same port, and stdout, stderr, the
  terminal's bytes, the exit status and the files left behind must be
  identical. `scripts/redis-ref.sh` builds the reference (the pinned release's
  redis-cli and redis-server) in CI. The cases are in
  `internal/conformance/testdata`; doc.go there describes their format.
- Linux runs every case. macOS, whose terminal and termios differ, runs the
  cases with a terminal, against a reference built there; a case whose words
  are glibc's or Linux's (see "Goal") is marked `linux:` with the reason.
- Every change of behaviour comes with its cases. A case for what is not
  written yet is marked `pending`. CI fails when a pending case matches, so
  `pending` always means "not done yet".
- No expected output is stored: the reference produces it on every run. CI
  first runs every case with the reference on both sides; a case that does
  not match itself is nondeterministic and needs a mask or rewriting.
- To see what the reference does, from a machine without Redis, run the probe:
  `gh workflow run probe.yml -f script='redis-cli --help'`, then read the run's
  log. Its header says what the script has to work with.
- All of that runs in GitHub Actions, never on the owner's machine. Do not
  install Redis, Docker, WSL, distributions or toolchains on the owner's
  Windows machine. Go 1.27 is installed there; `go build`, `go vet` and
  `go test` of this repository may run locally (the conformance cases skip).
- `go test ./...` must pass on Linux, macOS and Windows; CI runs `-race` where it
  can.

## Versions and releases

[docs/versioning.md](docs/versioning.md) is the rule; in short:

- `main` is the release branch: once the tag `v0.0.1` exists, every commit on
  main that passes CI is published as a prerelease. Work that is not ready goes
  on a branch.
- **Only the owner pushes `vX.Y.Z` tags.** Never create or push one, and never
  rewrite main's history.
- The version comes from `scripts/version.sh` (or `scripts/version.ps1`, kept
  identical; CI compares them) through `-ldflags -X`. Never pass version flags
  by hand.
- Checkouts that compute a version use `fetch-depth: 0`.
- A new platform goes into `.goreleaser.yaml`; a Windows one also into
  `scripts/winres.sh`, a packaged Linux one also into release.yml's smoke
  tests and docs/versioning.md.
- Windows exes carry a VERSIONINFO resource and nothing else (no manifest, no
  icon).

## Code

- Go, `CGO_ENABLED=0`, one static binary per platform. Few dependencies, each
  for a reason; prefer the standard library.
- gofmt, `go vet` for every released OS, `go mod tidy`: CI checks all three.
- LF line endings everywhere (.gitattributes).
- User-visible changes update README.md in the same commit.

## Outside this repository

The package repository (xiongnemo/packages, package.anzupop.com) and the Scoop
bucket (xiongnemo/windows-binaries-scoop-bucket) are maintained from the
owner's main session. Don't edit them from here; say what they need.
