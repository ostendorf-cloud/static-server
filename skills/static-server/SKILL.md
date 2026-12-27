---
name: static-server
description: "Rules for serving a static site or a single page app with static-server: image, manifest, placeholders, runtime settings, compressed files, browser tests. Use when writing its Containerfile, static-server.yaml or the build of the site."
license: Apache-2.0
---

# static-server

## Image

- `FROM` the `static-server` image, pinned by release version and digest. No own file server.
- Copy the built files to `/public` and the manifest to `/static-server.yaml`.
- End the build with `RUN ["/static-server", "check"]`. The image has no shell, so keep the array form.

## Manifest

- A single page app sets `mode: spa`. A site of real pages keeps the default `site`.
- `cache.immutable` lists only folders whose files have a content hash in their name, such as `assets/`. For Nuxt: `immutable: [_nuxt/]` and `revalidate: [_nuxt/builds/]`.
- Each address the app calls is a variable of type `url` and is in `csp.connect` as `${name}`.

## Runtime settings

- Declare each setting under `variables`. The operator sets it as `STATIC_SERVER_VAR_<NAME>`.
- Set `runtime_config.path: /config.json` and list the settings in `runtime_config.variables`. Neither has a default.
- A variable that is not set is missing in the file. The app validates what it loads.
- The app loads `config.json` relative to its base path, before it starts.
- Set the memory limit to 2 × `bytes` of the log line `site loaded` + 32 MiB.

## Placeholders

- A prerendered page gets each address and the base path at start: the build writes placeholders. Read [references/placeholders.md](references/placeholders.md) first.
- The operator sets `STATIC_SERVER_PUBLIC_URL` to the public address with its base path.

## Compressed files

- The server compresses nothing per request. The build writes `.br`, `.zst` or `.gz` files next to the text files. For Nuxt: `nitro.compressPublicAssets: true`.
- Write the copies again after every change of a file. `check` fails on a copy that differs from its file.

## Check

- `static-server check --manifest static-server.yaml --deny-source-maps <folder>` passes.
- Browser tests run against the built site on static-server, not against the dev server.
