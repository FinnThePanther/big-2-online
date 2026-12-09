# Telegram Mini App Setup

Big 2 Online runs in standalone web mode (the browser app without Telegram integration) when no Telegram environment variables exist. Set all three Telegram variables together to enable Telegram bot configuration.

## Environment Variables

The Go backend reads three optional variables from the process environment. The server does not load `.env` files automatically.

| Variable                  | Visibility | Format Rules                                                                                               |
| ------------------------- | ---------- | ---------------------------------------------------------------------------------------------------------- |
| `TELEGRAM_BOT_TOKEN`      | Secret     | `<bot_id>:<secret>` from `@BotFather`, positive ASCII digits, a colon, and `[A-Za-z0-9_-]+`, no whitespace |
| `TELEGRAM_BOT_USERNAME`   | Public     | 5 to 32 characters, starts with `[A-Za-z]`, uses `[A-Za-z0-9_]`, no leading `@`, no `__`, ends with `bot`  |
| `TELEGRAM_APP_SHORT_NAME` | Public     | 3 to 30 characters, uses `[A-Za-z0-9_]`, no whitespace                                                     |

If you set one or two variables, the backend stops with exit code 1 before it listens. Startup errors and JSON logs never print `TELEGRAM_BOT_TOKEN`.

The backend serves public Telegram identifiers at `GET /config` (reached at `GET /api/config`) with `Cache-Control: no-store`. When Telegram is disabled, the response is `{"telegram":null}`. When Telegram is enabled, the response contains only `bot_username` and `app_short_name`.

## Create the Bot and Mini App in @BotFather

1. Open `@BotFather` in Telegram and send `/newbot`.
2. Enter a display name for your bot.
3. Enter a username that ends with `bot` (for example, `Big2TableBot`).
4. Copy the bot token and store it in a password manager. Do not commit the token to git.
5. Send `/newapp` to `@BotFather` and select your new bot.
6. Set the Web App URL to `https://big-2.finnthepanther.com`.
7. Choose a short name (for example, `big2`). Telegram uses this value in Direct Link URLs (a `https://t.me/<bot>/<app>?startapp=<CODE>` launch link).

## Configure Production Secrets on Cloudflare

Cloudflare Containers do not inherit Worker secrets automatically. `deploy/src/index.ts` forwards `TELEGRAM_BOT_TOKEN`, `TELEGRAM_BOT_USERNAME`, and `TELEGRAM_APP_SHORT_NAME` into the container only when they are non-empty.

Follow these steps back-to-back during a quiet window. `wrangler secret put` updates the live Worker immediately, before `deploy/wrangler.jsonc` has the public variables. If the container restarts between step 2 and step 5, startup fails until `make deploy` finishes.

1. Make sure that Wrangler is logged in from the repository root with `pnpm --dir deploy exec wrangler login`.
2. Store the bot token as a Wrangler secret (an encrypted Cloudflare Worker variable):

```sh
pnpm --dir deploy exec wrangler secret put TELEGRAM_BOT_TOKEN
```

3. Make sure that Cloudflare saved the secret:

```sh
pnpm --dir deploy exec wrangler secret list
```

4. Add `TELEGRAM_BOT_USERNAME` and `TELEGRAM_APP_SHORT_NAME` to the `vars` object in `deploy/wrangler.jsonc`. Do not add `TELEGRAM_BOT_TOKEN` to `deploy/wrangler.jsonc`.
5. Deploy from the repository root:

```sh
pnpm install --frozen-lockfile && make deploy
```

6. Request `https://big-2.finnthepanther.com/api/config` and make sure that the JSON response contains your `bot_username` and `app_short_name`.

If you want to return production to standalone web mode, remove `TELEGRAM_BOT_USERNAME` and `TELEGRAM_APP_SHORT_NAME` from `deploy/wrangler.jsonc`, run `make deploy`, and then delete the secret immediately with `pnpm --dir deploy exec wrangler secret delete TELEGRAM_BOT_TOKEN`. Run those two commands back-to-back because a container restart between them sees only the secret and fails startup.

## Test Worker Forwarding Before Deploy

Before you deploy to Cloudflare, test the Worker and container locally with Docker running.

1. Create `deploy/.dev.vars` (ignored by git) with your test bot values:

```env
TELEGRAM_BOT_TOKEN=123456:your-dev-bot-token
TELEGRAM_BOT_USERNAME=YourDevBig2Bot
TELEGRAM_APP_SHORT_NAME=big2_dev
```

2. Run `pnpm --dir deploy exec wrangler dev` from the repository root.
3. Send a GET request to `/api/config` on the local Wrangler URL and make sure that the response returns your test `bot_username` and `app_short_name`.
4. Delete `deploy/.dev.vars` when you finish testing if you do not need it locally.

## Test Locally with Telegram and a Cloudflared Tunnel

Telegram Mini Apps require an HTTPS URL. Create a separate development bot in `@BotFather` so you do not alter the production bot URL.

1. Start an HTTPS tunnel to the local Vite dev server from a terminal. Pass `--http-host-header 127.0.0.1:5173` so Vite accepts the tunnel `Host` header while the browser keeps the tunnel `Origin` header:

```sh
cloudflared tunnel --url http://127.0.0.1:5173 --http-host-header 127.0.0.1:5173
```

2. Copy the printed `https://<tunnel-host>` origin.
3. In a second terminal at the repository root, start the Go backend with your development bot variables and `WS_ALLOWED_ORIGINS`:

```sh
WS_ALLOWED_ORIGINS=https://<tunnel-host> \
TELEGRAM_BOT_TOKEN=<dev-token> \
TELEGRAM_BOT_USERNAME=<dev-bot-username> \
TELEGRAM_APP_SHORT_NAME=<dev-short-name> \
make backend-dev
```

4. In a third terminal at the repository root, start Vite with `make frontend-dev`.
5. Request `http://127.0.0.1:5173/api/config` and make sure that the backend returns your development bot identifiers.
6. Set the Web App URL for your development bot in `@BotFather` to `https://<tunnel-host>` and open the Direct Link in Telegram.
