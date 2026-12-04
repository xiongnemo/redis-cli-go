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

- **Reference version:** not pinned yet. Pin one Redis release's redis-cli here
  (e.g. "Redis 8.x.y redis-cli") before writing behaviour, and move it on only
  deliberately, in a commit of its own.
- **Known, deliberate differences** are listed here and nowhere else:
  - The command is `redis-cli-go` (see "Name").
  - `-v` / `--version` prints `redis-cli-go <version> (<go version>, <os>/<arch>)`.
    The version must stay the second word: release.yml and the package
    repository's install tests read it.

## Open decisions: ask the owner, don't settle them yourself

- **Per-user files.** The real redis-cli keeps `~/.rediscli_history` and reads
  `~/.redisclirc` (moved by `REDISCLI_HISTFILE` / `REDISCLI_RCFILE`). The
  owner's tools otherwise keep per-user files in the XDG layout under `~`
  (also on Windows and macOS), with a `migrate` command. Which one applies
  here is the owner's call.
- **The program name in usage and error text** that the real one prints as
  `redis-cli`.

## Name

The command, the binary and the packages are `redis-cli-go`, never
`redis-cli`: `/usr/bin/redis-cli` belongs to the distributions' `redis-tools`,
`redis` and `valkey` packages, and both must install side by side. No package
installs a `redis-cli`, and the Scoop manifest adds no `redis-cli` shim. The
README, and the Scoop manifest's notes, tell users this and how to alias it.

## Licensing

Redis is RSALv2/SSPLv1 since 7.4 and also AGPLv3 since 8.0: none of its code is
copied into this repository. Behaviour comes from the documentation and from
running the real redis-cli. Redis 7.2 and earlier, Valkey, hiredis and linenoise
are BSD licensed and may be read; anything ported from them keeps its notice in
a THIRD_PARTY_NOTICES.md. The repository has no licence of its own yet (the
owner's choice).

## Testing

- Behaviour is proved against the real redis-cli: the same invocation, against
  the same server, run by both, with stdout, stderr and exit code compared.
  That runs in GitHub Actions (a Redis service container or the pinned
  release's binaries), never on the owner's machine.
- Do not install Redis, Docker, WSL, distributions or toolchains on the owner's
  Windows machine. Go 1.27 is installed there; `go build`, `go vet` and
  `go test` of this repository may run locally.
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
