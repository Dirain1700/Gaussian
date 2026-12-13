.PHONY: build check lint tsc format formatcheck golint gofmt gofmtcheck gotest

check:
	pnpm check

build:
	pnpm build
	@mkdir -p dist
	@set -eu; \
		build_dir=$$(mktemp -d dist/.gaussianweb.XXXXXX); \
		trap 'rm -rf -- "$$build_dir"' EXIT; \
		go build -trimpath -o "$$build_dir/gaussianweb" ./cmd/gaussianweb; \
		mv -fT -- "$$build_dir/gaussianweb" dist/gaussianweb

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
