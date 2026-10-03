.PHONY: backend-dev frontend-dev test lint format verify gofmt-check vet frontend-lint format-check typecheck build

backend-dev:
	cd backend && go run ./cmd/server

frontend-dev:
	pnpm --dir frontend dev

test:
	cd backend && go test ./...
	cd tests && go test ./...

gofmt-check:
	test -z "$$(gofmt -l backend tests)"

vet:
	cd backend && go vet ./...
	cd tests && go vet ./...

frontend-lint:
	pnpm --dir frontend lint

format-check: gofmt-check
	pnpm --dir frontend exec prettier --ignore-path ../.gitignore --check . ../README.md ../docs/rules.md ../.github/workflows/verify.yml ../pnpm-workspace.yaml ../package.json

lint: vet frontend-lint format-check

format:
	gofmt -w backend tests
	pnpm --dir frontend exec prettier --ignore-path ../.gitignore --write . ../README.md ../docs/rules.md ../.github/workflows/verify.yml ../pnpm-workspace.yaml ../package.json

typecheck:
	pnpm --dir frontend typecheck

build:
	pnpm --dir frontend build

verify: lint test typecheck build
