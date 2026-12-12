# Telegram Mini App Setup

Big 2 Online runs in standalone web mode (the browser app without Telegram integration) when no Telegram environment variables exist. Set all three Telegram variables together to enable Telegram bot configuration.

## Environment Variables

The Go backend reads four optional variables from the process environment. The server does not load `.env` files automatically.

| Variable                  | Visibility | Format Rules                                                                                               |
| ------------------------- | ---------- | ---------------------------------------------------------------------------------------------------------- |
| `TELEGRAM_BOT_TOKEN`      | Secret     | `<bot_id>:<secret>` from `@BotFather`, positive ASCII digits, a colon, and `[A-Za-z0-9_-]+`, no whitespace |
| `TELEGRAM_BOT_USERNAME`   | Public     | 5 to 32 characters, starts with `[A-Za-z]`, uses `[A-Za-z0-9_]`, no leading `@`, no `__`, ends with `bot`  |
| `TELEGRAM_APP_SHORT_NAME` | Public     | 3 to 30 characters, uses `[A-Za-z0-9_]`, no whitespace                                                     |
| `TELEGRAM_WEBHOOK_SECRET` | Secret     | Optional even when Telegram is active, 1 to 256 characters using `[A-Za-z0-9_-]`, no whitespace            |

If you set one or two of the first three variables, or if you set `TELEGRAM_WEBHOOK_SECRET` without all three core Telegram variables, the backend stops with exit code 1 before it listens. Startup errors and JSON logs never print `TELEGRAM_BOT_TOKEN` or `TELEGRAM_WEBHOOK_SECRET`.

The backend serves public Telegram identifiers at `GET /config` (reached at `GET /api/config`) with `Cache-Control: no-store`. When Telegram is disabled, the response is `{"telegram":null}`. When Telegram is enabled, the response contains only `bot_username` and `app_short_name`.

## Create the Bot and Mini App in @BotFather

1. Open `@BotFather` in Telegram and send `/newbot`.
2. Enter a display name for your bot.
3. Enter a username that ends with `bot` (for example, `Big2TableBot`).
4. Copy the bot token and store it in a password manager. Do not commit the token to git.
5. Send `/newapp` to `@BotFather` and select your new bot.
6. Set the Web App URL to `https://big-2.finnthepanther.com`.
7. Choose a short name (for example, `big2`). Telegram uses this value in Direct Link URLs (a `https://t.me/<bot>/<app>?startapp=<CODE>` launch link).

## Enable Inline Mode in @BotFather

Inline Mode lets players type `@<bot_username>` in any chat to share a table card without adding the bot to the group.

1. Send `/setinline` to `@BotFather` and select your bot.
2. Enter a short inline placeholder prompt (for example, `Start or share a Big 2 table`).
3. For live invite cards, send `/setinlinefeedback` to `@BotFather`. Select the same bot and choose `100%`.

## Configure Production Secrets on Cloudflare

Cloudflare Containers do not inherit Worker secrets automatically. `deploy/src/index.ts` forwards `TELEGRAM_BOT_TOKEN`, `TELEGRAM_BOT_USERNAME`, `TELEGRAM_APP_SHORT_NAME`, and `TELEGRAM_WEBHOOK_SECRET` into the container only when they are non-empty. The Worker also checks `X-Telegram-Bot-Api-Secret-Token` on `POST /api/telegram/webhook` before waking the container.

Follow these steps back-to-back during a quiet window. `wrangler secret put` updates the live Worker immediately, before `deploy/wrangler.jsonc` has the public variables. If the container restarts between step 2 and step 5, startup fails until `make deploy` finishes.

1. Make sure that Wrangler is logged in from the repository root with `pnpm --dir deploy exec wrangler login`.
2. Store the bot token as a Wrangler secret (an encrypted Cloudflare Worker variable):

```sh
pnpm --dir deploy exec wrangler secret put TELEGRAM_BOT_TOKEN
```

3. Generate a random webhook secret (`[A-Za-z0-9_-]`, up to 256 characters) and store it as a Wrangler secret:

```sh
openssl rand -hex 32
pnpm --dir deploy exec wrangler secret put TELEGRAM_WEBHOOK_SECRET
```

4. Make sure that Cloudflare saved the secrets:

```sh
pnpm --dir deploy exec wrangler secret list
```

5. Add `TELEGRAM_BOT_USERNAME` and `TELEGRAM_APP_SHORT_NAME` to the `vars` object in `deploy/wrangler.jsonc`. Do not add `TELEGRAM_BOT_TOKEN` or `TELEGRAM_WEBHOOK_SECRET` to `deploy/wrangler.jsonc`.
6. Deploy from the repository root:

```sh
pnpm install --frozen-lockfile && make deploy
```

7. Request `https://big-2.finnthepanther.com/api/config` and make sure that the JSON response contains your `bot_username` and `app_short_name`.

If you want to return production to standalone web mode, remove `TELEGRAM_BOT_USERNAME` and `TELEGRAM_APP_SHORT_NAME` from `deploy/wrangler.jsonc`, run `make deploy`, and then delete both secrets immediately with `pnpm --dir deploy exec wrangler secret delete TELEGRAM_BOT_TOKEN` and `pnpm --dir deploy exec wrangler secret delete TELEGRAM_WEBHOOK_SECRET`. Run those commands back-to-back because a container restart between them sees only a secret and fails startup.

