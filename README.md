# Big 2 Online

Big 2 Online is a mobile-first Big 2 card game. This repository currently contains the shared foundation for the V0 app.

The frontend uses React, TypeScript, Vite, pnpm, and `vite-plugin-pwa`. The backend uses Go's standard HTTP library and holds process-local authoritative room and game state.

- `backend/` — Go HTTP service, health endpoint, and WebSocket transport
- `tests/` — tests, including backend tests in `tests/backend/`
- `frontend/` — installable web app
- `docs/rules.md` — canonical V0 game rules
- [V0 protocol](docs/protocol.md) — client/server wire contract and recovery semantics
- [Telegram setup](docs/telegram.md) — optional `@BotFather`, secret, and local tunnel configuration
- [UI design principles](docs/design/principles.md), [game feel](docs/design/game-feel.md), and [UI workflow](docs/design/workflow.md) — shared design rules and the required process for UI work

Install Go 1.27.1, Node 26, and pnpm 12.8.1. Then install frontend dependencies from the repository root:

```sh
pnpm install --frozen-lockfile
```

Run the two development servers in separate terminals:

```sh
make backend-dev
make frontend-dev
```

Open the URL printed by Vite. It proxies `/api` (health, registration, and WebSocket `/api/ws`) to the local Go server and preserves the browser Origin and public Host, which the Origin check requires. Keep port 8080 for the default Vite proxy.

The backend starts from `backend/cmd/server/` and needs no external services. `PORT` controls its listening port: unset or empty defaults to `8080`; otherwise use decimal digits representing a port from `1` through `65535`. Invalid configuration fails before listening and exits with code 1. Set it in the process environment, for example `PORT=8081 make backend-dev`. `backend/.env.example` documents these controls; `.env` files are not loaded automatically.

`WS_ALLOWED_ORIGINS` optionally supplies a comma-separated list of exact HTTP(S) browser origins, for example `https://game.example,http://localhost:5173`. Entries must contain only scheme, host, and optional port, without a trailing slash, path, userinfo, query, fragment, wildcard, or empty list entry. Invalid entries fail startup. The same policy applies to WebSocket upgrades and registration `POST` requests. By default, an Origin must have the same host and port as the request; WebSocket requests without Origin still require session authentication. Reverse proxies should preserve public Host and Origin or configure the exact public origin explicitly. Forwarded headers do not grant origin trust.

