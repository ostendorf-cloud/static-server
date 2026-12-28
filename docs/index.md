---
title: Static Server
description: A small, hardened server for static sites and single page apps, built to be the base image of your site images.
icon: lucide:server
---

Static Server serves the files of a site from a container. It runs from `scratch` as a non-root user, needs no writable file system and makes no outbound call.

You build a site once. At start the server writes your addresses, your base path and your links into the files, so one image runs on its own host or below a path. See [what Static Server is](/getting-started/what-is-static-server).
