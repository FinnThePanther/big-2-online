# Big 2 Online

Big 2 Online is a mobile-first Big 2 card game. This repository currently contains the shared foundation for the V0 app.

The frontend uses React, TypeScript, Vite, pnpm, and `vite-plugin-pwa`. The backend uses Go's standard HTTP library and will hold authoritative game state.

- `backend/` — Go HTTP service and health endpoint
- `tests/` — tests, including backend tests in `tests/backend/`
- `frontend/` — installable web app
- `docs/rules.md` — canonical V0 rules location, to be populated from DEV-73
- [V0 protocol](docs/protocol.md) — client/server wire contract and recovery semantics

Install Go 1.27.1, Node 26, and pnpm 12.8.1. Then install frontend dependencies from the repository root:

```sh
pnpm install --frozen-lockfile
```

Run the two development servers in separate terminals:

```sh
make backend-dev
make frontend-dev
```

Open the URL printed by Vite. It proxies `/api/health` to the local Go server. Keep port 8080 for the default Vite proxy.

The backend starts from `backend/cmd/server/` and needs no external services. Its only environment control is `PORT`: unset or empty defaults to `8080`; otherwise use decimal digits representing a port from `1` through `65535`. Invalid configuration fails before listening and exits with code 1. Set it in the process environment, for example `PORT=8081 make backend-dev`. `backend/.env.example` documents the default; `.env` files are not loaded automatically.

`GET /health` returns HTTP 200 with JSON `{"status":"ok"}` whenever the HTTP service can respond. It performs no dependency checks. The service emits JSON logs to stderr at INFO and above, including the bound address, shutdown events, and error context on failures.

HTTP headers have a fixed five-second read timeout. SIGINT or SIGTERM closes the listener and allows active HTTP requests up to five seconds to finish. A successful shutdown exits with code 0. Configuration, binding, serving, or shutdown failures exit with code 1; shutdown failures force remaining HTTP connections closed. WebSocket shutdown is outside this foundation's scope.

Run all required checks from the repository root:

```sh
make verify
```

Put new tests below `tests/`. Put backend tests below `tests/backend/`. Run every test from the repository root with:

```sh
make test
```

The backend Go module command only tests packages under `backend/`; `make test` also runs the tests in `tests/`.
