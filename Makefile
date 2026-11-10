GO              ?= go
LINTER          ?= golangci-lint
ALIGNER         ?= betteralign
RUMDL           ?= rumdl
VULNCHECK       ?= govulncheck
VULNCHECK_SOFT  ?= 0
BENCHSTAT       ?= benchstat
BENCH_COUNT     ?= 6
BENCH_REF       ?= bench_baseline.txt
FUZZ_TIME       ?= 20s
ASMGEN_REF      ?= ./internal/asmgen
ASMGEN_GO       = GOWORK=off $(GO) -C $(ASMGEN_REF)

.NOTPARALLEL:

.PHONY: check-fast check ci

check-fast: generate markdown-lint verify tidy vet align-fix lint-fix test
check: check-fast test-386 test-race vulncheck fuzz
ci: download tools-ci generate-check verify tidy-check vulncheck vet align lint test test-386

.PHONY: generate generate-check

generate:
	$(ASMGEN_GO) run . \
		-out ../../checksum_amd64.s -stubs ../../checksum_amd64.go -pkg lzss
	gofmt -w checksum_amd64.go

generate-check: generate
	git diff --exit-code -- checksum_amd64.s checksum_amd64.go

.PHONY: test test-386 test-race

test:
	$(GO) test ./...
	$(ASMGEN_GO) test ./...

test-386:
	GOARCH=386 $(GO) test -count=1 ./...

test-race:
	$(GO) test -race ./...

.PHONY: bench bench-fast bench-reset

bench:
	@tmp=$$(mktemp); \
	$(GO) test ./... -run=^$$ -bench 'Benchmark' -benchmem -count=$(BENCH_COUNT) | tee "$$tmp"; \
	if [ -f "$(BENCH_REF)" ]; then \
		$(BENCHSTAT) "$(BENCH_REF)" "$$tmp"; \
	else \
		cp "$$tmp" "$(BENCH_REF)" && echo "Baseline saved to $(BENCH_REF)"; \
	fi; \
	rm -f "$$tmp"

bench-fast:
	$(GO) test ./... -run=^$$ -bench 'Benchmark' -benchmem

bench-reset:
	rm -f "$(BENCH_REF)"

.PHONY: fuzz

fuzz:
	$(GO) test -run='^$$' -fuzz='^FuzzRoundTripAllPaths$$' -fuzztime=$(FUZZ_TIME) .
	$(GO) test -run='^$$' -fuzz='^FuzzDecodePathParity$$' -fuzztime=$(FUZZ_TIME) .

.PHONY: download verify vet tidy tidy-check fmt fmt-check vulncheck lint lint-fix lint-names align align-fix

download:
	$(GO) mod download
	$(ASMGEN_GO) mod download

verify:
	$(GO) mod verify
	$(ASMGEN_GO) mod verify

vet:
	$(GO) vet ./...
	$(ASMGEN_GO) vet ./...

tidy:
	$(GO) mod tidy
	$(ASMGEN_GO) mod tidy

tidy-check:
	@$(GO) mod tidy
	@$(ASMGEN_GO) mod tidy
	@test -z "$$(git status --porcelain -- go.mod go.sum $(ASMGEN_REF)/go.mod $(ASMGEN_REF)/go.sum)" || { \
		echo "go mod tidy: repository is not tidy"; \
		exit 1; \
	}

fmt:
	$(LINTER) fmt ./...
	cd $(ASMGEN_REF) && GOWORK=off $(LINTER) fmt ./...

fmt-check:
	$(LINTER) fmt --diff ./...
	cd $(ASMGEN_REF) && GOWORK=off $(LINTER) fmt --diff ./...

vulncheck:
	$(VULNCHECK) ./... $(if $(filter 1,$(VULNCHECK_SOFT)),|| test $$? -eq 3)
	cd $(ASMGEN_REF) && GOWORK=off $(VULNCHECK) ./... $(if $(filter 1,$(VULNCHECK_SOFT)),|| test $$? -eq 3)

lint: lint-names
	$(LINTER) run ./...
	cd $(ASMGEN_REF) && GOWORK=off $(LINTER) run ./...

lint-fix: fmt lint-names
	$(LINTER) run --fix --disable=goheader ./...
	cd $(ASMGEN_REF) && GOWORK=off $(LINTER) run --fix --disable=goheader ./...
	@git grep --untracked --exclude-standard -nE '^//.*(\^20\[|\^\()' -- '*.go'; test $$? -eq 1
	$(LINTER) run --enable-only=goheader ./...
	cd $(ASMGEN_REF) && GOWORK=off $(LINTER) run --enable-only=goheader ./...

lint-names:
	@if out=$$(git grep -nP '^(?!.*//\s*nolint:fname\b)\s*func\s+\w{65,}\(' -- '*.go'); then \
		printf '%s\n' 'Function names exceed 64 characters. Shorten them:' "$$out"; \
		exit 1; \
	else test $$? -eq 1; fi

align:
	$(ALIGNER) ./...
	cd $(ASMGEN_REF) && GOWORK=off $(ALIGNER) ./...

align-fix:
	$(ALIGNER) -apply ./... || { test $$? -eq 3 && $(ALIGNER) ./...; }
	cd $(ASMGEN_REF) && { GOWORK=off $(ALIGNER) -apply ./... || { test $$? -eq 3 && GOWORK=off $(ALIGNER) ./...; }; }

.PHONY: tools tools-ci tool-golangci-lint tool-betteralign tool-benchstat

tools: tool-golangci-lint tool-betteralign tool-govulncheck tool-benchstat
tools-ci: tool-golangci-lint tool-govulncheck tool-betteralign

tool-golangci-lint:
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest

tool-betteralign:
	$(GO) install github.com/dkorunic/betteralign/cmd/betteralign@latest

tool-govulncheck:
	$(GO) install golang.org/x/vuln/cmd/govulncheck@latest

tool-benchstat:
	$(GO) install golang.org/x/perf/cmd/benchstat@latest

.PHONY: markdown-lint markdown-fix

define run-rumdl
	@if command -v $(RUMDL) &>/dev/null; then \
		$(RUMDL) $(1); \
	else \
		echo "WARN: $(RUMDL) not found; skipping markdown lint."; \
		echo 'WARN: Install it https://github.com/rvben/rumdl'; \
	fi
endef

markdown-lint:
	$(call run-rumdl,check)

markdown-fix:
	$(call run-rumdl,check --fix)

.PHONY: release-notes

release-notes:
	@awk '\
	/^<!--/,/^-->/ { next } \
	/^## \[[0-9]+\.[0-9]+\.[0-9]+\]/ { if (found) exit; found=1; next } \
	found { \
		if (/^## \[/) { exit } \
		if (/^$$/) { flush(); print; next } \
		if (/^\* / || /^- /) { flush(); buf=$$0; next } \
		if (/^###/ || /^\[/) { flush(); print; next } \
		sub(/^[ \t]+/, ""); sub(/[ \t]+$$/, ""); \
		if (buf != "") { buf = buf " " $$0 } else { buf = $$0 } \
		next \
	} \
	function flush() { if (buf != "") { print buf; buf = "" } } \
	END { flush() } \
	' CHANGELOG.md
