# ADR 0010: Upgrade test against published releases only

- **Status:** Accepted
- **Date:** 2026-12-07

## Context

The CI step "backup and restore across an upgrade" (`scripts/upgrade-test.sh`) starts the previous release from `docker.io/nerdoe/gomnom:<tag>`, lets it write data and a backup, and checks that the build under test restores and migrates it. The previous release is the newest release tag of the repository before the version under test.

A tag exists as soon as it is pushed, but its image only appears on Docker Hub when the publish job of the tag's CI run is done, about 15 minutes later. Every pull request whose CI runs in that window picks the new tag, cannot pull its image and fails, although nothing is wrong with the change. This happened to the first Dependabot pull request right after `1.0.0-rc1`; a rerun fixed it.

## Decision

- The upgrade test uses as previous release the newest release tag before the version under test **whose image is published**. It checks this with `docker manifest inspect` before pulling.
- Tags without a published image are skipped with a notice in the log (`upgrade test: 1.2.0 not published yet, using 1.1.0`).
- If no earlier release has a published image, the test is skipped with a notice, as it already is when there is no earlier release at all.
- The order of versions stays as it is: release candidates come before their release (`1.0.0-rc1` < `1.0.0`).

## Consequences

- Pull requests no longer fail because a release is being published at the same time; no manual reruns.
- A tag whose publish job failed is skipped silently in pull requests. That failure is already visible as a red CI run of the tag itself, so it is not hidden.
- While `DOCKERHUB_ENABLED` is not `true` there are no new images on Docker Hub, and the test falls back to older published releases or skips. Using GHCR instead would need a registry login in the e2e job and is left out on purpose.
- Alternatives considered: rerunning by hand (works, but every release window needs attention); waiting for the image in the test (slows pull requests by up to 15 minutes); ignoring tags younger than a fixed time (guesses instead of checking).