`GET /ws` accepts existing manager-issued sessions. The first application command must authenticate within five seconds; accepted authentication and `sync_state` send a private result followed by a full player-safe snapshot. Reconnect replaces the old socket (4001), preserves membership/game state, and recovers a fresh snapshot. Presence changes notify other active members. `POST /rooms`, `POST /rooms/join`, and `POST /rooms/practice` (a started game against three bots) register a player and return a session token; a join notifies connected members with `room_updated`. Authenticated `set_ready`, `set_rules`, `leave_room`, `start_game`, `play`, and `pass` execute through the authoritative manager with revision preconditions and private recipient state. Successful lobby departure revokes the membership and sends its result before close 1000. Terminal mutation outcomes are retained for the membership lifetime across reconnect/replacement. Identical retries return the original private result and a fresh snapshot without reapplying the mutation; changed content under the same UUID produces a private `command_id_conflict`. History is process-local, grows with distinct command IDs without a cap/TTL, and is released on departure or room removal. Rooms with no connected member are removed after 30 minutes in a lobby, 2 hours in a game, or 15 minutes after a finished game. See the [protocol support boundary](docs/protocol.md#current-runtime-support).

The PWA lets a player create a room, join by code or from a `/?room=CODE` share link, and restores the stored session at startup. It uses the browser client layer in `frontend/src/net/` and local session storage in `frontend/src/session/`. The client performs the authentication handshake, becomes ready only after the correlated accepted authenticate result and a state event, assigns outgoing command IDs, checks the outer shape of incoming frames, keeps revision-ordered room state, and classifies close codes. It never reconnects automatically. The client reports membership end through `onMembershipEnded` (an accepted `leave_room` or a server-initiated close 1000, not `client.close()`); the app then clears the stored session. Neither module clears the session by itself. The session store (`big2.session.v1` in `localStorage`) falls back to memory when storage is unavailable. An installed iOS home-screen app has storage separate from Safari, so a session saved in Safari is not visible to it. A failed restore keeps the session and offers manual Try again or Start over; automatic reconnect remains DEV-96.

`GET /health` returns HTTP 200 with JSON `{"status":"ok"}` whenever the HTTP service can respond. It performs no dependency checks. The service emits JSON logs to stderr at INFO and above, including the bound address, shutdown events, and error context on failures.

`TELEGRAM_BOT_TOKEN`, `TELEGRAM_BOT_USERNAME`, and `TELEGRAM_APP_SHORT_NAME` optionally configure Telegram Mini App support. Leave all three unset to run in standalone web mode. If you set one or two variables or pass malformed values, startup fails with exit code 1 without logging the bot token. `GET /config` (reached at `GET /api/config`) returns `{"telegram":null}` when disabled or `{"telegram":{"bot_username":"...","app_short_name":"..."}}` when enabled, with `Cache-Control: no-store`. See [Telegram setup](docs/telegram.md) for `@BotFather`, Cloudflare secret rollout, and local tunnel steps.

HTTP headers have a fixed five-second read timeout. Authenticated sockets receive a Ping every 20 seconds and must return its matching Pong within 10 seconds. Application writes have a five-second deadline and a 32-message FIFO queue; overflow disconnects only the stalled client, attempting close 1013.

SIGINT or SIGTERM stops admission and application work, then drains HTTP and WebSockets concurrently within five seconds. All upgraded sockets, including anonymous ones, receive close 1001; after at most one second, unresponsive peers are force-closed. Completion waits for connection workers. A successful shutdown exits with code 0; an unresponsive peer alone is expected cleanup. Configuration, binding, serving, or cleanup failures exit with code 1 and force remaining resources closed.

Run all required checks from the repository root:

```sh
make verify
```

`make verify` runs lint, tests, the protocol contract check, TypeScript checks, the production frontend build, and `make backend-build`, which writes a static production server binary to `backend/bin/server` (ignored by git). CI runs `make verify` on pull requests and pushes to `main`; any failing step fails the workflow.

Put new tests below `tests/`. Put backend tests below `tests/backend/` and frontend tests below `tests/frontend/`. Run every test from the repository root with:

```sh
make test
```

The backend Go module command only tests packages under `backend/`; `make test` also runs the tests in `tests/`, including the frontend tests. Go tests run with the race detector (`-race`), which needs cgo and a C compiler.

## Production deployment

### Updating an open app

After this update handling has loaded, browser tabs and installed PWAs check for a new frontend at startup, every five minutes while visible and online, and when resumed or brought back online. A successfully installed build shows **Update available** on every screen. Play can continue until that window chooses **Reload to update**; each window makes its own choice, even when another window activates the shared service worker. Failed checks or downloads preserve the running app and retry on the next check.

Reload is disabled during registration and while a recoverable game or lobby action awaits its correlated server result. A timeout alone does not resolve that action. Persistently stored credentials restore the same player and seat from current server state after a frontend-only update while the room still exists. Selected cards and unfinished form input may reset. If storage is unavailable and the session exists only in memory, the app warns that reloading loses the seat and requires **Reload anyway**; **Cancel** keeps the current app and session.

Already-open clients from before this fix cannot gain update handling until they load it. For this one-time migration, reload first. If the old version remains, close **all** tabs and app windows sharing that service-worker registration, then reopen the app so the waiting worker can activate. Safari and an iOS home-screen app use separate storage and registrations. The update guarantee starts once this fix has loaded; it does not automatically repair pre-fix JavaScript.

### Deploying

Production is one Cloudflare Worker at <https://big-2.finnthepanther.com>. The Worker serves the built PWA with Workers Static Assets and forwards `/api/*`, with the `/api` prefix removed, to a single Cloudflare Container that runs the Go backend (`backend/Dockerfile`). Every request goes to one named container instance (`max_instances: 1`). Each request and WebSocket frame passes through the container's Durable Object, so the object and the container are both kept in western North America: the Worker creates the object with `locationHint: 'wnam'`, and the container has `constraints.regions: ["WNAM"]`. A Durable Object never moves after it is created, so moving the backend to another region means changing both settings and the object's name in `deploy/src/index.ts`. The Worker, the container class, and the production configuration live in `deploy/`; production settings such as `WS_ALLOWED_ORIGINS` are in `deploy/wrangler.jsonc`, not in `backend/.env.example`. Store `TELEGRAM_BOT_TOKEN` as a Wrangler secret instead of committing it to `deploy/wrangler.jsonc`; see [Telegram setup](docs/telegram.md) for the rollout order.

Prerequisites:

- A Cloudflare account on the Workers Paid plan (Containers requires it).
- The zone `finnthepanther.com` active on Cloudflare, so the Worker can attach the Custom Domain.
- Docker running locally; Wrangler builds and pushes the `linux/amd64` image.
- A logged-in Wrangler: `pnpm --dir deploy exec wrangler login`.

Deploy from the repository root. This builds the frontend, then builds and pushes the image and deploys the Worker; it can be run again for later deploys:

```sh
pnpm install --frozen-lockfile && make deploy
```

Room state lives only in the backend process. A deploy that changes the backend image rolls out a new container and ends all rooms, and so does every platform restart of the container; clients holding an older session see the restore-failure screen (Try again / Start over). A deploy that changes only the frontend or the Worker keeps the running container and its rooms. The container sleeps 2h30m after its last traffic. That is longer than the longest room retention window (2 hours), so sleep does not remove a room that is still retained.

The container starts on the `lite` instance type, the smallest. If testing shows it is too small, change `instance_type` in `deploy/wrangler.jsonc` (for example to `basic`) and deploy again. `make verify` does not build the Docker image or contact Cloudflare.

## Production logs

`observability` is enabled in `deploy/wrangler.jsonc`, so Cloudflare keeps the backend container's stderr for 7 days. Worker invocation logs are turned off, because they would store request headers, including client IP addresses; requests rejected before reaching the backend, such as Origin 403s, are therefore not logged. Find the backend logs in the dashboard under Workers & Pages, the `big-2-online` Worker, Observability (or the Containers section). The JSON fields are indexed, so filter on `room_code`, `conn_id`, `player_id`, `command`, `error` or `level` directly. Cloudflare adds a coarse location tag (`$cf`: data center, country, region) to each line.

The backend writes one JSON line per event, with no player names, session tokens, hands, or client addresses:

- Registration: `room created`, `room joined`, `registration rejected`.
- Connections: `player connected` (with `replaced` when it took over a live socket) and `connection closed` (with `reason`, `close_code`, and `duration_ms`).
- Commands: `command accepted` and `command rejected`, with the command type, revisions, and, for an accepted `play`, the cards. A rejected command logs a `play` as `card_count` only. Rejections are INFO, WARN for protocol-contract breaks, and ERROR for `internal_error` (with `cause`). A bot's move logs `command accepted` with `bot: true` and no `conn_id` or `command_id`; a bot move the server could not apply logs ERROR `bot move failed` with an error code only.
- Game: `game started` and `game completed` (with the `winner`).
- Existing: `room expired`, `server listening`, and shutdown events.

To trace one game, filter on its `room_code`; the lines read in order from `room created` to `game completed`. Add `conn_id` to follow a single socket, including why it closed. `conn_id` is unique only within one container process, and a restart ends every room.
