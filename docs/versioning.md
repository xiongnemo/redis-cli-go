# Versions

The format:

```text
v{major}.{minor}.{patch}-{branch}-{first 12 characters of the commit}[-dirty]
```

- **The patch number counts itself.** It starts at the nearest `vX.Y.Z` tag and
  goes up by one with every commit after it: the third commit after `v0.1.0` is
  `v0.1.3-main-<commit>`. Nobody edits a patch number by hand.
- **A tagged commit is that version.** On the commit of a `vX.Y.Z` tag, with no
  uncommitted changes, the version is `v0.1.0` itself, without branch or commit.
- **Before any tag exists** the count starts at `v0.0.1`, for local builds only;
  nothing is published. The version line begins with the tag `v0.0.1`, which
  the owner pushes.
- **A minor or major bump** is a new `vX.Y.0` tag on the commit you want, pushed.
  Later commits count up from it.
- Characters a file name cannot carry are replaced by `-` in the branch name;
  uncommitted changes add `-dirty`.
- `redis-cli-go --version` (or `-v`) prints `redis-cli-go <version> (<go version>, <os>/<arch>)`.
  The first word is the name it was run as (AGENTS.md, "Name"). The version is
  always the second word: the release workflow and the package repository's
  install tests read it from there.
- `scripts/version.sh` works the version out and `-ldflags -X` writes it into
  `internal/version`; CI and local builds use the same script.
  `scripts/version.ps1` is the same for Windows shells without bash, and CI
  checks that the two agree.

## Two kinds of tag

- `vX.Y.Z`: a base, pushed by hand. It sets the version line.
- `vX.Y.Z-branch-commit`: a prerelease's marker, made by the release workflow.
  It is **never** a base (tags with a `-` are excluded when counting).

`tag-guard` reports any other shape.

## Releases

`.github/workflows/release.yml`:

- **Every commit on main that passes CI** is published as a GitHub prerelease,
  e.g. `v0.0.5-main-0123456789ab`; the workflow creates its tag.
- **Pushing a `vX.Y.Z` tag** publishes that version: with patch 0 (a minor or
  major bump, e.g. `v0.1.0`) it is a release and becomes Latest; any other (the
  starting `v0.0.1`, say) is a prerelease too.
- Before a release, check that the commit passed CI on main, then tag it:

  ```sh
  git tag v0.1.0 <commit> && git push origin v0.1.0
  ```

- Platforms: Linux (amd64, 386, armv6, armv7, arm64, loong64, mips and mipsle
  without an FPU, mips64, mips64le, ppc64, ppc64le, riscv64, s390x), macOS
  (amd64, arm64), Windows (amd64, 386, arm64), FreeBSD (amd64, 386, arm64),
  OpenBSD and NetBSD (amd64, arm64) and DragonFly (amd64). Archives are
  `redis-cli-go_<version without v>_<os>_<arch>.tar.gz`, `.zip` on Windows.
- deb, rpm and apk packages are built for the Linux architectures Debian,
  Fedora or Alpine ship (amd64, 386, armv7, arm64, loong64, ppc64le, riscv64,
  s390x). They install `/usr/bin/redis-cli-go` and never a `redis-cli`.
- `redis-cli-go.exe` carries this version in Properties → Details
  (`scripts/winres.sh`): file and product version `major.minor.patch.0`, the
  strings the full version, and a prerelease is marked as one.
- Package versions: a release is `0.1.0`; a prerelease is `0.0.5~pre` (apk
  `0.0.5_pre`), which sorts before `0.0.5`.
- Before anything is published, the deb, rpm and apk are installed in Debian,
  Ubuntu, Fedora, Rocky and Alpine containers (arm64, armv7, 386, riscv64,
  ppc64le and s390x under QEMU), and the installed `redis-cli-go --version`
  must say this version.
- A manual run of the workflow builds and publishes nothing; the files are
  the run's artifacts.
- After publishing, [package.anzupop.com](https://package.anzupop.com) is told
  (this needs the `PACKAGES_DISPATCH_TOKEN` secret): releases go to `stable`,
  prereleases to `nightly`, and it passes the news on to the Scoop bucket.
  Without the secret the release still ships, and its scheduled sweep finds it.
