# Changelog

Notable changes to `grcli`. This project is pre-1.0; while on `v0.x`, a breaking
change bumps the minor version.

## Unreleased

### Fixed

- `publish` sends its hub credential with the version check, so it works on a
  hub that requires sign-in for reads. Without a credential, `publish` now
  stops at that check instead of at the push.

### Changed

- Release images are signed with cosign v3, which stores the signature as an
  OCI referrer. Verifying a release from v0.8.3 on needs cosign v3 or later;
  cosign v2 does not find the signature.

### Security

- Built with Go 1.27.5 for the latest standard-library fixes.
- Bumped go-jose to 4.1.9, OpenTelemetry to 1.48.0 and golang.org/x/net to
  0.65.0 for known vulnerabilities.
- Bumped sigstore-go to 1.4.2 and rekor to 1.6.6, which drops the unmaintained
  golang.org/x/crypto/openpgp package (GO-2026-5932).

### Other

- v0.3.0-rc.1 is retracted. It is older code than 0.8.0 but was tagged after
  it, so GHCR `latest` pointed at it until this release.
- Each release tag also gets a GitHub Release with generated notes. The
  binaries stay on GHCR.

## [0.8.0] - 2026-12-20

The version jumps from 0.2.0 to 0.8.0 because this module path also carries
tags from an unrelated history from before the move to `gemaraproj`, the
highest of them v0.7.0. Those tags are now retracted, and Go only reads a
retraction from the newest version, so this release has to sort above v0.7.0
for `go install github.com/gemaraproj/grcli@latest` to pick it up.

### Changed

- **Breaking:** `publish` pushes every bundle and its signature to the staging
  repository `staging/<namespace>/<name>` and then syncs `<namespace>/<name>`
  (the `staging` package of grc-store-protocol v0.28.1 names the repository). There is no fallback to pushing
  the served repository, so this release cannot publish to a hub from before
  the staging cutover, and older releases cannot publish to a hub after it
  (their first blob push gets `401 UNAUTHORIZED`).
- The hub client's timeout rises from 60 seconds to 3 minutes, above the
  hub's 120-second catalog sync deadline.
- A refused push names the staging repository and the namespace you need to
  own, and a refused sync shows the hub's error code and says whether to
  publish again.
- **Breaking:** `cat` prints the artifact as is, and `--file` must name it.
  Bundles hold one source artifact (go-gemara v0.9.2), so the `---`
  multi-document output is gone, and a bundle with more than one artifact
  layer can no longer be fetched. A cache entry with more than one artifact
  file is treated as a miss and fetched again. (#12)
- `validate` resolves the Gemara schemas from the CUE central registry
  (`github.com/gemaraproj/gemara`) at the version in each file's
  `metadata.gemara-version` (else the latest), so no spec checkout is needed.
  `--gemara-version` / `GRCLI_GEMARA_VERSION` pins one version for every file;
  `--spec` / `GRCLI_GEMARA_SPEC_DIR` validates against a local checkout
  instead. `metadata.type` and `metadata.gemara-version` must be a plain type
  name and a plain version; anything else fails before `cue` runs. `OK`/`FAIL`
  lines now include the Gemara version, e.g. `(#Policy, gemara v1.6.0)`.
  Each `cue vet` invocation has a 30-second timeout. If a local spec comes
  from the environment or config and a version is also set there, the local
  spec wins with a warning on stderr that the version is ignored. (#6)

### Security

- Built with Go 1.26.10 for CVE-2026-111943. (#14)

### Other

- The pre-move tags v0.1.1, v0.1.2, v0.2.1 to v0.2.3, v0.3.0 and v0.4.0 to
  v0.7.0 are retracted. (#25)
- The release workflow can publish an existing tag by hand, and a pre-release
  no longer moves `latest` on GHCR. (#24)

## [0.2.0] - 2026-09-29

### Added

- `publish --version` sets `metadata.version` from the command line.
- `validate` and `publish` warn about a `mapping-references[].url` that points
  at grc.store but is not the canonical `https://grc.store/<ns>/<id>` form, or
  about an `imports`/`extends`/`lexicon` reference with no url. Warnings only;
  nothing is rewritten or refused.
- `unpack --with-references` / `--with-imports` decide whether a url names a
  hub artifact with the shared `grc-store-protocol/refurl` rule, the same one
  the hub index and the web UI follow: the hub API path, the legacy
  `/search/<ns>/<id>` form, and mixed-case segments (slugified) all resolve.
  A version suffix on `https://grc.store/<ns>/<id>` does not; the version
  belongs in the reference's `version` field.

## [0.1.0] - 2026-09-03

First release of `grcli` under `github.com/gemaraproj/grcli`, published as a
signed multi-platform OCI artifact at `ghcr.io/gemaraproj/grcli`.

### Added

- `login` / `logout` — OIDC device-flow sign-in to a hub, credentials stored
  at `$XDG_DATA_HOME/grcli/credentials.json`.
- `validate` — check Gemara YAML against the spec via `cue vet`.
- `publish` — pack an artifact plus SLSA-shaped provenance into an OCI bundle,
  sign it, push it, and notify the hub. `--license` (an SPDX expression) is
  required. Keyless signing runs in-process via `sigstore-go` using the
  GitHub Actions OIDC token; `cosign` is needed only for `--cosign-key`.
- `verify` — verify a bundle's Sigstore signature in-process; with no trust
  flags, against the signer identity the hub recorded at ingest.
- `unpack` — verify (fail-closed; `--no-verify` to skip) then extract a bundle
  to a directory from a registry or OCI layout.
- `cat` — stream an artifact's Gemara content to stdout without writing files.
- `versions <ns>/<id>` — list published versions.
- On-disk cache for remote fetches at `$GRCLI_CACHE`; `--no-cache` per run,
  `cache-enabled: false` to disable.
- Single user-global config at `$XDG_CONFIG_HOME/grcli/config.yaml`, with
  `GRCLI_*` env overrides and `--config <file>` to bypass.
- Reusable GitHub Actions workflow (`.github/workflows/publish-gemara.yml`)
  and install action (`.github/actions/install`).
