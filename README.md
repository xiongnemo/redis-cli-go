# redis-cli-go

`redis-cli`, reimplemented in Go to behave exactly like the real one: the same
options, output, exit codes and interactive mode, in one static binary for
Linux, macOS, Windows and the BSDs.

**Status:** skeleton. Only `redis-cli-go --version` works so far.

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
