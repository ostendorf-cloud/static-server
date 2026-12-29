---
name: static-server
description: "Rules for serving a static site or a single page app with static-server: image, manifest, placeholders, runtime settings, compressed files, browser tests. Use when writing its Containerfile, static-server.yaml or the build of the site."
license: Apache-2.0
---

# static-server

## Image

- `FROM` the `static-server` image, pinned by release version and digest. No own file server.
- Copy the built files to `/public` and the manifest to `/static-server.yaml`.
- End with `RUN ["/static-server", "check"]` in array form. The image has no shell.

## Manifest

- Set `mode: spa` for single-page apps. Otherwise keep `site`.
- `cache.immutable` lists only folders whose files have a content hash in their name, such as `assets/`. For Nuxt: `immutable: [_nuxt/]` and `revalidate: [_nuxt/builds/]`.
- Each address the app calls is a variable of type `url` and is in `csp.connect` as `${name}`.

## Runtime settings

- Declare each setting under `variables`. The operator sets it as `STATIC_SERVER_VAR_<NAME>`.
- Set `runtime_config.path: /config.json` and list the settings in `runtime_config.variables`. Neither has a default.
- Validate the file in the app. It omits unset variables.
- Load `config.json` relative to the base path before startup.
- To redirect only the root by browser language, pair `STATIC_SERVER_LANGUAGE_STARTS=en-US=/en-US/,de-DE=/de-DE/` with `STATIC_SERVER_DEFAULT_LANGUAGE=en-US` (Helm: `languageStarts` and `defaultLanguage`).
- Supply both pages first. Omit the base path from targets and include it in direct language links, including English (`/docs/en-US/`).
- Set the memory limit to 2 × `bytes` of the log line `site loaded` + 32 MiB.

## Placeholders

- Prerender placeholders for addresses and the base path. The server fills them in at startup. Read [references/placeholders.md](references/placeholders.md) first.
- The operator sets `STATIC_SERVER_PUBLIC_URL` to the public address with its base path.

## Compressed files

- Build `.br`, `.zst` or `.gz` files next to the text files. For Nuxt: `nitro.compressPublicAssets: true`.
- Rebuild copies after edits. `check` rejects stale copies.
- The server reads all `Accept-Encoding` lines together. An explicit coding takes precedence over `*` in either order, including for gzip generated at startup.
- `HEAD` ignores `Range`. Use `GET` to test a byte range. Multiple ranges on a compressed response return the whole file.

## Check

- `static-server check --manifest static-server.yaml --deny-source-maps <folder>` passes.
- Run browser tests against the built site on static-server.
