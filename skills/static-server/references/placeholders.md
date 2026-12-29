# Placeholders and the public address

Build the site once. The build writes placeholders, and the server replaces them in memory at start.

## Forms

| Placeholder | Becomes |
|---|---|
| `/__ss_base__` | The base path, empty at the root of a host |
| `https://__ss_origin__.invalid` | The origin of the site |
| `https://__ss_<name>__.invalid` | The value of the variable `<name>` |

- Set the base URL of the build tool to `/__ss_base__/`. Nuxt: `NUXT_APP_BASE_URL`.
- Write the full address of the site, such as in canonical links and sitemaps, as `https://__ss_origin__.invalid/__ss_base__`.
- Declare each `<name>` under `variables`. `origin` and `base` are built in: never declare them.
- List a file in the root of the site under `origin_with_base` when a tool writes the origin into it without the base path, such as `llms.txt`. If the origin already has `/__ss_base__` after it, the server includes the base path only once.
- For a derived value with `as: url`, the server appends the suffix to the path before the query.

## Public address

- The operator sets `STATIC_SERVER_PUBLIC_URL` to the address with its base path, such as `https://example.com/docs`, without query or fragment. It fills the origin and the base path.
- Always set it in a deployment. The default is `http://localhost:<port>`, and canonical links then point there.
- The proxy passes the full path and does not strip the base path.

## Where a placeholder may stand

- Only in `.html`, `.js`, `.mjs`, `.css`, `.json`, `.map`, `.xml`, `.txt`, `.md`, `.webmanifest` and `.svg` files. In any other file it stops the start.
- In an HTML tag only inside a quoted attribute value.

## Empty values

- A variable without a value and without a default is empty. Set `required: true` when the site cannot work without it.
- The server removes an HTML element with an attribute that holds an empty placeholder, with its content, and a line of a `.txt` or `.md` file that holds one. Elsewhere the placeholder becomes an empty string.
- Put `data-ss-any` on an element that must go when all its links are gone. It lists the full placeholders, separated by spaces, not the names. The element stays while one of them has a value:

  ```html
  <nav data-ss-any="https://__ss_imprint_url__.invalid https://__ss_privacy_url__.invalid">
  ```

- Write the end tag of every element that can be removed.

## Pages that hydrate

- In Vue and Nuxt, render an element that the server can remove with `v-for` over a list that holds the address, or nothing when it is empty. Never use `v-if`:

  ```vue
  <li v-for="href in address ? [address] : []" :key="href" :data-ss-any="href">
    <a :href="href">Imprint</a>
  </li>
  ```

- The reason: the server removes the element and keeps comments. An empty `v-for` expects its two comments, and they are there. An empty `v-if` expects a comment that the build never wrote, so Vue reports a mismatch and deletes the next element.
- Put the `v-for` on the outermost element that the server removes, also on a wrapper with `data-ss-any`.
- `data-allow-mismatch` hides the message and not the damage.
- Test it: a browser test loads the built site on static-server with every address empty, waits until the page has hydrated, and fails on a console error or a page error.

## One build.env

- Keep the environment of the build in `build/<image>/build.env`:

  ```sh
  SITE_URL=https://__ss_origin__.invalid/__ss_base__
  IMPRINT_URL=https://__ss_imprint_url__.invalid
  NUXT_APP_BASE_URL=/__ss_base__/
  ```

- The task that builds the site and the `Containerfile` both read this file. Neither repeats a value.
- Write plain `KEY=value` lines without quotes, spaces or expansion, so that a shell and a simple parser read the same.
- In the `Containerfile`, load it in the `RUN` of the build: `set -a; . /tmp/build.env; set +a`.
