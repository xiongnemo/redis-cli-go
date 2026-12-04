#!/usr/bin/env bash
# redis-cli-go.exe's file properties (Properties > Details on Windows): a
# VERSIONINFO resource for the version being built. .goreleaser.yaml runs it
# before the builds:
#
#   scripts/winres.sh v0.0.5-main-0123456789ab 0.0.5 Prerelease
#   scripts/winres.sh v0.1.0 0.1.0
#
# The version as published, its X.Y.Z, and Prerelease when it is published as
# a prerelease (docs/versioning.md).
#
# It writes cmd/redis-cli-go/winres.json and from it
# cmd/redis-cli-go/rsrc_windows_<arch>.syso, both ignored by git. go build
# links a .syso named for an OS and architecture into that target's build
# only, so the others are as before. RT_VERSION and nothing else: a manifest
# would change how Windows runs the program (DPI awareness, OS version, code
# page).
set -euo pipefail

version=${1:-} numeric=${2:-}.0 flags=${3:-}
if [[ ! $version =~ ^v[0-9] || ! $numeric =~ ^[0-9]+\.[0-9]+\.[0-9]+\.0$ || ! $flags =~ ^(Prerelease)?$ ]]; then
  echo "usage: scripts/winres.sh vX.Y.Z[-...] X.Y.Z [Prerelease]" >&2
  exit 2
fi

dir=cmd/redis-cli-go
# goreleaser's windows targets; a new one goes here too.
arches=386,amd64,arm64

# 2026 is the year of the first commit. FileDescription is the line the
# package repository's project list shows.
cat > "$dir/winres.json" <<EOF
{
  "RT_VERSION": {
    "#1": {
      "0000": {
        "fixed": {
          "file_version": "$numeric",
          "product_version": "$numeric",
          "flags": "$flags"
        },
        "info": {
          "0409": {
            "CompanyName": "Nemo Xiong",
            "FileDescription": "redis-cli reimplemented in Go, behaving exactly like the real one.",
            "FileVersion": "$version",
            "InternalName": "redis-cli-go",
            "LegalCopyright": "Copyright © 2026 Nemo Xiong",
            "OriginalFilename": "redis-cli-go.exe",
            "ProductName": "redis-cli-go",
            "ProductVersion": "$version"
          }
        }
      }
    }
  }
}
EOF
go run github.com/tc-hib/go-winres@v0.3.3 make --in "$dir/winres.json" --out "$dir/rsrc" --arch "$arches"
