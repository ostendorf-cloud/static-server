# Contributing

## Set up

```sh
mise install
```

You need a container engine for `check:image`. The default is Podman. Set `ENGINE=docker` to use Docker.

## Checks

```sh
task check
```

Each check is its own task named `check:<name>`. CI runs one job per check, named like the check. Each job is a required status of `main`.

- `check:go-lint`, `check:go-test` and `check:go-vuln` cover the Go code. The tests run with the race detector.
- `check:fuzz` runs every fuzz test for a short time. A finding is a bug to fix, and its input becomes a seed in `testdata`.
- `check:image` builds the base image and the two examples, and runs each of them read-only, without capabilities and without network. It then runs each with a published port on the loopback address and reads real answers.
- `check:scripts-lint` and `check:scripts-test` cover the Python scripts.
- `check:gitignore` fails when the `.gitignore` differs from the stacks in its managed region. `task gitignore:sync` renders the region again after a tool update. Add own lines below the region, with a comment that says why.

## Commits and pull requests

- Conventional Commit: `type(scope): subject`, at most 72 characters.
- Every commit is signed and has a `Signed-off-by` line: `git commit -s`.
- One feature per pull request, with its tests and its documentation in `docs/`.
- Pull requests are squash merged.

## Releases

Releases are cut with `release-me`. It keeps one release pull request open with the next version and the changelog. Merging that pull request tags the commit and creates the release as a draft. The workflow `release` then builds the image `ghcr.io/<owner>/static-server` for `linux/amd64` and `linux/arm64`, pushes it with an SBOM and a provenance attestation, and signs it with keyless `cosign`. When the image is there, the workflow makes the release public.

The image has one tag, its full version. No tag moves, and a published version is never overwritten. To repeat a failed publish for an existing tag, run the workflow by hand on `main` with the tag. The tag must be on `main` and have a release. The repeat completes what is missing.

Releases start once the variable `GH_APP_RELEASE_CLIENT_ID` and the secret `GH_APP_RELEASE_PRIVATE_KEY` of a GitHub App with write access to contents, pull requests and issues exist. Until then the release job is skipped.

After the first release the owner makes the package `static-server` public in the package settings.
