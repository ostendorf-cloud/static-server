# static-server chart

Static Server serves its landing page and documentation.

The chart deploys the landing page and the documentation of Static Server. Each is an image that starts from the Static Server base image, so each runs read-only as user 65532 and needs no volume. Both are on by default and each can be turned off.

Neither routing resource is created by default. Turn on `ingressEnabled` or `httpRouteEnabled` and give each component a host, with a path when the sites share a host. The public address of each site is a setting of the running image, so one image runs in every layout.

```sh
helm install static-server oci://ghcr.io/ostendorf-cloud/charts/static-server \
  --version <version> --values values.yaml
```

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| docs.affinity | object | `{}` | Affinity. |
| docs.behindTlsProxy | bool | `false` | A proxy ends TLS in front of the server. The server then sends `Strict-Transport-Security`. |
| docs.defaultLanguage | string | `""` | Language key to use when no browser preference matches, for example en-US. |
| docs.enabled | bool | `true` | Deploy the documentation. |
| docs.extraEnv | list | `[]` | Extra environment variables of the container, as a list of Kubernetes `env` entries. A name that the chart sets itself, such as `STATIC_SERVER_PUBLIC_URL`, fails the install. The security context of the pod and of the container is fixed: read-only root file system, user 65532, no capabilities, no privilege escalation and seccomp `RuntimeDefault`. |
| docs.hardeningEnabled | bool | `true` | Container hardening: user 65532 that is not root, read-only root file system, no capabilities, no privilege escalation and seccomp `RuntimeDefault`. Turn it off only when your platform needs other settings, for example a user that it assigns. With it off the chart sets no security context of its own and `podSecurityContext` and `securityContext` apply. With it on they must be empty, and the schema rejects any other value. |
| docs.imageDigest | string | `""` | Image digest, for example `sha256:...`. It wins over the tag. |
| docs.imagePullPolicy | string | `"IfNotPresent"` | Image pull policy. |
| docs.imageRepository | string | `"ghcr.io/ostendorf-cloud/static-server-docs"` | Image repository. |
| docs.imageTag | string | `""` | Image tag. Empty means the `appVersion` of the chart. |
| docs.ingressAnnotations | object | `{}` | Extra annotations of the Ingress of this component. |
| docs.ingressHost | string | `""` | Host of the Ingress and the HTTPRoute. Empty means the component has no route. |
| docs.ingressPath | string | `""` | Path prefix of the component on its host. Empty means the root of the host. The path must also be the path in `publicUrl`. |
| docs.ingressTlsSecret | string | `""` | Name of the TLS Secret of the Ingress. A Secret of the type `kubernetes.io/tls`. |
| docs.languageStarts | object | `{}` | Map each language tag to a start path without the base path. Set defaultLanguage too. An empty map and an empty default turn off the redirect. |
| docs.logLevel | string | `"info"` | Log level: `debug`, `info`, `warn` or `error`. |
| docs.metricsEnabled | bool | `false` | Turn on the Prometheus endpoint of the server, with a Service of its own. The server binds the port to all addresses of the pod, because the Service reaches it through the pod address. It has no sign-in: with `networkPolicyEnabled` only the sources in `networkPolicyMetricsFrom` may reach it, and without a network policy keep the Service off the public network. |
| docs.nodeSelector | object | `{}` | Node selector. |
| docs.podAnnotations | object | `{}` | Annotations of the pod. |
| docs.podLabels | object | `{}` | Labels of the pod. |
| docs.podSecurityContext | object | `{}` | Security context of the pod. It applies only when `hardeningEnabled` is `false`. |
| docs.publicUrl | string | `""` | Public address of the site with its path, without a trailing slash, for example `https://example.com/docs`. Canonical links, the sitemap and `robots.txt` carry it. Empty builds it from `ingressHost`, `ingressPath` and `ingressTlsSecret`, and without a host the image keeps its default. |
| docs.replicaCount | int | `1` | Number of pods. |
| docs.resources | object | `{}` | Resources of the container. Empty means none are set. For example `{requests: {cpu: 10m, memory: 48Mi}, limits: {memory: 96Mi}}`. |
| docs.securityContext | object | `{}` | Security context of the container. It applies only when `hardeningEnabled` is `false`. |
| docs.tlsSecretName | string | `""` | Name of a TLS Secret that the pod mounts, so the server itself speaks TLS 1.3. Empty means plain HTTP, for a proxy in front. |
| docs.tlsServerName | string | `""` | Name in the certificate of `tlsSecretName`, for `helm test`. The test pod requests the Service by its own name and checks the certificate against this name. Empty means `ingressHost`, and without a host the name of the Service. |
| docs.tolerations | list | `[]` | Tolerations. |
| fullnameOverride | string | `""` | Override of the base name of the resources. |
| httpRouteEnabled | bool | `false` | Create HTTPRoutes of the Gateway API for the components that have a host. |
| httpRouteParentRefs | list | `[]` | Parent references of the HTTPRoutes, as a list of `{name, namespace, sectionName}`. |
| imagePullSecrets | list | `[]` | Secrets for pulling the images, as a list of `{name: secret}`. |
| imprintUrl | string | `""` | Address of the imprint. Both sites link it in their footer. The landing page has one at `<address of the landing page>/imprint`, for the `operator` below. Empty means no link. |
| ingressAnnotations | object | `{}` | Annotations of every Ingress. |
| ingressClassName | string | `""` | Ingress class name. Empty means the default class of the cluster. |
| ingressEnabled | bool | `false` | Create Ingresses for the components that have a host. |
| landing.affinity | object | `{}` | Affinity. |
| landing.behindTlsProxy | bool | `false` | A proxy ends TLS in front of the server. The server then sends `Strict-Transport-Security`. |
| landing.defaultLanguage | string | `""` | Language key to use when no browser preference matches, for example en-US. |
| landing.docsUrl | string | `""` | Address of the documentation, for those links. Empty means the address of the enabled `docs` component, and no link when that is off. |
| landing.enabled | bool | `true` | Deploy the landing page. |
| landing.extraEnv | list | `[]` | Extra environment variables of the container, as a list of Kubernetes `env` entries. A name that the chart sets itself, any `STATIC_SERVER_` name except `STATIC_SERVER_VAR_*`, and `GODEBUG` fail the install. Use the values of the chart for these settings. |
| landing.hardeningEnabled | bool | `true` | Container hardening: user 65532 that is not root, read-only root file system, no capabilities, no privilege escalation and seccomp `RuntimeDefault`. Turn it off only when your platform needs other settings, for example a user that it assigns. With it off the chart sets no security context of its own and `podSecurityContext` and `securityContext` apply. With it on they must be empty, and the schema rejects any other value. |
| landing.imageDigest | string | `""` | Image digest, for example `sha256:...`. It wins over the tag. |
| landing.imagePullPolicy | string | `"IfNotPresent"` | Image pull policy. |
| landing.imageRepository | string | `"ghcr.io/ostendorf-cloud/static-server-landing"` | Image repository. |
| landing.imageTag | string | `""` | Image tag. Empty means the `appVersion` of the chart. |
| landing.ingressAnnotations | object | `{}` | Extra annotations of the Ingress of this component. |
| landing.ingressHost | string | `""` | Host of the Ingress and the HTTPRoute. Empty means the component has no route. |
| landing.ingressPath | string | `""` | Path prefix of the component on its host. Empty means the root of the host. The path must also be the path in `publicUrl`. |
| landing.ingressTlsSecret | string | `""` | Name of the TLS Secret of the Ingress. A Secret of the type `kubernetes.io/tls`. |
| landing.languageStarts | object | `{}` | Map each language tag to a start path without the base path. Set defaultLanguage too. An empty map and an empty default turn off the redirect. |
| landing.logLevel | string | `"info"` | Log level: `debug`, `info`, `warn` or `error`. |
| landing.metricsEnabled | bool | `false` | Turn on the Prometheus endpoint of the server, with a Service of its own. The server binds the port to all addresses of the pod, because the Service reaches it through the pod address. It has no sign-in: with `networkPolicyEnabled` only the sources in `networkPolicyMetricsFrom` may reach it, and without a network policy keep the Service off the public network. |
| landing.nodeSelector | object | `{}` | Node selector. |
| landing.podAnnotations | object | `{}` | Annotations of the pod. |
| landing.podLabels | object | `{}` | Labels of the pod. |
| landing.podSecurityContext | object | `{}` | Security context of the pod. It applies only when `hardeningEnabled` is `false`. |
| landing.publicUrl | string | `""` | Public address of the site with its path, without a trailing slash, for example `https://example.com/docs`. Canonical links, the sitemap and `robots.txt` carry it. Empty builds it from `ingressHost`, `ingressPath` and `ingressTlsSecret`, and without a host the image keeps its default. |
| landing.replicaCount | int | `1` | Number of pods. |
| landing.repositoryUrl | string | `"https://github.com/ostendorf-cloud/static-server"` | Address of the source repository. Empty removes the link. |
| landing.resources | object | `{}` | Resources of the container. Empty means none are set. For example `{requests: {cpu: 10m, memory: 16Mi}, limits: {memory: 64Mi}}`. |
| landing.securityContext | object | `{}` | Security context of the container. It applies only when `hardeningEnabled` is `false`. |
| landing.showDocsLink | bool | `true` | Show the links to the documentation on the page. |
| landing.tlsSecretName | string | `""` | Name of a TLS Secret that the pod mounts, so the server itself speaks TLS 1.3. Empty means plain HTTP, for a proxy in front. |
| landing.tlsServerName | string | `""` | Name in the certificate of `tlsSecretName`, for `helm test`. The test pod requests the Service by its own name and checks the certificate against this name. Empty means `ingressHost`, and without a host the name of the Service. |
| landing.tolerations | list | `[]` | Tolerations. |
| nameOverride | string | `""` | Override of the chart name. |
| networkPolicyEnabled | bool | `false` | Create a NetworkPolicy for each component. |
| networkPolicyIngressFrom | list | `[]` | `from` entries for the site port. Empty allows every source. |
| networkPolicyMetricsFrom | list | `[]` | `from` entries for the metrics port. Empty creates no rule for the port, so no source may reach it. |
| operator.city | string | `""` | City. Needed for the text of the pages. |
| operator.contentResponsible | string | `""` | Person responsible for the content in the sense of Section 18(2) MStV, when it is not the operator. Optional: an empty value removes the line. |
| operator.country | string | `""` | Country. Optional: the German text shows none. |
| operator.dataProtection | string | `""` | Contact for questions about data protection, shown in the privacy policy. Optional: an empty value removes the line. |
| operator.email | string | `""` | Email address. The pages link it. Needed for the text of the pages. |
| operator.name | string | `""` | Name of the operator. Needed for the text of the pages. |
| operator.phone | string | `""` | Phone number. Optional: an empty value removes the line. |
| operator.postalCode | string | `""` | Postal code. Needed for the text of the pages. |
| operator.register | string | `""` | Register entry. Optional: an empty value removes the section. |
| operator.representative | string | `""` | Representative. Optional: an empty value removes the line. |
| operator.street | string | `""` | Street and number. Needed for the text of the pages. |
| operator.vatId | string | `""` | VAT identification number. Optional: an empty value removes the section. |
| privacyCloudflare | bool | `false` | Privacy page of the landing page: The host name goes through the proxy of Cloudflare, and Cloudflare connects to the server with TLS. |
| privacyHetznerHosting | bool | `false` | Privacy page of the landing page: Hosting on a rented server in the European Union. |
| privacyHetznerMail | bool | `false` | Privacy page of the landing page: You run your mail server on a server rented from Hetzner Online GmbH. |
| privacySelfHosting | bool | `false` | Privacy page of the landing page: Hosting on your own hardware in Germany. `privacyHetznerHosting` wins when both are on. |
| privacyUrl | string | `""` | Address of the privacy policy. Both sites link it in their footer. The landing page has one at `<address of the landing page>/privacy`. Empty means no link. |
| serviceType | string | `"ClusterIP"` | Type of the Services of the sites. |
| testImage.digest | string | `"sha256:7e4453d5b75226300a567e6b7b865d8c0da503d1550bbf5cd57849d69c8d9d4c"` | Digest of the test image. The default pins the tag. Renovate keeps all three values current. |
| testImage.repository | string | `"curlimages/curl"` | Repository of the image of `helm test`, a small image with `curl`. Each test pod requests the Service of its component with it. |
| testImage.tag | string | `"8.24.0"` | Tag of the test image. |
