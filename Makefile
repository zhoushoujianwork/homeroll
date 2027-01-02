.PHONY: check-version sync-version test-core build-core cross-win serve-core smoke-core smoke-mcp validate-plugin test-desktop e2e-functional e2e-updater e2e-restart-jobs build-swift check-tauri install-plugin build-dev-app install-dev-app verify

CARGO_ENV := RUSTUP_HOME=$${RUSTUP_HOME:-/Volumes/1TB/dev-tools/rustup} CARGO_HOME=$${CARGO_HOME:-/Volumes/1TB/dev-tools/cargo} PATH="$$HOME/.cargo/bin:/Volumes/1TB/dev-tools/cargo/bin:$$PATH"
VERSION_PKG := github.com/zhoushoujianwork/rollmori/core/internal/version

.PHONY: check-docs
check-docs:
	python3 -B tests/test_check_docs.py
	python3 -B scripts/check_docs.py

.PHONY: install-release-hooks check-release-policy check-dev-delivery
install-release-hooks:
	python3 -B scripts/release_policy.py install

check-release-policy:
	python3 -B tests/test_release_policy.py
	python3 -B tests/test_sync_version.py

check-dev-delivery: check-version
	python3 -B scripts/release_policy.py dev

check-version:
	python3 scripts/sync_version.py --check

.PHONY: setup-photo-index
setup-photo-index:
	./helpers/photo-index/setup.sh

sync-version:
	python3 scripts/sync_version.py --write

test-core:
	cd core && go test -v ./...

build-core:
	mkdir -p core/bin
	@APP_VERSION=$$(python3 -c 'import json; print(json.load(open("version.json"))["version"])'); \
	APP_BUILD=$$(python3 -c 'import json; print(json.load(open("version.json"))["build"])'); \
	python3 scripts/build_core.py -ldflags "-X $(VERSION_PKG).Version=$$APP_VERSION -X $(VERSION_PKG).Build=$$APP_BUILD" -o bin/homeroll-core ./cmd/homeroll-core

cross-win:
	mkdir -p core/bin
	@APP_VERSION=$$(python3 -c 'import json; print(json.load(open("version.json"))["version"])'); \
	APP_BUILD=$$(python3 -c 'import json; print(json.load(open("version.json"))["build"])'); \
	GOOS=windows GOARCH=amd64 python3 scripts/build_core.py -ldflags "-X $(VERSION_PKG).Version=$$APP_VERSION -X $(VERSION_PKG).Build=$$APP_BUILD" -o bin/homeroll-core-windows-amd64.exe ./cmd/homeroll-core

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

smoke-mcp: build-core
	@tmp=$$(mktemp -d /tmp/homeroll-mcp-smoke.XXXXXX); \
	printf '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}\n{"jsonrpc":"2.0","id":2,"method":"tools/list"}\n' | \
		./core/bin/homeroll-core mcp --standalone --db "$$tmp/ledger.db" | tail -n 1; \
	rm -rf "$$tmp"

validate-plugin:
	@python3 -c 'import json, pathlib; [json.loads(pathlib.Path(p).read_text()) for p in [".claude-plugin/marketplace.json", ".agents/plugins/marketplace.json", "plugins/homeroll/plugin.json", "plugins/homeroll/mcp_config.json", "plugins/homeroll/.claude-plugin/plugin.json", "plugins/homeroll/.codex-plugin/plugin.json"]]; print("validated 6 plugin manifests")'
	@if command -v agy >/dev/null 2>&1; then agy plugin validate --strict ./plugins/homeroll; fi

install-plugin:
	./install-plugin.sh

test-desktop:
	cd desktop && node --experimental-strip-types src/shortcuts.test.mjs && node --experimental-strip-types src/commandPalette.test.mjs && node --experimental-strip-types src/mobileReceiver.test.mjs && node --experimental-strip-types src/rememberedOptions.test.mjs && node --experimental-strip-types src/updater.test.mjs && node --experimental-strip-types src/ollama.test.mjs && node --experimental-strip-types src/appearance.test.mjs && node --experimental-strip-types src/windowDrag.test.mjs && node src/libraryCard.test.mjs && node --experimental-strip-types src/explore.test.mjs && node --experimental-strip-types src/libraryRows.test.mjs && node --experimental-strip-types src/libraryRefresh.test.mjs && node --experimental-strip-types src/duplicateReview.test.mjs && node --experimental-strip-types src/archive.test.mjs && node --experimental-strip-types src/tierLayout.test.mjs && node --experimental-strip-types src/s3Align.test.mjs && node --experimental-strip-types src/googlePhotos.test.mjs && node --experimental-strip-types src/s3Lifecycle.test.mjs && node --experimental-strip-types src/cloudPreview.test.mjs && node --experimental-strip-types src/sourceStats.test.mjs && node --experimental-strip-types src/dedupePolicy.test.mjs && node --experimental-strip-types src/s3Credentials.test.mjs && node --experimental-strip-types src/marqueeSelect.test.mjs && pnpm typecheck && pnpm build

e2e-functional: build-core
	python3 -B tests/test_install_core.py
	python3 tests/e2e_functional.py
	python3 -B tests/e2e_source_inventory.py
	python3 -B tests/e2e_archive_destinations.py
	python3 -B tests/e2e_archive_coverage.py
	python3 -B tests/e2e_existing_archive.py
	python3 -B tests/e2e_batch_restore.py
	python3 -B tests/e2e_auto_archive.py

e2e-updater: build-core
	python3 tests/test_updater_upgrade.py $(UPDATER_E2E_ARGS)

