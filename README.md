<div align="center">

<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/wordmark-dark.svg">
    <img src=".github/assets/wordmark.svg" alt="static-server" height="48">
  </picture>
</h1>

**A small, hardened server for static sites and single page apps, built to be the base of your site images**

[![Licence](https://img.shields.io/badge/licence-Apache--2.0-00656e?style=flat-square&labelColor=24292f)](LICENSE)
[![CI](https://img.shields.io/github/actions/workflow/status/ostendorf-cloud/static-server/check.yaml?label=CI&style=flat-square&labelColor=24292f)](https://github.com/ostendorf-cloud/static-server/actions/workflows/check.yaml)
[![OpenSSF Scorecard](https://img.shields.io/ossf-scorecard/github.com/ostendorf-cloud/static-server?label=OpenSSF%20Scorecard&style=flat-square&labelColor=24292f)](https://scorecard.dev/viewer/?uri=github.com/ostendorf-cloud/static-server)

**[📚 Documentation](docs/index.md)** · **[🤝 Contributing](CONTRIBUTING.md)** · **[🔒 Security](SECURITY.md)**

</div>

---

## ✨ What it is

static-server serves the files of a site from a container that runs from `scratch`, as a non-root user, with a read-only file system and no outbound call. You build a site once. At start the server writes your base path, your addresses and your links into the files, hashes the inline code for a strict content security policy and refuses to start when a placeholder is left.

## 🚧 Status

Early development. The server, the examples and the image checks work. The landing page, the documentation site and the Helm chart follow.

## 🚀 Quick start

You need [mise](https://mise.jdx.dev) and a container engine.

```sh
mise install
task image            # build the base image
task image:examples   # build a prerendered site and a single page app on it
task check            # every check, including a hardened run of both examples
```

A site image starts from the base image:

```dockerfile
FROM ghcr.io/ostendorf-cloud/static-server:1.0.0@sha256:<digest>
COPY public /public
COPY static-server.yaml /static-server.yaml
RUN ["/static-server", "check"]
```

The full guide is in [the documentation](docs/01.getting-started/2.first-site.md).

## 📄 Licence

[Apache License 2.0](LICENSE).
