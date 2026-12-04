# redis-cli-go

`redis-cli`, reimplemented in Go to behave exactly like the real one: the same
options, output, exit codes and interactive mode, in one static binary for
Linux, macOS, Windows and the BSDs.

It is compared, case by case, with the `redis-cli` of Redis 8.12.0 (see
AGENTS.md, "Testing").

**Status:** everything redis-cli does behaves as Redis's own: the options
and their errors, `--help`, URIs and `REDISCLI_AUTH`; commands from the
command line and from stdin, every reply type of RESP2 and RESP3 in each
output format (`--raw`, `--csv`, `--json`, `--quoted-json`), `-r`, `-i`,
`-x`, `-X`, MONITOR and SUBSCRIBE; TCP, Unix sockets and TLS; the
interactive mode (line editing, hints, completion, `help`, history in
`~/.rediscli_history`, `~/.redisclirc`); the special modes (`--scan`,
`--bigkeys`, `--memkeys`, `--keystats`, `--hotkeys`, `--pipe`, `--rdb`,
`--functions-rdb`, `--replica`, `--eval` and `--ldb`, `--stat`,
`--latency*`, `--intrinsic-latency`, `--lru-test`, `--vset-recall`); and the
`--cluster` manager, with 8.12's atomic slot migration where the servers
have it and slot by slot where they do not. It is checked against servers
of 8.12, 7.2 and 6.2, on Linux and (the terminal) on macOS.
Differences you may notice:

- `--version` (and the first line of `--help`, and `help`) give this
  program's version, not Redis's.
- Without a server that answers `COMMAND DOCS`, help, hints and completion
  know the commands of Redis 7.2, not those added since.
- TLS is Go's, not OpenSSL: `--tls-ciphers` knows the common OpenSSL names
  only, `--tls-ciphersuites` cannot change TLS 1.3's suites, and a failed
  handshake is worded differently.
- System errors ("Connection refused") read as on Linux everywhere, glibc's
  words, where Redis's own uses its system's.

## The command is `redis-cli-go`

It is deliberately not called `redis-cli`, so it never collides with Redis's
own: on Linux that file belongs to the distribution's `redis-tools` (Debian,
Ubuntu) or `redis` / `valkey` (Fedora, Alpine) package, and both can be
installed side by side. Where you want to type `redis-cli`, add an alias:

```sh
alias redis-cli=redis-cli-go          # bash, zsh: in ~/.bashrc or ~/.zshrc
```

```powershell
Set-Alias redis-cli redis-cli-go      # PowerShell: in $PROFILE
```

It calls itself by the name it was run as, in usage, help, errors and
`--version`: through an alias that is still `redis-cli-go`; through a link or
copy named `redis-cli` (`redis-cli.exe` on Windows) it is `redis-cli`, and the
text reads as Redis's own does.

## Install

Builds are on [GitHub Releases](https://github.com/xiongnemo/redis-cli-go/releases)
once the first version is tagged. They will also come from
[Nemo's Packages](https://package.anzupop.com) (apt, dnf, apk, MacPorts) and the
[Scoop bucket](https://github.com/xiongnemo/windows-binaries-scoop-bucket).

Every release has a `checksums.txt` covering its files, signed by GitHub
Actions with Sigstore:

```sh
cosign verify-blob --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/xiongnemo/redis-cli-go/\.github/workflows/release\.yml@refs/(tags/v|heads/main$)' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt
sha256sum --check --ignore-missing checksums.txt
```

## Build

```sh
go build -trimpath -ldflags "-s -w $(scripts/version.sh --ldflags)" ./cmd/redis-cli-go
```

```powershell
go build -trimpath -ldflags "-s -w $(./scripts/version.ps1 -Ldflags)" -o redis-cli-go.exe ./cmd/redis-cli-go
```

A plain `go build ./cmd/redis-cli-go` works too; its version then says
`v0.0.1-unknown-<commit>`. Versions and releases: [docs/versioning.md](docs/versioning.md).
