#!/usr/bin/env bash
# The reference redis-cli-go is compared with (AGENTS.md, "Testing"): Redis's
# own redis-cli, and the redis-server the comparisons run against, at the
# version AGENTS.md pins, built from the release tarball with TLS.
#
#   scripts/redis-ref.sh DIR        build into DIR: redis-cli, redis-server
#   scripts/redis-ref.sh --version  the pinned version
#
# CI only. The source is downloaded and built on the runner, never kept in or
# read for this repository (AGENTS.md, "Licensing").
#
# Moving the reference on is a commit of its own: these two lines, and the
# version in AGENTS.md.
set -euo pipefail

version=8.12.0
sha256=b0100a879b2d45dc97d8fda941127609d648f8913008db1b65a2f72a8ae36c8b

if [ "${1-}" = --version ]; then
  echo "$version"
  exit 0
fi
dir=${1:?usage: scripts/redis-ref.sh DIR | --version}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
say() { echo "$(date -u +%H:%M:%S) $*"; }

say "downloading redis-$version"
curl -fsSL --retry 3 --connect-timeout 20 -o "$work/redis.tar.gz" "https://download.redis.io/releases/redis-$version.tar.gz"
echo "$sha256  $work/redis.tar.gz" | shasum -a 256 -c - >/dev/null
tar -xzf "$work/redis.tar.gz" -C "$work"

# Linux (Ubuntu) and macOS, whose OpenSSL is Homebrew's.
make_args=(BUILD_TLS=yes)
case "$(uname -s)" in
Darwin)
  jobs=$(sysctl -n hw.ncpu)
  make_args+=("OPENSSL_PREFIX=$(brew --prefix openssl@3)")
  ;;
*)
  jobs=$(nproc)
  if ! [ -e /usr/include/openssl/ssl.h ]; then
    say "installing libssl-dev"
    sudo apt-get update -q
    sudo apt-get install -yq libssl-dev
  fi
  ;;
esac
# Only the two programs, in src: the top-level make also builds the modules
# (most of ten minutes), which the servers the cases run never load.
say "building with $jobs jobs"
if ! make -C "$work/redis-$version/src" -j"$jobs" "${make_args[@]}" redis-server redis-cli >"$work/build.log" 2>&1; then
  tail -n 100 "$work/build.log"
  exit 1
fi
say "built; the log's last lines:"
tail -n 5 "$work/build.log"

mkdir -p "$dir"
install -m 755 "$work/redis-$version/src/redis-cli" "$work/redis-$version/src/redis-server" "$dir/"

got=$("$dir/redis-cli" -v | cut -d' ' -f2)
if [ "$got" != "$version" ]; then
  echo "built redis-cli $got, want $version" >&2
  exit 1
fi
echo "redis-cli and redis-server $version in $dir"
