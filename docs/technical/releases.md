# Releases

1. Make sure CI on `main` is green.
2. Publish a GitHub release with a tag such as `v1.0.0`, or `v1.1.0-rc.1` marked
   as a pre-release, and describe the changes in its notes.

The `Release` workflow runs all CI jobs again and then publishes
`<image>:<tag>` to Docker Hub for amd64 and arm64 with SBOM and provenance. A
release that is not a pre-release also moves `latest`.

- An existing version tag is never replaced; the workflow fails instead.
- `latest` follows the most recently published stable release, also when that is
  a patch of an older version line.

## Repository settings

Needed once, outside this repository's files, under the settings of GitHub
Actions:

| Kind | Name | Value |
| --- | --- | --- |
| Variable | `DOCKERHUB_IMAGENAME` | Docker Hub repository, `neokil/branchverse` |
| Secret | `DOCKERHUB_USERNAME` | Docker Hub user that may push to it |
| Secret | `DOCKERHUB_TOKEN` | Access token of that user with write access |

- A private Docker Hub repository needs credentials on the preview host.
- Recommended: protect `main` and require the CI checks, protect `v*` tags, and
  enable secret scanning and Dependabot alerts.

## Dependency updates

Dependabot proposes updates weekly. After updating Go or npm dependencies, or the
Docker image in the `Dockerfile`, run `make generate` for the notices. For a new
Docker image also replace the license files in `scripts/third-party` if they
changed. Tool versions in the `Makefile` and the registry and busybox images in
the container checks are updated by hand where Dependabot does not see them.