## Register the Telegram Webhook

After `TELEGRAM_WEBHOOK_SECRET` is active in production, register the webhook (an HTTPS callback URL that Telegram posts bot updates to) with the Telegram Bot API. Export `TELEGRAM_BOT_TOKEN` and `TELEGRAM_WEBHOOK_SECRET` in your shell first so the secrets stay out of command history templates.

1. Call `setWebhook` with `message`, `inline_query`, and `chosen_inline_result` in `allowed_updates`.

```sh
curl -sS -X POST "https://api.telegram.org/bot${TELEGRAM_BOT_TOKEN}/setWebhook" \
  -H "Content-Type: application/json" \
  -d "{\"url\":\"https://big-2.finnthepanther.com/api/telegram/webhook\",\"secret_token\":\"${TELEGRAM_WEBHOOK_SECRET}\",\"allowed_updates\":[\"message\",\"inline_query\",\"chosen_inline_result\"]}"
```

2. Call `getWebhookInfo` and make sure that `url` matches your endpoint and `last_error_message` is empty:

```sh
curl -sS "https://api.telegram.org/bot${TELEGRAM_BOT_TOKEN}/getWebhookInfo"
```

3. If you need to disable or roll back webhook delivery, call `deleteWebhook`:

```sh
curl -sS -X POST "https://api.telegram.org/bot${TELEGRAM_BOT_TOKEN}/deleteWebhook"
```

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
3. In a second terminal at the repository root, start the Go backend with your development bot variables, `TELEGRAM_WEBHOOK_SECRET`, and `WS_ALLOWED_ORIGINS`:

```sh
WS_ALLOWED_ORIGINS=https://<tunnel-host> \
TELEGRAM_BOT_TOKEN=<dev-token> \
TELEGRAM_BOT_USERNAME=<dev-bot-username> \
TELEGRAM_APP_SHORT_NAME=<dev-short-name> \
TELEGRAM_WEBHOOK_SECRET=<dev-webhook-secret> \
make backend-dev
```

4. In a third terminal at the repository root, start Vite with `make frontend-dev`. Vite proxies `/api/telegram/webhook` to `http://127.0.0.1:8080/telegram/webhook`.
5. Request `http://127.0.0.1:5173/api/config` and make sure that the backend returns your development bot identifiers.
6. Record the development bot's current Mini App URL, inline mode, and feedback settings. Use a dedicated bot without an existing webhook.
7. In `@BotFather`, set its Mini App URL to `https://<tunnel-host>`. Enable `/setinline` and set `/setinlinefeedback` to `100%`.
8. In a separate shell, export the development bot's `TELEGRAM_BOT_TOKEN` and the same `TELEGRAM_WEBHOOK_SECRET` as the local backend.
9. Set `TUNNEL_ORIGIN` to the HTTPS origin from step 2 without a trailing slash. Register the development webhook.

```sh
curl -sS -X POST "https://api.telegram.org/bot${TELEGRAM_BOT_TOKEN}/setWebhook" \
  -H "Content-Type: application/json" \
  -d "{\"url\":\"${TUNNEL_ORIGIN}/api/telegram/webhook\",\"secret_token\":\"${TELEGRAM_WEBHOOK_SECRET}\",\"allowed_updates\":[\"message\",\"inline_query\",\"chosen_inline_result\"]}"
curl -sS "https://api.telegram.org/bot${TELEGRAM_BOT_TOKEN}/getWebhookInfo"
```

10. Make sure that the webhook URL matches the tunnel and Telegram lists all three update types.
11. Test `/start` in a private chat. Run the card tests below before stopping the tunnel.

## Test live invite cards

Use a private test group and a direct chat with consenting testers. Cards show display names for web and Telegram players.

| Sharing path                                         | Direct chat   | Test group    |
| ---------------------------------------------------- | ------------- | ------------- |
| Mini App lobby, `Invite friends` with native sharing | Record result | Record result |
| `@<dev-bot-username>` inline result                  | Record result | Record result |

1. Post all four cards for the same open lobby. Exclude plain link fallbacks from the native sharing test.
2. For each card, look for the player names on the original message. This first edit shows that the bot linked the card.
3. Add players or bots. At four seats, make sure that the button changes to `Rejoin Table`.
4. Start the game and look for `Game in progress`. Finish the game and record the winner and `Play Again / Rejoin` button.
5. Let the finished room expire with all players disconnected. Allow 15 minutes plus one minute for the next cleanup sweep.
6. Make sure that each linked card shows `This table has ended.` without a button.
7. Record the client, sharing path, chat type, and each observed transition. If feedback lacks an editable message ID, record the static card limitation. If the cause is unknown, record the missing edit without assuming why it failed.

Only the eight most recent distinct cards per room receive updates. A backend restart discards all links. Live updates require Telegram to deliver `chosen_inline_result` with an `inline_message_id`.

## Clean up the development bot

1. In the development shell, make sure that `TELEGRAM_BOT_TOKEN` still identifies the development bot. Remove its webhook.

```sh
curl -sS -X POST "https://api.telegram.org/bot${TELEGRAM_BOT_TOKEN}/deleteWebhook"
```

2. Restore the development bot's previous URL, inline mode, and feedback settings in `@BotFather`.
3. Stop the tunnel, Vite, and backend processes you started. Close the development shell.
