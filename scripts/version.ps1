<#
Derives redis-cli-go's version from git exactly as scripts/version.sh does, for
Windows shells without bash. CI checks that the two say the same; change both
together, or neither.

  scripts/version.ps1            the version, e.g. v0.0.5-main-0123456789ab
  scripts/version.ps1 -Ldflags   the -X flags for go build

Run it from the repository root. A build with the right version:

  go build -trimpath -ldflags "-s -w $(./scripts/version.ps1 -Ldflags)" -o redis-cli-go.exe ./cmd/redis-cli-go
#>
param([switch]$Ldflags)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false

$pkg = 'github.com/xiongnemo/redis-cli-go/internal/version'

# Only an exact vMAJOR.MINOR.PATCH tag is a base, never a build marker.
$tag = git describe --tags --abbrev=0 --match='v[0-9]*' --exclude='*-*' HEAD 2>$null
if ($LASTEXITCODE -ne 0) { $tag = '' }
if ($tag) {
    $commits = git rev-list --count "$tag..HEAD"
} else {
    $commits = git rev-list --count HEAD
}

$branch = if ($env:REDIS_CLI_GO_BRANCH) { $env:REDIS_CLI_GO_BRANCH } else { $env:GITHUB_HEAD_REF }
if (-not $branch -and $env:GITHUB_REF_TYPE -ne 'tag') { $branch = $env:GITHUB_REF_NAME }
if (-not $branch) {
    $branch = git rev-parse --abbrev-ref HEAD 2>$null
    if ($LASTEXITCODE -ne 0) { $branch = '' }
}
if (-not $branch -or $branch -eq 'HEAD') {
    $branch = if ($env:GITHUB_REF_TYPE -eq 'tag') { 'release' } else { 'detached' }
}

$commit = git rev-parse HEAD
$dirty = if (git status --porcelain) { 'true' } else { 'false' }

$flags = "-X $pkg.tag=$tag -X $pkg.commitsSinceTag=$commits -X $pkg.branch=$branch -X $pkg.commit=$commit -X $pkg.dirty=$dirty"
if ($Ldflags) {
    $flags
    exit 0
}
# The Go package renders the version, so there is one formatter.
$out = go run -ldflags $flags ./cmd/redis-cli-go --version
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
(($out -replace '^redis-cli-go ', '') -split ' ')[0]
