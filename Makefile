.PHONY: backend-dev frontend-dev test lint format verify gofmt-check vet frontend-lint format-check typecheck build protocol-check

backend-dev:
	cd backend && go run ./cmd/server

frontend-dev:
	pnpm --dir frontend dev

test:
	cd backend && go test ./...
	cd tests && go test ./...
	pnpm --dir frontend test

gofmt-check:
	test -z "$$(gofmt -l backend tests)"

vet:
	cd backend && go vet ./...
	cd tests && go vet ./...

frontend-lint:
	pnpm --dir frontend lint

format-check: gofmt-check
	pnpm --dir frontend exec prettier --ignore-path ../.gitignore --check . ../README.md ../docs/rules.md ../docs/protocol.md ../tests/protocol/ ../tests/frontend/ ../.github/workflows/verify.yml ../pnpm-workspace.yaml ../package.json

lint: vet frontend-lint format-check

format:
	gofmt -w backend tests
	pnpm --dir frontend exec prettier --ignore-path ../.gitignore --write . ../README.md ../docs/rules.md ../docs/protocol.md ../tests/protocol/ ../tests/frontend/ ../.github/workflows/verify.yml ../pnpm-workspace.yaml ../package.json

typecheck:
	pnpm --dir frontend typecheck

build:
	pnpm --dir frontend build

protocol-check:
	node tests/protocol/check-contract.mjs

verify: lint test protocol-check typecheck build
