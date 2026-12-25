# bell console

The web console of [bell](../README.md): a single-page application that calls bell's admin API as an operator who signed in at [ward](https://github.com/luminyra/ward). It is a static site, built and deployed apart from bell.

It shows what each app sent, what failed and why, sends failed deliveries again, and edits, previews, tests and publishes the templates that an app keeps in bell's database. [The console](../README.md#the-console) says what each page does, who may do what, and what is masked.

## Build

Node.js 24 and pnpm 12:

```sh
pnpm install --frozen-lockfile
pnpm build          # dist/
pnpm lint && pnpm types:check && pnpm test
```

For live reloading against a running bell, `BELL_SERVER=http://127.0.0.1:8080 pnpm dev` serves the console and proxies `/v1/` to bell. It needs a `public/config.json`, which git ignores, with `"server": "/"`, and the dev server's address registered as [below](#configure).

## Code

The console has the [look](https://github.com/luminyra/theme#console-look) of [ward's](https://github.com/luminyra/ward/tree/main/web), from `console.css` of [@luminyra/theme](https://github.com/luminyra/theme). Its shell, tables, forms, dialogs and overview parts, and signing in at ward, are [@luminyra/console](https://github.com/luminyra/theme/tree/main/console), which Luminyra's consoles share. Those parts are not in this repository: a change to one is made there, and `package.json` names the commit it comes from. `src/components` holds what only this console has. They are [shadcn/ui](https://ui.shadcn.com) on [Base UI](https://base-ui.com) in a [TailAdmin](https://tailadmin.com)-like layout, pink as the brand color (others can be picked), [TanStack](https://tanstack.com) Router, Query and Table, [react-hook-form](https://react-hook-form.com) with [zod](https://zod.dev), [Recharts](https://recharts.org), [i18next](https://www.i18next.com) and [Motion](https://motion.dev). Text is in `src/locales/en.json` and `zh.json`, set in IBM Plex Sans, bundled from [Fontsource](https://fontsource.org).

`pnpm look` serves the console over made-up data, and lets everyone in; no bell or ward has to run. `pnpm test:browser` builds that and opens every page and its states, in both languages and schemes and at three widths, under the policy of `deploy/nginx.conf.template`, and checks them with axe and by the keyboard; run `pnpm exec playwright install chromium` once before.

`src/features` holds a folder per page, `src/components` the parts pages share, and `src/lib` the API client, signing in, the queries and the logic that `pnpm test` covers.

## In bridge

[bridge](https://github.com/luminyra/bridge), the console of all services, shows these pages too. It installs this directory from git as `bell-console` and imports `bell-console/embed` (`src/embed.tsx`): the whole console without its frame, a card for its first page, and what bell sent one user last and what they chose (`src/features/embed`). bridge signs the operator in and picks the app. [Embedding a console](https://github.com/luminyra/theme/blob/main/console/README.md#embedding-a-console) says how the two fit together. `src/app.tsx` and `src/main.tsx` are of the console that stands alone. An app that bell does not serve yet is added where bridge says so, or on the overview, as the switcher that has it is not there.

## Configure

`config.json`, beside `index.html`, names ward, the console's app and bell:

```json
{ "issuer": "https://auth.example.com", "client_id": "01J9ZQ4M3V6B7N8P9R0S1T2U3W", "server": "https://bell.example.com" }
```

- `issuer` is ward's `issuer`, where operators sign in.
- `client_id` is the ID of the console's app in ward, the same as bell's `console.app`.
- `server` is where bell's API is: an address, whose bell lists the console's origin in `console.cors_origins`, or `/` for the console's own origin behind one reverse proxy.
- `look_domain`, optional, is the domain above ward and the consoles of a deployment, such as `example.com`, and the same in all of them and in ward's configuration. What is picked in one console, the language, the theme color and the light or dark scheme, and the language or the scheme picked on ward's login page, are then [those of all](https://github.com/luminyra/theme/tree/main/console#one-look-in-all-of-a-deployments-consoles). Without it each console keeps its own.

The app in ward is a public client, without a secret. It needs:

- the console's address, such as `https://bell-console.example.com/`, as a redirect URI and a post-logout redirect URI;
- the console's origin among its allowed origins, since the browser asks ward for tokens;
- the roles that bell's `console.admin_roles` and `console.viewer_roles` name, by default `bell.admin` and `bell.viewer`, granted to the operators.

The console has no sign-in form: without a session it goes straight to ward's login page, and comes back to the page that was asked for. A page of its own shows only when that failed, or when the operator has no role. It uses the authorization code flow with PKCE (`S256`), `state` and `nonce` (`src/lib/ward.ts` sets it up; the flow is `lib/ward` and `lib/oidc` of `@luminyra/console`). The tokens stay in the tab's sessionStorage, the access token is renewed a minute before it expires, and signing out goes through ward's logout. A recipient that an operator searches for stays in memory, never in the address.

## Deploy

Upload `dist/` and a `config.json` to any static host or CDN, or run the nginx image:

```sh
docker build -t bell-console .
docker run -p 8080:80 \
  -e WARD_ISSUER=https://auth.example.com \
  -e BELL_CONSOLE_APP=01J9ZQ4M3V6B7N8P9R0S1T2U3W \
  -e BELL_SERVER=https://bell.example.com \
  bell-console
```

The image writes `config.json` from the three variables, all required, and the optional `LOOK_DOMAIN` at start and serves the console with the headers below. On another host, set them yourself:

- `Content-Security-Policy: default-src 'self'; img-src 'self' data: https://images.luminyra.dev https://auth.example.com; style-src 'self'; style-src-attr 'unsafe-inline'; script-src 'self'; connect-src 'self' https://auth.example.com https://bell.example.com; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`, with the origins of ward and bell in `connect-src`, and ward's in `img-src`, for the icons of apps. `style-src-attr` is for the preview of an email, whose frame inherits this policy;
- `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff` and `X-Frame-Options: DENY`;
- `Cache-Control: no-cache` for `index.html`, `no-store` for `config.json`, and a long immutable lifetime for `assets/`, whose names carry their content hash.

Serve it over HTTPS: the access token travels in every request's `Authorization` header.

## Limitations

- The preview of an email runs no script and loads nothing: images from elsewhere, `<style>` and `<link>` are left out, which the console says below it. A test shows the whole email.
- What bell finds wrong with a template or a value, and providers' errors, are explained in the language of the page, with the exact words in English beneath. The reasons in the audit log are as they were written.
- The flow and the reasons for failures on the overview are of the newest 500 notifications of the range at most, which the page says when there are more.
