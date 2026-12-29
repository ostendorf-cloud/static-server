# Contributing

## Set up

Review `mise.toml` and `mise.lock` before trusting the checkout. Keep `mise` on PATH for Git. Without shell activation, prefix each task command with `mise exec --`.

```sh
mise trust
mise install --locked
mise exec -- oc-checks --version
git config core.hooksPath hooks/git
mise exec -- task install:web
```

`task image` builds the base image as `localhost/static-server:dev`. `task image:examples` builds the two example sites on it.

You need a container engine for `check:image` and `check:chart-install`. The default is Podman. Set `ENGINE=docker` to use Docker for the chart install.

The repository holds the server (`cmd`, `internal`), the landing page (`apps/landing`), the documentation app (`apps/docs`) with its pages in `docs/` and `docs/de/`, the images (`build/`), the Helm chart (`charts/static-server`), the agent skill (`skills/static-server`) and the manifests of the Claude Code plugin (`.claude-plugin/`). `task dev:docs` serves the documentation on port 3100 and `task dev:landing` the landing page on port 3200.

## Checks

```sh
task check --concurrency 4
```

The full run builds images, starts a k3s cluster and runs browsers. A lower concurrency keeps the builds from timing out on a small machine.

Each check is its own task named `check:<name>`. CI runs one job per check, named like the check. Each job is a required status of `main`.

A pull request runs `go-test-macos` and `smoke-macos` only when its files can affect them. The job `affected` decides it with `scripts/affected_checks.py` from `.github/affected-checks.json`. A skipped job counts as passed. When `affected` fails, both run.

The release pull request (branch `release-me/main` of this repository, not a fork) and a push to `main` run every check. `task check` always runs everything.

A Go test that starts to read a path outside its package needs that path in the map. `check:scripts-test` fails when the map misses a package the macOS checks build, or when a test reads files by path and is not listed.

- `check:go-lint`, `check:go-test` and `check:go-vuln` cover the Go code. The tests run with the race detector.
- `check:fuzz` runs every fuzz test for a short time. A finding is a bug to fix, and its input becomes a seed in `testdata`.
- `check:image` builds the base image and the two examples, and runs each of them read-only, without capabilities and without network. It then runs each with a published port on the loopback address and reads real answers.
- `check:scripts-lint` and `check:scripts-test` cover the Python scripts.
- `check:docs-i18n`, `check:docs-lint`, `check:docs-links`, `check:docs-test` and `check:docs-typecheck` cover the documentation: both languages have the same pages, and no link or anchor is broken.
- `check:landing-i18n`, `check:landing-lint`, `check:landing-test`, `check:landing-typecheck` and `check:landing-e2e` cover the landing page. The browser tests run against the real server, with an accessibility scan.
- `check:seo` builds both sites as the images build them, serves them with the real server in two layouts (one origin with paths, and one origin each) and checks the search engine data of every page the sitemaps list.
- `check:chart-lint`, `check:chart-unittest`, `check:chart-kubeconform`, `check:chart-docs` and `check:chart-install` cover the chart. `check:chart-kubeconform` keeps the Kubernetes schemas in `.task/kubeconform` and repeats a failed download after a pause, for up to 25 minutes in total. `check:chart-install` installs the chart into a k3s cluster that enforces NetworkPolicy, in both layouts with the policy on, and requests the pages. The container engine must be able to run a privileged container. Rootless podman may not, and then `--engine docker` (`ENGINE=docker task check:chart-install`) works.
- `check:commit-subjects` and `check:commit-signoff` check the commit messages of the range from `origin/main`. `check:commit-signatures` asks GitHub whether every commit of the pull request is verified and has nothing to do outside a pull request.
- `check:go-mod` fails when `go.mod` is not what `go mod tidy` writes.
- `check:gitignore` fails when the `.gitignore` differs from the stacks in its managed region. `task gitignore:sync` renders the region again after a tool update. Add own lines below the region, with a comment that says why.

### Shared checks

After setup, the commit hook and the commit, license and spelling checks work offline outside pull requests. The range defaults to `origin/main..HEAD` and both refs must exist. Override it with `task check:commit-subjects BASE=main HEAD=my-branch` or the same arguments to `task check:commit-signoff`. Both skip merges. In pull request CI, `check:commit-signatures` needs network access to the GitHub API and a repository token with read access to contents and pull requests. It checks every commit, including merges.

`checks.toml` lists the license and spelling exclusions and their reasons. Run `task fix:license-headers` to add missing SPDX lines. Review incorrect identifiers separately. The checks themselves never edit files.

For upgrades, follow the [release verification procedure](https://github.com/ostendorf-cloud/scripts/blob/v0.1.0/README.md#-install) for the target version. Refresh the lock for Linux and macOS, then add the two tools the Windows jobs install.

```sh
mise lock --platform linux-x64,linux-arm64,macos-arm64
mise lock --platform windows-x64 go task
mise lock --check --platform windows-x64 go task
```

Compare every scripts archive checksum in `mise.lock` with the signed sum. Reject pin-only updates and mismatched checksums.

## Commits and pull requests

- Conventional Commit: `type(scope): subject`, at most 72 characters.
- Every commit is signed and has a `Signed-off-by` line: `git commit -s -S`.
- One feature per pull request, with its tests and its documentation in `docs/`.
- A change of a manifest key, a setting, a placeholder rule, a serving rule or `check` that the skill `skills/static-server` names also changes the skill.
- Pull requests are squash merged.

## Releases

Releases are cut with `release-me`. It keeps one release pull request open with the next version and the changelog. Merging that pull request tags the commit and creates the release as a draft. The workflow `release` then builds the images `ghcr.io/<owner>/static-server`, `static-server-docs` and `static-server-landing` for `linux/amd64` and `linux/arm64`. Each image is built per platform on a native runner, all at the same time, and pushed by digest with an SBOM and a provenance attestation. A merge job joins the platforms into one index, tags it with the version, checks that it holds both platforms with their attestations and signs it with keyless `cosign`. The docs and the landing image start from the index of the base image by its digest. `task release:image NAME=…` builds all platforms locally with QEMU and pushes nothing. After the images it pushes the chart as `oci://ghcr.io/<owner>/charts/static-server` and signs it. The version of the chart and its `appVersion` is the release version, and the release pull request sets both. It also sets the version of the Claude Code plugin in `.claude-plugin/plugin.json`. When everything is there, the workflow makes the release public.

Every image has one tag, its full version. No tag moves, and a published version is never overwritten. To repeat a failed publish for an existing tag, run the workflow by hand on `main` with the tag. The tag must be on `main` and have a release. The repeat completes what is missing.

Releases start once the variable `GH_APP_RELEASE_CLIENT_ID` and the secret `GH_APP_RELEASE_PRIVATE_KEY` of a GitHub App with write access to contents, pull requests and issues exist. Until then the release job is skipped.

After the first release the owner makes the packages `static-server`, `static-server-docs`, `static-server-landing` and `charts/static-server` public in the package settings.
