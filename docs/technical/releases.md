# Releases

1. Make sure CI on `main` is green.
2. Publish a GitHub release with a tag such as `v0.1.0`, or `v0.2.0-rc.1` marked
   as a pre-release.

The `Release` workflow runs all CI jobs again and then publishes
`ghcr.io/neokil/branchverse:<tag>` for amd64 and arm64 with SBOM and provenance.
A release that is not a pre-release also moves `latest`.

- An existing version tag is never replaced; the workflow fails instead.
- `latest` follows the most recently published stable release, also when that is
  a patch of an older version line.

## Repository settings

Needed once, outside this repository's files:

- After the first publication, set the visibility of the GHCR package, or give
  the preview host credentials for it.
- Recommended: protect `main` and require the CI checks, protect `v*` tags, and
  enable secret scanning and Dependabot alerts.

## Dependency updates

Dependabot proposes updates weekly. After updating Go or npm dependencies, or the
Docker image in the `Dockerfile`, run `make generate` for the notices. For a new
Docker image also replace the license files in `scripts/third-party` if they
changed. Tool versions in the `Makefile` and the Cloudflare and registry images
in tests are updated by hand where Dependabot does not see them.
