VERSION := $(or $(shell git describe --tags --always --match 'v[0-9]*' 2>/dev/null | sed 's/^v//'),dev)
LDFLAGS := -X main.version=$(VERSION)

# Pinned once here. CI invokes these via `make vet`, `make staticcheck`,
# `make lint-strict`, and `make vulncheck` rather than duplicating the
# versioned commands in .github/workflows/test.yml, so local and CI can
# never drift apart.
STATICCHECK_VERSION := v0.8.1
GOLANGCI_LINT_VERSION := v2.12.2
GOVULNCHECK_VERSION := v1.7.0
MARKDOWNLINT_VERSION := 0.24.2
# ethos release 5.2.3 (commit 235729d48cf9), pinned by pseudo-version because
# ethos's module path is still github.com/punt-labs/ethos/v4 while its tags are
# v5.x, so `@v5.2.3` is rejected by the Go module resolver.
ETHOS_VERSION := v4.22.2-0.20261125225541-235729d48cf9
# The daemon's workers reach biff through mcp-proxy. It needs a newer Go than
# this module, so tools-mcp-proxy names its own toolchain.
MCP_PROXY_VERSION := v0.7.0
MCP_PROXY_GOTOOLCHAIN := go1.27.5

# Where `make install` puts beadle-email. Overridable so the install recipe can
# be tested against a scratch directory instead of the real ~/.local/bin.
INSTALL_DIR ?= $(HOME)/.local/bin

# install_bin SRC DEST: replace DEST by rename, never by writing into it.
# `cp` over an existing binary rewrites its inode, and on macOS the kernel's
# cached code signature for that inode then no longer matches, so the next
# launch is SIGKILLed (exit 137). Copy to a temp name in DEST's directory (same
# filesystem, so the rename is atomic), then mv -f onto DEST. No GNU-only flags:
# this runs on macOS and Linux.
define install_bin
staged=$$(mktemp "$(2).XXXXXX") && { cp "$(1)" "$$staged" && chmod 755 "$$staged" && mv -f "$$staged" "$(2)"; } || { rm -f "$$staged"; exit 1; }
endef

# golangci-lint's machine-wide cache replays results recorded at another
# worktree's paths (here, deleted worktrees), where path-based exclusions do not
# match, so lint-strict fails on findings this checkout does not have. Keep the
# cache per checkout; a caller-supplied GOLANGCI_LINT_CACHE still wins.
export GOLANGCI_LINT_CACHE ?= $(CURDIR)/.tmp/golangci-cache

# Pin the Go toolchain to the go.mod `toolchain` line for every `go`
# invocation. GOTOOLCHAIN=auto uses the NEWER of (host Go, go.mod directive),
# so a host running a Go release ahead of the pin (e.g. 1.27) would run the
# pinned analyzers (staticcheck, golangci-lint) under that newer Go — and they
# cannot decode its export-data format, crashing with "export data version N is
# greater than maximum supported version M". Forcing the pinned toolchain keeps
# the analyzers and the compiler that built the stdlib they read in lockstep,
# identically on every host and in CI.
export GOTOOLCHAIN := go1.26.12

