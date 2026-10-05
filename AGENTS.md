# Repository Guidelines

## Project Structure & Module Organization

- `backend/cmd/server/` starts the Go HTTP service. Domain packages live in `backend/internal/`.
- `frontend/src/` contains the React and TypeScript app. PWA icons live in `frontend/public/icons/`.
- `tests/backend/` contains black-box, integration, and acceptance tests in a separate Go module linked to the backend through `tests/go.mod`.
- `docs/rules.md` defines the canonical V0 game rules.
- `docs/design/` defines the shared UI design rules (`principles.md`, `game-feel.md`) and the required UI workflow (`workflow.md`).

Keep domain logic independent of HTTP, WebSockets, React, and storage. Domain behavior should be deterministic given its inputs. Inject sources of nondeterminism, such as shuffling or time, rather than accessing them implicitly from domain logic. Transport and persistence layers should adapt to the domain rather than define game rules themselves.

`docs/rules.md` is authoritative for game behavior. Do not infer rules from Wikipedia, other Big Two implementations, or common variants when the repository defines different behavior. Do not introduce new house rules or configuration options unless the assigned issue explicitly requires them. For V0, the only configurable gameplay rule is whether triplets are allowed.

## Build, Test, and Development Commands

Use Go 1.27.1, Node 26, and pnpm 12.8.1. Run commands from the repository root:

- `pnpm install --frozen-lockfile`: install frontend dependencies.
- `make backend-dev`: run the backend, normally on port 8080.
- `make frontend-dev`: run Vite. Its `/api` proxy targets the backend.
- `make test`: run tests in both Go modules.
- `make lint`: run Go vet, ESLint, and formatting checks.
- `make format`: apply gofmt and Prettier.
- `make build`: build the frontend PWA.
- `make verify`: run lint, tests, TypeScript checks, and the build. CI uses this command.

Run focused tests while developing. Before declaring implementation work complete, run `make verify` unless the assigned issue explicitly documents why that is impossible. Report the commands run and their results. Do not claim verification that was not actually performed.

## Coding Style & Naming Conventions

Use tabs for Go and Makefile recipes. Use two spaces elsewhere, LF endings, and a final newline. Follow gofmt, ESLint, and Prettier. Frontend formatting uses single quotes and no semicolons.

Use lowercase Go package names and PascalCase React components, such as `App.tsx`.

Reuse existing domain types and package patterns rather than creating parallel representations of cards, combinations, players, or game state.

Avoid adding dependencies for behavior adequately covered by the Go standard library or existing frontend dependencies. Keep dependency and lockfile changes intentional and scoped to the assigned work.

## Testing Guidelines

Put package-level unit tests next to the Go package they test using `*_test.go`. Put black-box, integration, and acceptance tests under `tests/backend/`.

Use Go's `testing` package and `Test...` function names. Prefer public APIs, hand-checked fixtures, and table-driven cases where appropriate.

Each test should protect distinct behavior, including relevant invalid inputs. Avoid duplicating assertions solely to increase coverage. No numeric coverage threshold is configured.

Use `make test` when running the full test suite. Backend-only test commands may omit the root test module.

## Commit & Pull Request Guidelines

Use branches such as `finnthepanther/dev-75-implement-combination-classification`.

Use Git identity `Finn the Panther <finn@finnthepanther.com>`. Verify both author and committer identity before committing.

History uses concise imperative subjects with issue references, for example:

`feat: implement cards and deck domain model (DEV-74)`

Keep commits scoped to the assigned issue and exclude unrelated cleanup. Do not rewrite shared history, force-push, or amend existing commits unless explicitly requested.

PR descriptions must explain the change, link the issue, and report verification results. Include screenshots for UI changes.

Leave the worktree free of generated build output and unrelated changes when work is complete.

## Agent Workflow & Configuration

Use the `agentic-developer-workflow` skill for software and release changes.

Before changing code:

1. Read the assigned Linear issue.
2. Read any approved `.refinement/<ISSUE-KEY>.md` file when present.
3. Read relevant canonical documentation, especially `docs/rules.md` for gameplay behavior.
4. Inspect the existing implementation and tests before deciding on a design.

For UI work, read `docs/design/` and follow `docs/design/workflow.md`.

Implement only the behavior owned by the assigned issue. Do not implement adjacent planned features merely because the current design could support them.

If implementation exposes a genuine specification gap or conflicts with canonical documentation, report the gap rather than silently choosing new product behavior.

Keep repository questions and exploratory investigations read-only unless code changes were explicitly requested.

Use `FinnThePanther` for GitHub operations.

Keep secrets in ignored local environment files. `.env.example` files document configuration and must not contain real credentials.
