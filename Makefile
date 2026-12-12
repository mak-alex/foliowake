# Цели разработки используют отдельные модули ядра и оконной оболочки.
GO ?= go
OUT ?= bin
DIST ?= dist
REPORTS ?= artifacts/coverage
ANDROID_APK ?= artifacts/LibreShelf-android-debug.apk
ANDROID_MYGO_FLAGS ?= -debug
export ANDROID_PHONON_ARCHIVE

.PHONY: build desktop android platforms test vet web-deps test-web coverage-report check-poppler e2e test-package release-check release-candidate demo tui serve

build:
	mkdir -p "$(OUT)"
	$(GO) build -buildvcs=false -trimpath -o "$(OUT)/libreshelf" ./cmd/libreshelf

desktop:
	mkdir -p "$(OUT)"
	$(GO) -C apps/desktop build -buildvcs=false -trimpath -o "$$(cd "$(OUT)" && pwd)/libreshelf-desktop" .

android:
	@set -eu; stage=$$(mktemp -d "$${TMPDIR:-/tmp}/libreshelf-android.XXXXXX"); \
		trap 'rm -rf "$$stage"' EXIT; \
		if [ -n "$${ANDROID_PHONON_ARCHIVE:-}" ]; then \
			archive=$$(cd "$$(dirname "$$ANDROID_PHONON_ARCHIVE")" && pwd)/$$(basename "$$ANDROID_PHONON_ARCHIVE"); \
			digest=$$(python3 -c 'import hashlib,sys; print(hashlib.file_digest(open(sys.argv[1], "rb"), "sha256").hexdigest())' "$$archive"); \
			mkdir -p apps/android/.mygo/phonon; \
			ln -sf "$$archive" apps/android/.mygo/phonon/libptts_ffi.a; \
			export GOFLAGS="$${GOFLAGS:-} -tags=libreshelf_phonon"; \
			export CGO_CFLAGS="$${CGO_CFLAGS:--O2 -g} -DLIBRESHELF_PHONON_ARCHIVE_$$digest"; \
			export CGO_LDFLAGS="$${CGO_LDFLAGS:-} -Wl,--exclude-libs,libptts_ffi.a"; \
		fi; \
		(cd apps/android && $(GO) run github.com/egoist/mygo/cmd/mygo@v0.11.1 build -platform android $(ANDROID_MYGO_FLAGS) -o "$$stage"); \
		mkdir -p "$(dir $(ANDROID_APK))"; \
		cp "$$stage"/android/*.apk "$(ANDROID_APK).tmp"; \
		python3 scripts/android-update-manifest.py apps/android/mygo.json "$(ANDROID_APK).tmp" > "$(ANDROID_APK).json.tmp"; \
		mv "$(ANDROID_APK).tmp" "$(ANDROID_APK)"; \
		mv "$(ANDROID_APK).json.tmp" "$(ANDROID_APK).json"; \
		printf '%s\n' "$(ANDROID_APK)"

platforms:
	GO="$(GO)" bash scripts/build-portable.sh

test:
	$(GO) test -race -buildvcs=false -count=1 $(if $(COVERAGE_OUT),-covermode=atomic -coverpkg=./... -coverprofile="$(COVERAGE_OUT)/core.out") ./...

vet:
	$(GO) vet -buildvcs=false ./...
	$(GO) -C apps/desktop vet -buildvcs=false ./...

web-deps:
	npm --prefix web ci

test-web: web-deps
	npm --prefix web run check
	@if [ -n "$(COVERAGE_OUT)" ]; then \
		cd web && node --test --experimental-test-coverage --test-coverage-include='static/*.js' \
			--test-coverage-include-all --test-reporter=spec --test-reporter-destination=stdout \
			--test-reporter=lcov --test-reporter-destination="$(COVERAGE_OUT)/web.lcov" test/*.test.mjs; \
	else npm --prefix web test; fi
	LIBRESHELF_WEB_LIVE_TEST=1 $(GO) -C apps/desktop test -race -buildvcs=false -count=1 -v \
		$(if $(COVERAGE_OUT),-covermode=atomic -coverpkg=./... -coverprofile="$(COVERAGE_OUT)/desktop.out") ./...

coverage-report:
	$(GO) tool cover -func "$(COVERAGE_OUT)/core.out" >"$(COVERAGE_OUT)/core.txt"
	$(GO) -C apps/desktop tool cover -func "$(COVERAGE_OUT)/desktop.out" >"$(COVERAGE_OUT)/desktop.txt"
	@tail -n 1 "$(COVERAGE_OUT)/desktop.txt" | sed 's/^/MyGo: /'
	@awk -F: '/^LF:/ { lines += $$2 } /^LH:/ { hits += $$2 } END { if (lines == 0) exit 1; printf "JavaScript LCOV: %d/%d строк\n", hits, lines }' "$(COVERAGE_OUT)/web.lcov"
	@node -e 'const files = require(process.argv[1]); for (const [name, file] of Object.entries(files)) console.log("Chromium " + name + ": " + file.covered + "/" + file.total + " функций");' "$(COVERAGE_OUT)/browser.json"
	@awk '/^total:/ { print "Go:", $$0; found = 1; if ($$NF + 0 < 65.4) { print "Покрытие Go ниже порога 65,4%." > "/dev/stderr"; exit 1 } } END { if (!found) exit 1 }' "$(COVERAGE_OUT)/core.txt"

check-poppler:
	@set -eu; for tool in pdfinfo pdftotext pdftoppm; do \
		command -v "$$tool" >/dev/null || { echo "Требуется Poppler: $$tool" >&2; exit 1; }; \
		"$$tool" -v; \
	done

e2e: check-poppler build web-deps
	@if [ -z "$${LIBRESHELF_CHROME_EXECUTABLE:-}" ]; then npm --prefix web run e2e:install; fi
	$(if $(COVERAGE_OUT),LIBRESHELF_BROWSER_COVERAGE="$(COVERAGE_OUT)/browser.json") \
		LIBRESHELF_E2E_BINARY="$$(cd "$(OUT)" && pwd)/libreshelf" npm --prefix web run e2e
	python3 tests/e2e/tui/test_tui.py "$(OUT)/libreshelf"
	python3 tests/e2e/process/test_import_restart.py "$(OUT)/libreshelf"

test-package: check-poppler build desktop
	bash scripts/check-release-package.sh "$(OUT)/libreshelf" "$(OUT)/libreshelf-desktop" "$(GO)"

release-check: check-poppler
	@set -eu; stage=$$(mktemp -d "$${TMPDIR:-/tmp}/libreshelf-release.XXXXXX"); \
		trap 'rm -rf "$$stage"' EXIT; \
		mkdir -p "$(REPORTS)"; reports=$$(cd "$(REPORTS)" && pwd); \
		LIBRESHELF_TUI_SNAPSHOT_DIR="$$stage/snapshots" \
		$(MAKE) OUT="$$stage/bin" COVERAGE_OUT="$$reports" vet test test-web e2e; \
		$(MAKE) COVERAGE_OUT="$$reports" coverage-report; \
		$(MAKE) OUT="$$stage/bin" test-package

release-candidate: check-poppler
	@set -eu; stage=$$(mktemp -d "$${TMPDIR:-/tmp}/libreshelf-candidate.XXXXXX"); \
		trap 'rm -rf "$$stage"' EXIT; \
		python3 scripts/release-source-manifest.py . >"$$stage/source.json"; \
		mkdir "$$stage/coverage"; \
		LIBRESHELF_TUI_SNAPSHOT_DIR="$$stage/snapshots" \
		$(MAKE) OUT="$(OUT)" COVERAGE_OUT="$$stage/coverage" vet test test-web e2e desktop; \
		$(MAKE) COVERAGE_OUT="$$stage/coverage" coverage-report; \
		bash scripts/check-release-package.sh "$(OUT)/libreshelf" "$(OUT)/libreshelf-desktop" "$(GO)" "$(DIST)" "$$stage/source.json" "$$stage/coverage"

demo: build
	$(OUT)/libreshelf demo --data var/demo

tui: build
	$(OUT)/libreshelf tui --data var/demo

serve: build
	$(OUT)/libreshelf serve --data var/demo --addr 127.0.0.1:7410