e2e-restart-jobs: build-core
	python3 -B tests/e2e_desktop_restart_jobs.py

build-swift:
	mkdir -p helpers/apple-photos/.build helpers/vision-tagger/.build
	swiftc -O helpers/apple-photos/Sources/main.swift -o helpers/apple-photos/.build/homeroll-apple-photos
	swiftc -O helpers/vision-tagger/Sources/main.swift -o helpers/vision-tagger/.build/homeroll-vision-tagger

.PHONY: test-yike-picker
test-yike-picker:
	@set -e; bin=$$(mktemp /tmp/rollmori-yike-test.XXXXXX); trap 'rm -f "$$bin"' EXIT; \
	clang -fobjc-arc -Wall -Werror desktop/src-tauri/tests/yike_picker_test.m -framework AppKit -framework WebKit -framework Foundation -o "$$bin"; \
	"$$bin"

check-tauri:
	cd desktop/src-tauri && $(CARGO_ENV) cargo check

build-dev-app: check-version build-core build-swift
	cd desktop && $(CARGO_ENV) pnpm tauri build --config src-tauri/tauri.dev.conf.json --bundles app

install-dev-app: check-dev-delivery build-dev-app
	python3 -B scripts/release_policy.py dev
	./scripts/install-core.sh "core/bin/homeroll-core" "$$HOME/.local/bin/homeroll-core"
	./install-plugin.sh --skip-build
	@pkill -f "^/Applications/(HomeRoll|RollMori) Dev[.]app/Contents/MacOS/homeroll-desktop( |$$)" 2>/dev/null || true
	# The installed binary is used next time Core starts. Keep active jobs running.
	rm -rf "/Applications/RollMori Dev.app"
	cp -R "desktop/src-tauri/target/release/bundle/macos/RollMori Dev.app" "/Applications/RollMori Dev.app"
	mkdir -p "$$HOME/.local/bin"
	/usr/bin/install -S -m 755 "helpers/apple-photos/.build/homeroll-apple-photos" "$$HOME/.local/bin/homeroll-apple-photos"
	/usr/bin/install -S -m 755 "helpers/photo-index/homeroll-photo-index" "$$HOME/.local/bin/homeroll-photo-index"
	cp "helpers/vision-tagger/.build/homeroll-vision-tagger" "$$HOME/.local/bin/homeroll-vision-tagger"
	cp "helpers/vision-tagger/.build/homeroll-vision-tagger" "/Applications/RollMori Dev.app/Contents/MacOS/homeroll-vision-tagger"
	@APP_VERSION=$$(python3 -c 'import json; print(json.load(open("version.json"))["version"])'); \
	APP_BUILD=$$(python3 -c 'import json; print(json.load(open("version.json"))["build"])'); \
	PLIST="/Applications/RollMori Dev.app/Contents/Info.plist"; \
	/usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString $$APP_VERSION" "$$PLIST" 2>/dev/null || /usr/libexec/PlistBuddy -c "Add :CFBundleShortVersionString string $$APP_VERSION" "$$PLIST"; \
	/usr/libexec/PlistBuddy -c "Set :CFBundleVersion $$APP_BUILD" "$$PLIST" 2>/dev/null || /usr/libexec/PlistBuddy -c "Add :CFBundleVersion string $$APP_BUILD" "$$PLIST"; \
	/usr/libexec/PlistBuddy -c "Set :HomeRollChannel dev" "$$PLIST" 2>/dev/null || /usr/libexec/PlistBuddy -c "Add :HomeRollChannel string dev" "$$PLIST"
	@xattr -cr "/Applications/RollMori Dev.app" 2>/dev/null || true
	@set -e; SIGN_ID=$$(./scripts/install-core.sh --signing-identity); \
	if [ -z "$$SIGN_ID" ]; then SIGN_ID=-; fi; \
	codesign --force --sign "$$SIGN_ID" "/Applications/RollMori Dev.app/Contents/MacOS/homeroll-vision-tagger"; \
	codesign --force --sign "$$SIGN_ID" --identifier "com.homeroll.app.dev" "/Applications/RollMori Dev.app"
	codesign --verify --deep --strict "/Applications/RollMori Dev.app"
	@legacy="/Applications/HomeRoll Dev.app"; \
	if [ -d "$$legacy" ] && [ ! -L "$$legacy" ] && [ "$$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "$$legacy/Contents/Info.plist")" = com.homeroll.app.dev ]; then \
		mv -n "$$legacy" "$$HOME/.Trash/HomeRoll Dev-$$(date +%Y%m%d-%H%M%S).app"; \
	fi
	@echo "installed /Applications/RollMori Dev.app"

verify: check-version check-docs test-core cross-win smoke-core smoke-mcp validate-plugin test-desktop build-swift check-tauri test-yike-picker

.PHONY: verify-hidden
verify-hidden:
	@test "$$(uname -s)" = Darwin && case "$$(pwd -P)" in /private/tmp/*|/tmp/*) true;; *) echo "Use a disposable clean dev clone in /tmp"; exit 1;; esac
	@test "$$(git branch --show-current)" = dev && test -z "$$(git status --porcelain)"
	$(MAKE) build-dev-app
	HOMEROLL_VERIFY_APP="$(CURDIR)/desktop/src-tauri/target/release/bundle/macos/RollMori Dev.app" python3 -B tests/e2e_quiet_window.py

.PHONY: test-live-performance
test-live-performance: build-core test-desktop
	python3 -B tests/e2e_live_copies.py
	python3 -B tests/e2e_gallery_viewer.py
	python3 -B tests/e2e_live_performance.py
