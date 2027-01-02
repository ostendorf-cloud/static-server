# Changelog

## [v0.5.1](https://github.com/ostendorf-cloud/static-server/compare/v0.5.0...v0.5.1) (2027-01-02)

### Bug Fixes

- accept letters of every language in text values ([#90](https://github.com/ostendorf-cloud/static-server/pull/90))
- **deps:** update ostendorf-cloud/ui to 0.21.0 ([#88](https://github.com/ostendorf-cloud/static-server/pull/88))

## [v0.5.0](https://github.com/ostendorf-cloud/static-server/compare/v0.4.2...v0.5.0) (2027-01-01)

### Features

- **server:** open a site in the language of the browser ([#75](https://github.com/ostendorf-cloud/static-server/pull/75))

### Bug Fixes

- **landing:** show the consumer dispute note in the imprint ([#87](https://github.com/ostendorf-cloud/static-server/pull/87))
- **deps:** update minor and patch updates ([#78](https://github.com/ostendorf-cloud/static-server/pull/78))
- **server:** correct generated URLs and HTTP responses ([#81](https://github.com/ostendorf-cloud/static-server/pull/81))
- use Static Server in product copy and check landing text ([#73](https://github.com/ostendorf-cloud/static-server/pull/73))

## [v0.4.2](https://github.com/ostendorf-cloud/static-server/compare/v0.4.1...v0.4.2) (2026-12-27)

### Performance

- **server:** hold each file once and free the memory of the start ([#68](https://github.com/ostendorf-cloud/static-server/pull/68))

## [v0.4.1](https://github.com/ostendorf-cloud/static-server/compare/v0.4.0...v0.4.1) (2026-12-26)

### Bug Fixes

- **landing:** raise ui to 0.5.2 without a provider in the hosting text ([#66](https://github.com/ostendorf-cloud/static-server/pull/66))

## [v0.4.0](https://github.com/ostendorf-cloud/static-server/compare/v0.3.1...v0.4.0) (2026-12-26)

### Features

- **landing:** add imprint and privacy page from the shared parts ([#65](https://github.com/ostendorf-cloud/static-server/pull/65))

### Bug Fixes

- **serve:** count the last entry of all X-Forwarded-For lines ([#64](https://github.com/ostendorf-cloud/static-server/pull/64))
- **docs:** correct forwarded headers, image size and full port ([#63](https://github.com/ostendorf-cloud/static-server/pull/63))
- **docs:** write the German texts again, from the facts ([#61](https://github.com/ostendorf-cloud/static-server/pull/61))

## [v0.3.1](https://github.com/ostendorf-cloud/static-server/compare/v0.3.0...v0.3.1) (2026-12-25)

### Bug Fixes

- **csp:** allow the inline styles of the whole site ([#59](https://github.com/ostendorf-cloud/static-server/pull/59))

## [v0.3.0](https://github.com/ostendorf-cloud/static-server/compare/v0.2.0...v0.3.0) (2026-12-25)

### Features

- **skill:** cover placeholders and the public address ([#49](https://github.com/ostendorf-cloud/static-server/pull/49))
- **release:** build the images per platform on native runners ([#47](https://github.com/ostendorf-cloud/static-server/pull/47))
- add the skill static-server, installable as a plugin ([#45](https://github.com/ostendorf-cloud/static-server/pull/45))
- **cache:** add cache.no_store prefixes and serve .vcf as text/vcard ([#44](https://github.com/ostendorf-cloud/static-server/pull/44))
- **chart:** install the chart into k3s and probe the NetworkPolicy ([#40](https://github.com/ostendorf-cloud/static-server/pull/40))

### Bug Fixes

- **csp:** skip links when reading the HTML documents ([#58](https://github.com/ostendorf-cloud/static-server/pull/58))
- **ci:** stop when the signature check cannot check the commits ([#57](https://github.com/ostendorf-cloud/static-server/pull/57))
- **serve:** match validators, lengths and headers to the bytes sent ([#56](https://github.com/ostendorf-cloud/static-server/pull/56))
- read links, limits and TLS as documented, follow a replaced site ([#55](https://github.com/ostendorf-cloud/static-server/pull/55))
- keep tests, release script and chart names from doing harm ([#54](https://github.com/ostendorf-cloud/static-server/pull/54))
- **watch:** give the watcher its own copy of the settings ([#53](https://github.com/ostendorf-cloud/static-server/pull/53))
- **landing:** hydrate without an error when an address is empty ([#51](https://github.com/ostendorf-cloud/static-server/pull/51))
- **release:** retry the first chart push and name the archive contents ([#43](https://github.com/ostendorf-cloud/static-server/pull/43))
- **watch:** pick up a change made before the first look ([#41](https://github.com/ostendorf-cloud/static-server/pull/41))

## [v0.2.0](https://github.com/ostendorf-cloud/static-server/compare/v0.1.1...v0.2.0) (2026-12-19)

### Features

- **cli:** accept --version ([#38](https://github.com/ostendorf-cloud/static-server/pull/38))
- **cli:** run as a Windows service ([#34](https://github.com/ostendorf-cloud/static-server/pull/34))
- **serve:** watch mode for local development ([#32](https://github.com/ostendorf-cloud/static-server/pull/32))
- **cli:** man page and shell completions ([#31](https://github.com/ostendorf-cloud/static-server/pull/31))
- **serve:** socket activation and a redirect listener ([#30](https://github.com/ostendorf-cloud/static-server/pull/30))
- **serve:** directory redirect, text log, zstd copies, health on stop ([#27](https://github.com/ostendorf-cloud/static-server/pull/27))
- **serve:** flags and a directory argument ([#16](https://github.com/ostendorf-cloud/static-server/pull/16))

### Bug Fixes

- **landing:** show the flag of the current language in the switch ([#39](https://github.com/ostendorf-cloud/static-server/pull/39))
- **release:** start the formula description without an article ([#37](https://github.com/ostendorf-cloud/static-server/pull/37))
- **serve:** check that a precompressed copy holds the bytes of its file ([#35](https://github.com/ostendorf-cloud/static-server/pull/35))
- **serve:** read every file once at start and serve from memory ([#33](https://github.com/ostendorf-cloud/static-server/pull/33))

## [v0.1.1](https://github.com/ostendorf-cloud/static-server/compare/v0.1.0...v0.1.1) (2026-12-19)

### Bug Fixes

- **serve:** keep the TLS key and certificate out of the served files ([#26](https://github.com/ostendorf-cloud/static-server/pull/26))
- **release:** build every run with the recipe of the workflow ([#25](https://github.com/ostendorf-cloud/static-server/pull/25))
- **release:** let a manual run build with the current recipe ([#24](https://github.com/ostendorf-cloud/static-server/pull/24))
- **release:** build the sites on the build platform ([#20](https://github.com/ostendorf-cloud/static-server/pull/20))

## v0.1.0 (2026-12-18)

### Features

- **landing:** new look, install switch and comparison ([#15](https://github.com/ostendorf-cloud/static-server/pull/15))
- **chart:** switch for the container hardening ([#1](https://github.com/ostendorf-cloud/static-server/pull/1))
- **chart:** deploy the landing page and the docs
- **landing:** add the landing page in English and German
- **docs:** serve the documentation as a site, in English and German
- **cli:** add the commands serve, check, healthcheck and version
- **tls:** serve TLS 1.3 with a certificate that reloads on change
- **serve:** serve a site read-only with the security headers
- **csp:** build a policy with the hashes of the inline code
- **substitute:** write the values of an operator into the site files
- **settings:** merge the manifest with the environment
- **manifest:** read the manifest of a site strictly
- **value:** check the values an operator sets by type

### Bug Fixes

- **chart:** let the image tag test set its own version ([#17](https://github.com/ostendorf-cloud/static-server/pull/17))
- **deps:** move zod to version 4 ([#9](https://github.com/ostendorf-cloud/static-server/pull/9))
- **docs:** no error from the robots module with a base path ([#6](https://github.com/ostendorf-cloud/static-server/pull/6))
- **ci:** first run on GitHub ([#2](https://github.com/ostendorf-cloud/static-server/pull/2))
- **chart:** reject every setting of the server and GODEBUG in extraEnv
- **serve:** count IPv6 per /64 and make room from slow responses
- **chart:** fix the hardening and the variables, close the metrics port
- **serve:** evict the longest idle connection and limit one address
- **serve:** 404 under immutable prefixes, exact header limit, no maps
- **landing:** wrap code blocks and drop default hosts of the owner
- **substitute:** refuse a file that forges the escape of a marker
- **serve:** resolve links at start and bound responses and connections
- **manifest:** refuse wildcards and loose booleans, add limits and HSTS
- **substitute:** scan every file, check quotes and removal extents
