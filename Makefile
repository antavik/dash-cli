BINARY := dash-cli
PKG    := ./src
DIST   := dist

# Coverage profile written by "make test". Override: make test COVERAGE_FILE=cover.out
COVERAGE_FILE := coverage.out
# "make test" fails when total coverage drops below this percentage. Raise it
# as tests land; never lower it to get a change through.
COVERAGE_MIN := 85

# Release targets, built with CGO off. Dash runs only on macOS; the Linux
# builds are for the -api-url mode.
PLATFORMS := darwin/arm64 darwin/amd64 linux/arm64 linux/amd64

# The tag without its "v", matching the version Homebrew passes to the build.
# Off a tag it reads like 1.2.3-4-gabcdef0, or a bare commit hash before the
# first tag, with "-dirty" when the tree has changes. Override: make VERSION=1.2.3
ifndef VERSION
VERSION := $(or $(shell git describe --tags --always --dirty 2>/dev/null | sed 's/^v//'),dev)
endif

LDFLAGS := -X main.version=$(VERSION)

# Release builds leave debug data out of the binary: -s drops the symbol
# table, -w the DWARF debug info, -trimpath the local file paths.
RELEASE_FLAGS := -trimpath -ldflags "-s -w $(LDFLAGS)"

# Pinned and built with the local Go, so it always understands go.mod's Go
# version. Override with an installed binary: make lint GOLANGCI_LINT=golangci-lint
GOLANGCI_LINT_VERSION := v2.14.0
GOLANGCI_LINT ?= go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
GOVULNCHECK_VERSION := v1.8.0
GOVULNCHECK ?= go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)

# Prints a blank line and a "==> title" header, so each step of a target
# stands out in the output. Use: $(SECTION) "title"
SECTION := @printf '\n==> %s\n'

SHA256 := $(shell command -v sha256sum >/dev/null 2>&1 && echo sha256sum || echo shasum -a 256)

.DEFAULT_GOAL := all
.PHONY: all build release test lint vuln check fmt fuzz dist publish clean help regression regression-report

all: lint test build ## Lint, test and build

check: lint test vuln ## All CI checks: lint, test and vulnerability scan

build: ## Build ./dash-cli for this machine
	go build -ldflags "$(LDFLAGS)" -o $(BINARY) $(PKG)

release: lint test vuln ## Build ./dash-cli without debug info
	go build $(RELEASE_FLAGS) -o $(BINARY) $(PKG)

test: ## Run tests with the race detector and check total coverage
	$(SECTION) "unit + regression tests (race detector)"
	go test -race -coverpkg=./... -coverprofile=$(COVERAGE_FILE) ./...
	@$(MAKE) --no-print-directory regression-report
	$(SECTION) "coverage"
	@go tool cover -func=$(COVERAGE_FILE) | awk -v min=$(COVERAGE_MIN) '/^total:/ { total = $$3 + 0 } \
		END { printf "total coverage %.1f%% (minimum %s%%)\n", total, min; \
		if (total < min) { print "coverage below minimum" > "/dev/stderr"; exit 1 } }'

regression: ## Run only the end-to-end scripts in src/testdata/script
	go test ./src -run TestScript -count=1 -v

regression-report: ## List each regression script and its result
	$(SECTION) "regression scripts (src/testdata/script)"
	@go test ./src -run TestScript -count=1 -v 2>&1 | \
		awk '/^ *--- (PASS|FAIL|SKIP): TestScript\// { printf "    %s %s\n", $$2, $$3 }'

lint: ## Run golangci-lint, check that go.mod is tidy and that dashapitest stays out of the binary
	$(SECTION) "golangci-lint"
	$(GOLANGCI_LINT) run ./...
	$(SECTION) "go.mod is tidy"
	go mod tidy -diff
	$(SECTION) "dashapitest stays out of the binary"
	test -z "$$(go list -deps ./src | grep dashapitest)"

vuln: ## Check deps and the local Go's standard library for known vulnerabilities
	$(SECTION) "govulncheck"
	$(GOVULNCHECK) ./...

fmt: ## Format the code
	$(GOLANGCI_LINT) fmt ./...

fuzz: ## Fuzz the load_url policy for 60 s
	go test ./src/internal/dash -run '^$$' -fuzz FuzzCheck -fuzztime 60s

# --numeric-owner keeps the builder's user and group names out of the archives
# (bsdtar and GNU tar both accept it); --no-xattrs and COPYFILE_DISABLE keep
# macOS metadata out.
dist: ## Build release archives and checksums.txt into dist/
	@rm -rf $(DIST)
	@mkdir -p $(DIST)
	@set -e; for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; \
		name=$(BINARY)_$(VERSION)_$${os}_$${arch}; \
		echo "build $$name"; \
		mkdir $(DIST)/$$name; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build $(RELEASE_FLAGS) \
			-o $(DIST)/$$name/$(BINARY) $(PKG); \
		cp LICENSE README.md $(DIST)/$$name/; \
		COPYFILE_DISABLE=1 tar --no-xattrs --numeric-owner -C $(DIST) -czf $(DIST)/$$name.tar.gz $$name; \
		rm -rf $(DIST)/$$name; \
	done
	cd $(DIST) && $(SHA256) *.tar.gz > checksums.txt

publish: ## Upload dist/ to a GitHub release for the tag at HEAD
	@set -e; \
	if [ -n "$$(git status --porcelain)" ]; then \
		echo "publish: commit or stash changes first" >&2; exit 1; \
	fi; \
	tag=$$(git describe --tags --exact-match --match 'v[0-9]*' 2>/dev/null) || { \
		echo "publish: HEAD has no v* tag; run: git tag v1.2.3 && git push origin v1.2.3" >&2; exit 1; }; \
	if [ "$$tag" != "v$(VERSION)" ]; then \
		echo "publish: VERSION=$(VERSION) does not match tag $$tag" >&2; exit 1; \
	fi
	$(MAKE) --no-print-directory test vuln dist
	gh release create v$(VERSION) --verify-tag --generate-notes \
		$(DIST)/*.tar.gz $(DIST)/checksums.txt

clean: ## Remove build output
	rm -rf $(BINARY) $(DIST) $(COVERAGE_FILE)

help: ## List targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-z]+:.*## / {if (n++) print ""; printf "  %-8s %s\n", $$1, $$2}' $(MAKEFILE_LIST)
