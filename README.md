<div align="center">

<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/wordmark-dark.svg">
    <img src=".github/assets/wordmark.svg" alt="static-server" height="48">
  </picture>
</h1>

**A small, hardened server for static sites and single page apps, built to be the base of your site images**

[![License](https://img.shields.io/badge/license-Apache--2.0-00656e?style=flat-square&labelColor=24292f)](LICENSE)
[![CI](https://img.shields.io/github/actions/workflow/status/ostendorf-cloud/static-server/check.yaml?label=CI&style=flat-square&labelColor=24292f)](https://github.com/ostendorf-cloud/static-server/actions/workflows/check.yaml)
[![Scorecard](https://img.shields.io/ossf-scorecard/github.com/ostendorf-cloud/static-server?label=scorecard&style=flat-square&labelColor=24292f&color=00656e)](https://scorecard.dev/viewer/?uri=github.com/ostendorf-cloud/static-server)

**[📚 Documentation](docs/index.md)** · **[🤝 Contributing](CONTRIBUTING.md)** · **[🔒 Security](SECURITY.md)**

</div>

---

## ✨ What it is

static-server is a container image that serves the built files of a website or a single page app. Your site image starts `FROM` it, copies your files and runs as it is.

## 💡 Why use it

- **One image for every environment.** You build the site once with placeholders. At start, the server writes the base path, the public URL and your own values into the files, in memory. The same image runs on its own host and below a path.
- **A strict content security policy, without work.** The server hashes every inline script and style after it has written the values, so the policy never needs `unsafe-inline` or `unsafe-eval`.
- **A broken site fails the build.** `static-server check` runs in your image build and fails on a bad manifest or a placeholder that is left. The server itself refuses to start in the same cases.
- **Little to attack.** The image is built from `scratch`, holds one binary, has no shell and runs as a non-root user. It works with a read-only file system, no capabilities and no network. It makes no outbound call.
- **Limits for slow and abusive clients.** Headers, connections, idle time and the time of a response are limited. Only `GET` and `HEAD` work.
- **Ready for operations.** It has a health check command, Prometheus metrics on a port of their own, and optional TLS 1.3 that reloads a renewed certificate without a restart.

Caddy and nginx are general-purpose web servers that you configure yourself. They are the better choice when you need a reverse proxy, dynamic back ends, redirects and rewrites, automatic certificates or compression on the fly. static-server does none of these, on purpose. If your site is a folder of files and you want it served safely with values set at start, it does that one job with nothing to configure. The [documentation](docs/01.getting-started/1.what-is-static-server.md) compares it with other static servers.

## 📋 What you need

- A built static site, as a folder of files.
- A container engine such as Podman or Docker, or a Kubernetes cluster to run the image.

## 🚀 Quick start

Put your built site in `public/`. Write a link as `https://__ss_docs_url__.invalid` and a path below the site as `/__ss_base__/`. Describe the value in `static-server.yaml`:

```yaml
variables:
  docs_url: {type: url}
```

Start a `Containerfile` from the image and let the build check the site:

```dockerfile
FROM ghcr.io/ostendorf-cloud/static-server:0.1.0
COPY public /public
COPY static-server.yaml /static-server.yaml
RUN ["/static-server", "check"]
```

Build it, run it hardened with two values set, and open <http://127.0.0.1:3000/app/>:

```sh
podman build --tag my-site .
podman run --rm --read-only --cap-drop=ALL --publish 127.0.0.1:3000:3000 \
  --env STATIC_SERVER_PUBLIC_URL=https://example.com/app \
  --env STATIC_SERVER_VAR_DOCS_URL=https://example.com/docs my-site
```

The site answers below `/app` and its links carry the values. Pin a version and a digest for production. The [first site guide](docs/01.getting-started/2.first-site.md) goes on from here.

## 🛠️ Development

To build the server and run the checks, see [CONTRIBUTING](CONTRIBUTING.md).

## 📄 License

[Apache License 2.0](LICENSE).
