.PHONY: test-core build-core cross-win serve-core smoke-core test-desktop typecheck-swift verify

test-core:
	cd core && go test -v ./...

build-core:
	mkdir -p core/bin
	cd core && go build -o bin/homeroll-core ./cmd/homeroll-core

cross-win:
	mkdir -p core/bin
	cd core && GOOS=windows GOARCH=amd64 go build -o bin/homeroll-core-windows-amd64.exe ./cmd/homeroll-core

serve-core: build-core
	./core/bin/homeroll-core serve --addr 127.0.0.1:47891

smoke-core: build-core
	@tmp=$$(mktemp -d /tmp/homeroll-smoke.XXXXXX); \
	mkdir -p "$$tmp/mac" "$$tmp/yike"; \
	printf 'family-photo-2025' > "$$tmp/mac/IMG_20250501_101010.HEIC"; \
	printf 'family-photo-2025' > "$$tmp/yike/yike_copy.jpg"; \
	printf 'screen-shot' > "$$tmp/mac/Screenshot_20250502.png"; \
	./core/bin/homeroll-core scan --db "$$tmp/ledger.db" --source-name "Mac" --kind local --path "$$tmp/mac" >/dev/null; \
	./core/bin/homeroll-core scan --db "$$tmp/ledger.db" --source-name "YiKe" --kind yike-import --path "$$tmp/yike" >/dev/null; \
	./core/bin/homeroll-core summary --db "$$tmp/ledger.db"; \
	rm -rf "$$tmp"

test-desktop:
	cd desktop && pnpm typecheck && pnpm build

typecheck-swift:
	swiftc -typecheck helpers/apple-photos/Sources/main.swift

verify: test-core cross-win smoke-core test-desktop typecheck-swift
