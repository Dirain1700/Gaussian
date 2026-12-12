.PHONY: check lint tsc format formatcheck golint gofmt gofmtcheck gotest

check:
	pnpm check

lint:
	pnpm lint

tsc:
	pnpm tsc

format:
	pnpm format

formatcheck:
	pnpm format:check

golint:
	bash scripts/check-go.sh lint

gofmt:
	bash scripts/check-go.sh format

gofmtcheck:
	bash scripts/check-go.sh format-check

gotest:
	bash scripts/check-go.sh test
