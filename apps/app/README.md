# windkraft web app

A Nuxt 4 single-page app (`ssr: false`). It talks to the windkraft API and holds no server code.

## Quick start

```sh
mise install
task dev:web
```

`task dev:web` runs the app. Run it next to `task dev`, which starts the server.

Open the app at `http://localhost:3000`. It expects the API on `http://localhost:8080`. Use `localhost` for both: the session cookie belongs to the host of the API, and a browser does not send it from `127.0.0.1` to `localhost`.

## Runtime settings

The API address is not part of the build. At start the app loads `/config.json`:

```json
{
  "api_url": "https://api.example.com"
}
```

- `api_url` is the origin of the API, without a path. The app adds `/v1`.
- In development the file is `apps/app/public/config.json` and points at `http://localhost:8080`.
- In a deployment, replace `config.json` in the static files. The build does not need a rebuild.
- `docs_url` is optional. It is the address of the documentation site. static-server writes it from `STATIC_SERVER_VAR_DOCS_URL`. The runner box links to `<docs_url>/guides/run-a-runner`. Without it the link points at the guide in the documentation source on GitHub.
- The browser loads the file without a cache. A missing or invalid file shows an error page.
- The app and the API must end in the same registrable domain, for example `app.example.com` and
  `api.example.com`, because the session cookie is `SameSite=Lax`. The API must list the origin of
  the app in its allowed origins.

## Checks

`task check` runs every check. The web checks are `check:web-lint`, `check:web-format`,
`check:web-typecheck`, `check:web-test`, `check:web-e2e`, `check:web-build`, `check:web-generate` and
`check:web-i18n`.

- `check:web-e2e` builds the app and runs the Playwright tests in `e2e/` against a small mock API
  (`e2e/mock-api.ts`). `install:web-browsers` installs the browser. The tests include an `axe` check.
- `task generate` writes the API types of `packages/api-client` from `api/openapi.yaml`.
- `task fmt` formats the code.
- `check:web-i18n` fails on a missing, unknown or unused message key and on fixed text in a template.
  A key built from a template literal such as ``t(`task.state.${state}`)`` marks every key with that
  prefix as used.

## UI library

The app extends the Nuxt layer of the shared UI library `@ostendorf-cloud/ui`. It comes from npmjs.com
at an exact version. The components are `Ui…` (from shadcn-vue) and `Custom…`.

- The brand is the token file `app/assets/css/app.css`. It overrides the tokens of the library. No component changes.
- Tailwind classes in the app are for layout and spacing.
- The mark of the product is a small rotor. It turns slowly next to a task or a session that runs.
- The key `C` opens "New task" from anywhere in the app.

## Terminal and web push

- The terminal of a run is read only. `@xterm/headless` parses the bytes, the app draws the lines itself. The DOM renderer of xterm.js writes an inline `<style>` element, which `style-src 'self'` forbids, so the app does not use it. Colors come from the `--terminal-*` tokens.
- The charts of the metrics of a runner are plain SVG (`RunnerMetricsChart.vue`). A chart library such as Unovis writes an inline `<style>` element at run time, which `style-src 'self'` forbids. `e2e/image-csp.ts` opens the charts under the policy of the image.
- A finished run is read from its recording until the offset reaches the header `X-Recording-Size`. A live run connects with a websocket from that offset and opens again after a drop.
- Web push is a setting in the account menu. The browser asks for the permission only after the click. `public/sw.js` is the service worker. Its texts per reason are in `public/push-texts.json`, which `task generate` writes from the locale files.
- A server without push keys shows "not configured" in the setting.

## Text and theme

- Every visible text is a message key in `i18n/locales/en-US.json` (source) and `de-DE.json`.
- A message key that a variable carries is declared with `messageKey('…')`, so that the check sees it.
- Colors are semantic variables, only in `app/assets/css/app.css`.