# Every shell script in the repo, discovered by shebang rather than by
# extension or a hardcoded list: a script deployed under a literal binary
# name (scripts/beadle-sysreport, resolved by beadle-daemon's cli-runner
# whitelist against exactly that filename, no .sh suffix) still needs
# shellcheck, and an extension-only glob silently skips it -- along with
# any future extensionless script. `--cached` catches tracked scripts,
# `--others --exclude-standard` catches a new one that is not `git add`ed
# yet, and gitignored paths (.tmp/, node_modules/) stay out. Each
# candidate's first line is read and matched against a shell shebang (sh,
# bash, dash, zsh, ksh); the match anchors at end-of-line rather than using
# `\b` (a GNU grep extension a BSD grep lacks), so `#!/usr/bin/env python3`
# and the like are still correctly excluded. Assumes no spaces in script
# paths, which the shell standard forbids anyway.
#
# DISCOVER_SHELL_SCRIPTS is a shared pipeline stage, not inlined here,
# because it is also exercised directly by test-shell-discovery below: a
# candidate filename arrives at the inner shell as a genuine argv element
# ("$$@"), never spliced into the TEXT of the -c script, so a filename
# containing shell metacharacters (an embedded quote, a semicolon) cannot
# break out of quoting and execute. An earlier version used `xargs -I{}`,
# substituting each filename directly into the script string -- `git
# ls-files --others` includes untracked files, so a crafted filename in
# the working tree was enough to run arbitrary shell during `make check`.
# Both this variable and the test below must keep calling the identical
# command so a future edit to one cannot silently reintroduce the bug the
# test exists to catch.
define DISCOVER_SHELL_SCRIPTS
xargs -0 sh -c 'for f in "$$@"; do [ -f "$$f" ] || continue; \
	head -n1 "$$f" 2>/dev/null | grep -aqE "^#!.*(sh|bash|dash|zsh|ksh)$$" && printf "%s\n" "$$f"; \
done' _
endef

SHELL_SCRIPTS := $(shell git ls-files --cached --others --exclude-standard -z 2>/dev/null | $(DISCOVER_SHELL_SCRIPTS))

.PHONY: help lint lint-strict lint-shell test-shell-discovery test-install vet staticcheck vulncheck docs tools-ethos tools-mcp-proxy tools-beadle-email test test-integration check handoff-runtime-bundle handoff-runtime-inputs handoff-runtime-verify format build build-daemon install deploy-commands clean dist docker docker-push cover doctor prfaq clean-tex

help: ## Show available targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-12s %s\n", $$1, $$2}'

lint: lint-shell vet staticcheck ## Lint (gofmt + go vet + staticcheck + shellcheck)
	@test -z "$$(gofmt -s -l ./cmd/ ./internal/ 2>/dev/null)" || { echo "gofmt -s: these files need formatting:"; gofmt -s -l ./cmd/ ./internal/; exit 1; }

vet: ## Run go vet
	go vet ./...

# Offline snapshots use the same versioned commands, built and verified when
# packaging the runtime. A missing version must fail, not fall back to PATH.
go-tool = $(if $(ETHOS_HANDOFF_RUNTIME),"$(ETHOS_HANDOFF_RUNTIME)/go-tools/$(notdir $(1))",go run $(1))

staticcheck: ## Run staticcheck alone (also part of `lint`)
	$(call go-tool,honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION)) ./...

lint-strict: ## Lint (golangci-lint: errcheck, gosec, revive, gofumpt, ...)
	$(call go-tool,github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)) run ./...

vulncheck: ## Scan imports + call graph for known Go vulnerabilities
	$(call go-tool,golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)) \
	  $(if $(ETHOS_HANDOFF_RUNTIME),-db "file://$(ETHOS_HANDOFF_RUNTIME)/data/govulndb") ./...

lint-shell: test-shell-discovery test-install ## Lint every shell script in the repo (shellcheck)
	@command -v shellcheck >/dev/null 2>&1 || { echo "shellcheck not found — install it (apt install shellcheck / brew install shellcheck)"; exit 1; }
	@test -n "$(SHELL_SCRIPTS)" || { echo "lint-shell: discovered no shell scripts (by shebang) — 'git ls-files' returned nothing (not a git checkout?)"; exit 1; }
	shellcheck $(SHELL_SCRIPTS)

