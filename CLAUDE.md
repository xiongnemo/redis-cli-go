# CLAUDE.md

Read [AGENTS.md](AGENTS.md) first. It is the single source of truth for this
repository's rules; do not restate or fork them here. This file only records
what is specific to running Claude Code on the owner's Windows machine.

## Shell

The shell is PowerShell. There is no Git Bash: `bash` is WSL's launcher in
System32, and no WSL distribution may be installed, so do not run the `.sh`
scripts locally. Use the PowerShell equivalent, and set the module proxy, which
the network needs:

```powershell
$env:GOPROXY = 'https://goproxy.cn,direct'
go test ./...
go build -trimpath -ldflags "-s -w $(./scripts/version.ps1 -Ldflags)" -o redis-cli-go.exe ./cmd/redis-cli-go
./scripts/version.ps1      # the version this checkout builds as
```

Anything that needs Redis, Docker or bash runs in GitHub Actions.
