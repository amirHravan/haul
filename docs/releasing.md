# Branches, tags and releases

[Haul documentation](README.md)

## Branch workflow

Keep `main` releasable. Start short-lived branches from updated `main`. Use `feat/<topic>`, `fix/<topic>` or `docs/<topic>` for ordinary changes. Review the diff, include relevant tests and update the guides for user-visible changes. Merge after checks pass.

Use `release/vX.Y.Z` to stabilize a version. Reserve this branch for release changes and fixes. Use a patch increment for compatible fixes, a minor increment for compatible features and a major increment for breaking changes. Consider CLI flags, JSON output, configuration, queue compatibility and recovery when assessing compatibility.

## Prepare a candidate

For v1.0.0 the release branch already exists. For later versions, create a fresh branch from `main` and update `VERSION` with the numeric version, without the leading v. Add the matching entry in [CHANGELOG.md](../CHANGELOG.md). Confirm the public identity in `packaging/maintainer`. After a Go or dependency change, run `python3 packaging/notices.py > THIRD_PARTY_NOTICES.txt` with the CI Go version and review the changes. The release script requires GNU tar, gzip and dpkg-deb. Keep the toolchain and packaging tools consistent when comparing builds.

On Linux use Go, Make, Python 3, sha256sum and the [test dependencies](development.md). Run the following from the repository root.

```sh
go mod verify
make build
make test
python3 tests/cli.py ./bin/haul
make test-release
git diff --check
```

Commit the reviewed changes. From the clean branch run `make release`. This creates the native Debian package, a gzip-compressed tar archive and a checksum file in `dist/`. For arm64 on amd64 use `GOARCH=arm64 make release`. A cross-build still needs runtime testing on the target architecture. The separate GoReleaser configuration is experimental and is outside this release procedure.

## Finalize locally

After approval, fast-forward main so the tested commit and the tag point to exactly the same tree. If main advanced, reconcile the changes on the release branch and rerun the checks. For the first release use

```sh
(
  set -eu
  test -z "$(git status --porcelain)"
  candidate=$(git rev-parse refs/heads/release/v1.0.0)
  git switch main
  git merge --ff-only "$candidate"
  test "$(git rev-parse HEAD)" = "$candidate"
  test "$(cat VERSION)" = 1.0.0
  make release
  GOARCH=arm64 make release
  (cd dist && sha256sum -c haul_1.0.0_linux_amd64.sha256 haul_1.0.0_linux_arm64.sha256)
  git tag -a v1.0.0 "$candidate" -m "Haul v1.0.0"
  git show --no-patch v1.0.0
)
```

Stop on any failure. Substitute the correct version and architecture on subsequent releases. Compare `haul version` from the extracted package with `git rev-parse HEAD`. An annotated tag identifies a commit. A signed tag additionally authenticates its signer when verified against a trusted key.

## Publish separately

Once a remote and publication are approved, push main and the single release tag. The Linux workflow checks the tag against `VERSION` and stages packages as CI artifacts. It does not publish a release. Attach the matching packages and checksum files to the release with the changelog entry. Verify the downloaded copies. Keep published tags immutable. For an urgent fix on an earlier version, branch from its tag, release a new patch version, then bring the fix back to main. See [rollback](install.md#upgrade-and-rollback) for installed systems.
