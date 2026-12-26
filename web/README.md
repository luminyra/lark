# lark console

The web console of [lark](../README.md#the-console): a single-page application that calls lark's `lark.admin.v1.AdminService` as an operator who signed in at [ward](https://github.com/luminyra/ward). It is a static site, built and deployed apart from lark.

It is for the people who look after a community, one app at a time: a queue of the reports that wait, those that wait longest first, and what was decided about the settled ones; the app's groups, with their settings and members; what lark knows of one user; how many messages are sent each day; the audit log; and [the app's settings](../README.md#apps). An administrator also opens reported messages and settles reports, silences and removes members, and silences and disbands groups. Somebody with the role for settings adds, turns off and deletes apps, and changes their rules, word list, push services, key at ward and the keys of their backends. Neither role includes the other, and everyone reads all but reported messages.

## Build

Node 24 and pnpm, which `package.json` pins:

```sh
pnpm install --frozen-lockfile
pnpm build          # dist/
pnpm lint && pnpm types:check && pnpm test
```

For live reloading against a running lark, `LARK_SERVER=http://127.0.0.1:8080 pnpm dev` serves the console and proxies `/v1/admin/` to lark. It needs a `public/config.json`, which git ignores, with `"server": "/"`, and the dev server's address registered as [below](#configure).

## Code

The console has the [console look](https://github.com/luminyra/theme#console-look). Its shell, tables, forms, dialogs, charts and signing in at ward are [@luminyra/console](https://github.com/luminyra/theme/tree/main/console), which Luminyra's consoles share: a change to one is made there, and `package.json` names the commit it comes from. `src/features` holds a folder per page, `src/components` the parts pages share, and `src/lib` the API client, the queries and the logic that `pnpm test` covers. Text is in `src/locales/en.json` and `zh.json`.

`pnpm look` serves the console over made-up data, and lets everyone in; no lark or ward has to run. What is changed there, such as a report that is settled, holds until it stops, and the cookie `look` shows other states (`look/mock.ts`). `pnpm test:browser` builds that and opens every page and its states, in both languages and schemes and at three widths, under the policy of `deploy/nginx.conf.template`, checks them with axe and by the keyboard, settles reports, changes groups and settings, and looks at what is sent; run `pnpm exec playwright install chromium` once before.

- **What people wrote stays private.** The console never offers to read a conversation, and says so where somebody may look for it. The messages of a report are asked for only by the button that says that opening them is recorded. They are kept by the open page alone, neither in the cache nor in its address, and are gone when it is left. Of direct conversations it shows how many a user has.
- **What will happen is said before it does**, and every change to groups, members and reports asks for a reason. Of the settings, only what shuts people out, deletes something or cannot be taken back is asked about first. When another operator was faster, or lark did not answer, the page is read again and shows what is there.
- **A save of settings sends all of them**, with the revision that is shown, as lark turns off what is left out: what the console does not know goes back as it came (`src/lib/rules.ts`, `src/lib/push-form.ts`). While something typed is not saved, the page keeps to what it showed (`src/hooks/use-shown.ts`), so that lark refuses the save when somebody else was faster, and the operator chooses when to load the newest.
- **Secrets** go from their field to lark and are forgotten: they are in no address, storage, cache or toast. A new key of a backend is shown once.
- **The word list may have 1 MiB.** The browser keeps its text, and React only hears of it; the words are counted, and a wrong line is found, once the typing pauses (`src/lib/words.ts`).
- **IDs of conversations and reports have 19 digits**, more than a number of JavaScript holds. They are strings everywhere, in addresses too: `src/lib/search.ts` keeps the router from reading them as numbers.
- **Operators have no names** in lark, which knows their IDs at ward alone; the one who is signed in is "you".

## In bridge

[bridge](https://github.com/luminyra/bridge), the console of all services, shows these pages too. It installs this directory from git as `lark-console` and imports `lark-console/embed` (`src/embed.tsx`): the whole console without its frame, a card for its first page, and what lark knows of one user (`src/features/embed`). bridge signs the operator in and picks the app; one that lark does not serve can be added on the spot. For all apps at once the card asks for each by itself, and for ten at most, which it then says. [Embedding a console](https://github.com/luminyra/theme/blob/main/console/README.md#embedding-a-console) says how the two fit together. For pictures to show there, bridge's `Content-Security-Policy` needs the same origins as [this one's](#deploy): bridge's image takes them as `LARK_FILES` too.

## Configure

`config.json`, beside `index.html`, names ward, the console's app there and lark:

```json
{ "issuer": "https://auth.example.com", "client_id": "<the console's app>", "server": "https://lark.example.com" }
```

- `issuer` is ward's `issuer`, the same as lark's `auth.issuer`.
- `client_id` is the ID of the console's app in ward, the same as lark's `console.app`.
- `server` is where lark's `/v1/admin/` is reached: an address, whose lark lists the console's origin in `console.cors_origins`, or `/` for the console's own origin behind one reverse proxy that passes `/v1/admin/` on.
- `look_domain`, optional, is the domain in which the consoles [share the language, the scheme and the theme color](https://github.com/luminyra/theme/tree/main/console#one-look-in-all-of-a-deployments-consoles).

The app in ward is one of its own, with nobody but operators, and needs:

- the console's address, such as `https://chat-console.example.com/`, as a redirect URI and a post-logout redirect URI;
- the console's origin among its allowed origins, for the token endpoint;
- no sign-up, so that nobody makes themselves an account;
- users with the role `lark.admin`, who may open reported messages and act on reports, groups and members, `lark.settings`, who may change the settings of apps, or `lark.viewer`, who may only read.

The console is an OpenID Connect public client: the authorization code flow with PKCE, `state` and `nonce`. The tokens stay in the tab's sessionStorage. What an operator may do is decided by lark at every call; the console only leaves out the buttons.

## Deploy

Upload `dist/` and a `config.json` to any static host or CDN, or run the nginx image:

```sh
docker build -t lark-console .
docker run -p 8080:80 -e WARD_ISSUER=https://auth.example.com -e LARK_CONSOLE_APP=<the console's app> \
  -e LARK_SERVER=https://lark.example.com \
  -e LARK_FILES=https://chat-files.s3.eu-central-1.amazonaws.com lark-console
```

| Variable | Meaning |
| --- | --- |
| `WARD_ISSUER`, `LARK_CONSOLE_APP`, `LARK_SERVER` | required: `issuer`, `client_id` and `server` |
| `LARK_FILES` | the origins that attachments are downloaded from, with spaces between them: that of `storage.endpoint`, or of AWS S3 in the region without one, with the bucket's name before the host unless `storage.path_style` is on. Without it, the pictures of reported messages open in a new tab only |
| `LOOK_DOMAIN` | `look_domain` |

On another host, set the headers yourself:

- `Content-Security-Policy: default-src 'self'; img-src 'self' data: https://images.luminyra.dev https://auth.example.com https://chat-files.s3.eu-central-1.amazonaws.com; style-src 'self'; script-src 'self'; connect-src 'self' https://auth.example.com https://lark.example.com; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`, with ward's origin and those of `LARK_FILES` in `img-src`, and ward's and lark's in `connect-src`;
- `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff` and `X-Frame-Options: DENY`;
- `Cache-Control: no-cache` for `index.html`, `no-store` for `config.json`, and a long immutable lifetime for `assets/`, whose names carry their content hash.

Serve it over HTTPS: the access token travels in every request's `Authorization` header, and browsers offer the cryptography that signing in needs to secure origins alone.