test-shell-discovery: ## Regression test: a malicious filename must not execute during shell-script discovery (beadle-qtei)
	@tmp=$$(mktemp -d) && trap 'rm -rf "$$tmp"' EXIT && \
	( cd "$$tmp" && git init -q && \
	  printf '#!/bin/sh\necho hi\n' > 'x";touch PWNED;"y' && \
	  chmod +x 'x";touch PWNED;"y' && \
	  git ls-files --cached --others --exclude-standard -z | $(DISCOVER_SHELL_SCRIPTS) > found.txt; \
	  test ! -e PWNED || { echo "test-shell-discovery: FAIL -- a crafted filename executed as shell text (PWNED created)"; exit 1; }; \
	  grep -qF 'x";touch PWNED;"y' found.txt || { echo "test-shell-discovery: FAIL -- the crafted-but-legitimate script was not discovered"; exit 1; } ) && \
	echo "test-shell-discovery: PASS"

docs: ## Lint markdown
	npx --yes markdownlint-cli2@$(MARKDOWNLINT_VERSION) "**/*.md" "#node_modules"

# LaTeX intermediate files to remove after compilation. prfaq.pdf itself is
# tracked (README's Working Backwards badge links to it); everything else
# here is a build artifact .gitignore already excludes.
LATEX_ARTIFACTS = *.aux *.log *.out *.bbl *.bcf *.blg *.run.xml *.fls \
                  *.fdb_latexmk *.synctex.gz *.toc \
                  docs/*.aux docs/*.log docs/*.out docs/*.bbl docs/*.bcf docs/*.blg \
                  docs/*.run.xml docs/*.fls docs/*.fdb_latexmk docs/*.synctex.gz \
                  docs/*.toc

TEX_FILES = prfaq.tex docs/architecture.tex docs/beadle-identity.tex docs/audit-beadle.tex docs/checklist.tex

prfaq: ## Compile .tex files to .pdf and clean intermediate artifacts
	@for f in $(TEX_FILES); do \
	  echo "Compiling $$f ..."; \
	  dir=$$(dirname "$$f"); base=$$(basename "$$f" .tex); \
	  rm -f "$$dir/$$base.pdf"; \
	  pdflatex -interaction=nonstopmode -halt-on-error -output-directory="$$dir" "$$f" > /dev/null 2>&1 \
	    || { echo "Error: $$f failed to compile (pdflatex)" >&2; exit 1; }; \
	  if [ -f "$$dir/$$base.bcf" ]; then \
	    command -v biber > /dev/null 2>&1 \
	      || { echo "Error: $$f uses biblatex but biber is not installed" >&2; exit 1; }; \
	    (cd "$$dir" && biber "$$base") > /dev/null 2>&1 \
	      || { echo "Error: $$f failed to resolve citations (biber)" >&2; exit 1; }; \
	    pdflatex -interaction=nonstopmode -halt-on-error -output-directory="$$dir" "$$f" > /dev/null 2>&1 \
	      || { echo "Error: $$f failed to compile (pdflatex, post-biber)" >&2; exit 1; }; \
	  fi; \
	  pdflatex -interaction=nonstopmode -halt-on-error -output-directory="$$dir" "$$f" > /dev/null 2>&1 \
	    || { echo "Error: $$f failed to compile (pdflatex, final pass)" >&2; exit 1; }; \
	  echo "  $$dir/$$base.pdf"; \
	done
	@rm -f $(LATEX_ARTIFACTS)

clean-tex: ## Remove LaTeX intermediate files
	@rm -f $(LATEX_ARTIFACTS)

TEST_ETHOS_BIN := $(CURDIR)/.tmp/bin

tools-ethos: ## Install the pinned test ethos without replacing the user's CLI
	mkdir -p "$(TEST_ETHOS_BIN)"
ifneq ($(ETHOS_HANDOFF_RUNTIME),)
	@tmp=$$(mktemp "$(TEST_ETHOS_BIN)/ethos.XXXXXX") && \
	  trap 'rm -f -- "$$tmp"' EXIT && \
	  install -m 0755 "$(ETHOS_HANDOFF_RUNTIME)/go-tools/ethos@$(ETHOS_VERSION)" "$$tmp" && \
	  mv -fT -- "$$tmp" "$(TEST_ETHOS_BIN)/ethos"
else
	GOBIN="$(TEST_ETHOS_BIN)" go install github.com/punt-labs/ethos/v4/cmd/ethos@$(ETHOS_VERSION)
endif

tools-mcp-proxy: ## Install the pinned test mcp-proxy without replacing the user's
	mkdir -p "$(TEST_ETHOS_BIN)"
ifneq ($(ETHOS_HANDOFF_RUNTIME),)
	@tmp=$$(mktemp "$(TEST_ETHOS_BIN)/mcp-proxy.XXXXXX") && \
	  trap 'rm -f -- "$$tmp"' EXIT && \
	  install -m 0755 "$(ETHOS_HANDOFF_RUNTIME)/go-tools/mcp-proxy@$(MCP_PROXY_VERSION)" "$$tmp" && \
	  mv -fT -- "$$tmp" "$(TEST_ETHOS_BIN)/mcp-proxy"
else
	GOTOOLCHAIN=$(MCP_PROXY_GOTOOLCHAIN) GOBIN="$(TEST_ETHOS_BIN)" \
	  go install github.com/punt-labs/mcp-proxy/cmd/mcp-proxy@$(MCP_PROXY_VERSION)
endif

# Per-checkout, not host-global: tools-beadle-email self-builds THIS
# checkout's own branch content, so its output directory must not be
# shared with any other checkout. $(CURDIR) (not a bare relative ".tmp/bin")
# because `go test` runs each package's test binary chdir'd into that
# package's own source directory, not the repo root -- a relative PATH
# entry would resolve against the WRONG directory inside the test
# subprocess. Gitignored already (.tmp/* in .gitignore); mkdir -p below
# creates it on demand.
BEADLE_EMAIL_BIN := $(CURDIR)/.tmp/bin

tools-beadle-email: ## Self-build this branch's beadle-email into BEADLE_EMAIL_BIN (same test)
	mkdir -p "$(BEADLE_EMAIL_BIN)"
	go build -ldflags="$(LDFLAGS)" -o "$(BEADLE_EMAIL_BIN)/beadle-email" ./cmd/beadle-email/

TEST_PREREQS := tools-ethos tools-mcp-proxy tools-beadle-email

define TEST_RUN
	PATH="$(BEADLE_EMAIL_BIN):$(TEST_ETHOS_BIN):$$PATH" $(1)
endef

test: $(TEST_PREREQS) ## Run tests with race detection
	$(call TEST_RUN,go test -race -count=1 ./...)

test-integration: $(TEST_PREREQS) ## Run integration tests (in-process IMAP/SMTP)
	$(call TEST_RUN,go test -race -count=1 -tags=integration ./...)

check: handoff-runtime-verify lint lint-strict vulncheck docs test ## Run all quality gates

handoff-runtime-inputs:
	@sha256sum go.mod go.sum && printf '%s\n' \
	  "$(GOTOOLCHAIN) $(STATICCHECK_VERSION) $(GOLANGCI_LINT_VERSION) $(GOVULNCHECK_VERSION) $(MARKDOWNLINT_VERSION) $(ETHOS_VERSION) $(MCP_PROXY_VERSION) $(MCP_PROXY_GOTOOLCHAIN)"

handoff-runtime-verify:
ifneq ($(ETHOS_HANDOFF_RUNTIME),)
	@inputs=$$($(MAKE) --no-print-directory --silent handoff-runtime-inputs) && \
	  printf '%s\n' "$$inputs" | cmp -s - "$(ETHOS_HANDOFF_RUNTIME)/inputs" || { \
	  echo 'Handoff runtime does not match go.mod, go.sum, or Makefile tool pins; build and pin a new bundle.' >&2; exit 1; }
endif

handoff-runtime-bundle: ## Build an Ethos offline runtime archive in .tmp/
	mkdir -p .tmp
	inputs=$$($(MAKE) --no-print-directory --silent handoff-runtime-inputs) && printf '%s\n' "$$inputs" | \
	  bash scripts/build-handoff-runtime.sh .tmp "$(MARKDOWNLINT_VERSION)" \
	  "$(MCP_PROXY_GOTOOLCHAIN)" github.com/punt-labs/mcp-proxy/cmd/mcp-proxy@$(MCP_PROXY_VERSION) \
	  honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) \
	  github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) \
	  golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) \
	  github.com/punt-labs/ethos/v4/cmd/ethos@$(ETHOS_VERSION)

format: ## Format code (golangci-lint fmt: gofumpt + goimports, matching lint-strict)
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) fmt ./...

build: ## Build beadle-email binary
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o beadle-email ./cmd/beadle-email/

build-daemon: ## Build beadle-daemon binary
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o beadle-daemon ./cmd/beadle-daemon/

install: build ## Build and install to ~/.local/bin
	mkdir -p "$(INSTALL_DIR)"
	@$(call install_bin,beadle-email,$(INSTALL_DIR)/beadle-email)

# Runs both installers -- this Makefile's install_bin macro and install.sh's own
# install_binary (via --install-local, no download) -- twice each, into a plain
# directory and one whose name contains a space. Then runs install.sh with a
# stub curl, which records its arguments and fails the checksum download, so
# the script stops before it installs anything.
test-install: ## Regression test: installs replace the binary by rename; install.sh downloads over HTTPS only
	@set -e; \
	mkdir -p "$(CURDIR)/.tmp"; \
	tmp=$$(mktemp -d "$(CURDIR)/.tmp/test-install.XXXXXX"); trap 'rm -rf "$$tmp"' EXIT; \
	via_make() { $(call install_bin,$$1,$$2); }; \
	via_script() { sh "$(CURDIR)/install.sh" --install-local "$$1" "$$2"; }; \
	check() { \
		installer=$$1; dir="$$tmp/$$2"; label="$$1 into '$$2'"; \
		mkdir -p "$$dir"; \
		printf 'one' > "$$dir/src"; \
		$$installer "$$dir/src" "$$dir/dest"; \
		before=$$(ls -i "$$dir/dest" | awk '{print $$1}'); \
		printf 'two' > "$$dir/src"; \
		$$installer "$$dir/src" "$$dir/dest"; \
		after=$$(ls -i "$$dir/dest" | awk '{print $$1}'); \
		test "$$before" != "$$after" || { echo "test-install: FAIL ($$label) -- second install reused inode $$before (written in place)"; exit 1; }; \
		test "$$(cat "$$dir/dest")" = "two" || { echo "test-install: FAIL ($$label) -- destination content not replaced"; exit 1; }; \
		test -x "$$dir/dest" || { echo "test-install: FAIL ($$label) -- destination not executable"; exit 1; }; \
		test "$$(ls "$$dir" | wc -l | tr -d ' ')" = "2" || { echo "test-install: FAIL ($$label) -- temp file left behind: $$(ls "$$dir")"; exit 1; }; \
		echo "test-install: ok ($$label)"; \
	}; \
	check via_make plain; \
	check via_make "sp ace"; \
	check via_script plain; \
	check via_script "sp ace"; \
	mkdir -p "$$tmp/stubs" "$$tmp/home"; \
	printf '#!/bin/sh\nexit 0\n' > "$$tmp/stubs/claude"; \
	printf '#!/bin/sh\necho "$$*" >> "$$CURL_LOG"\ncase "$$*" in *checksums.txt*) exit 22;; esac\n' > "$$tmp/stubs/curl"; \
	chmod 755 "$$tmp/stubs/claude" "$$tmp/stubs/curl"; \
	if HOME="$$tmp/home" CURL_LOG="$$tmp/curl.log" PATH="$$tmp/stubs:$$PATH" sh "$(CURDIR)/install.sh" > "$$tmp/out" 2>&1; then \
		echo "test-install: FAIL (downloads) -- install.sh continued without checksums"; cat "$$tmp/out"; exit 1; \
	fi; \
	test "$$(wc -l < "$$tmp/curl.log" | tr -d ' ')" = "2" || { echo "test-install: FAIL (downloads) -- expected 2 curl calls"; cat "$$tmp/out"; exit 1; }; \
	test "$$(grep -c -- '--proto =https ' "$$tmp/curl.log")" = "2" || { echo "test-install: FAIL (downloads) -- a download may follow a redirect to plain HTTP:"; cat "$$tmp/curl.log"; exit 1; }; \
	echo "test-install: ok (downloads are HTTPS only)"; \
	echo "test-install: PASS"

deploy-commands: ## Deploy commands to ~/.claude/commands/
	mkdir -p $(HOME)/.claude/commands
	@for f in plugin/commands/*.md; do \
		name=$$(basename "$$f"); \
		case "$$name" in *-dev.md) continue;; esac; \
		if [ ! -f "$(HOME)/.claude/commands/$$name" ] || ! diff -q "$$f" "$(HOME)/.claude/commands/$$name" >/dev/null 2>&1; then \
			cp "$$f" "$(HOME)/.claude/commands/$$name"; \
			echo "  deployed /$$( echo $$name | sed 's/\.md$$//')"; \
		fi; \
	done

clean: ## Remove build artifacts
	rm -f beadle-email beadle-daemon coverage.out
	rm -rf dist/

dist: clean ## Cross-compile for all platforms
	mkdir -p dist
	CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -ldflags="-s -w $(LDFLAGS)" -o dist/beadle-email-darwin-arm64 ./cmd/beadle-email/
	CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -ldflags="-s -w $(LDFLAGS)" -o dist/beadle-email-darwin-amd64 ./cmd/beadle-email/
	CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -ldflags="-s -w $(LDFLAGS)" -o dist/beadle-email-linux-arm64  ./cmd/beadle-email/
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -ldflags="-s -w $(LDFLAGS)" -o dist/beadle-email-linux-amd64  ./cmd/beadle-email/
	CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -ldflags="-s -w $(LDFLAGS)" -o dist/beadle-daemon-darwin-arm64 ./cmd/beadle-daemon/
	CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -ldflags="-s -w $(LDFLAGS)" -o dist/beadle-daemon-darwin-amd64 ./cmd/beadle-daemon/
	CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -ldflags="-s -w $(LDFLAGS)" -o dist/beadle-daemon-linux-arm64  ./cmd/beadle-daemon/
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -ldflags="-s -w $(LDFLAGS)" -o dist/beadle-daemon-linux-amd64  ./cmd/beadle-daemon/
	cd dist && if command -v sha256sum >/dev/null 2>&1; then sha256sum beadle-email-darwin-arm64 beadle-email-darwin-amd64 beadle-email-linux-arm64 beadle-email-linux-amd64 beadle-daemon-darwin-arm64 beadle-daemon-darwin-amd64 beadle-daemon-linux-arm64 beadle-daemon-linux-amd64 > checksums.txt; else shasum -a 256 beadle-email-darwin-arm64 beadle-email-darwin-amd64 beadle-email-linux-arm64 beadle-email-linux-amd64 beadle-daemon-darwin-arm64 beadle-daemon-darwin-amd64 beadle-daemon-linux-arm64 beadle-daemon-linux-amd64 > checksums.txt; fi

docker: ## Build Docker image
	docker build --build-arg VERSION=$(VERSION) -t ghcr.io/punt-labs/beadle-email:latest .

docker-push: docker ## Push Docker image to ghcr.io
	docker push ghcr.io/punt-labs/beadle-email:latest

cover: $(TEST_PREREQS) ## Test with coverage report
	$(call TEST_RUN,go test -cover -coverprofile=coverage.out ./...)
	go tool cover -func=coverage.out

doctor: build ## Run beadle-email doctor
	./beadle-email doctor
