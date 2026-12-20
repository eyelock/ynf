# ynf: your named factory.
#   make help     this list
#   make deps     check the prerequisites (Go, and golangci-lint at the version in
#                 .golangci-lint-version, which CI reads too) and download the modules
#   make check    format, vet, the sandbox/seed lint pin, lint, tests with the race detector, and the coverage gate
#   make build    bin/ynf
#   make install  bin/ynf and its linux builds into $(INSTALL_DIR) (~/.ynf/bin, as ynh and ynm
#                 use ~/.ynh/bin and ~/.ynm/bin); put it on your PATH
#   make docs     serve the documentation at http://localhost:$(DOCS_PORT) (ctrl-c to stop)
#   make conformance  ynr conformance (ynr ADR-008) against ynf's own scenarios, offline; ynr must
#                 be on your PATH, at the version CI pins (YNR_VERSION in .github/workflows/ci.yml); with ynm
#                 on PATH too (YNM_VERSION in images/factory/versions.env) rule 13 runs as well
#   make fullchain  the full-chain check (.ynr/fullchain): a ynf step runs a ynh lane with the relay
#                 on, and what ynr serve ships is one trace with the run's records stamped; ynr and
#                 ynh must be on your PATH, at the versions CI pins (YNR_VERSION, YNH_VERSION)
#   make e2e      the factory acceptance test against the live sandbox (sandbox/Makefile)
#   make factory-image  ynf's factory image (ADR-009): ynh's image with ynf and ynm, at the
#                 versions in images/factory/versions.env, and this checkout's ynf. To try dev
#                 builds: YNH_SRC=<ynh checkout> builds its ynh in; YNM_SRC=<ynm checkout> builds
#                 its ynm (pnpm). FACTORY_IMAGE names it (default ynf-factory:dev).

# As ynh stamps its builds: a release tag when built exactly at one with nothing changed, otherwise
# dev-<branch>-<commit>, and -dirty with uncommitted changes. Releases are stamped by GoReleaser.
DEV_VERSION := dev-$(shell git rev-parse --abbrev-ref HEAD 2>/dev/null | tr '/' '-' || echo unknown)-$(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)$(shell git diff --quiet 2>/dev/null || echo '-dirty')
VERSION     ?= $(shell git diff --quiet 2>/dev/null && git describe --tags --exact-match 2>/dev/null || echo "$(DEV_VERSION)")
LDFLAGS     := -s -w -X github.com/eyelock/ynf.Version=$(VERSION)
INSTALL_DIR ?= $(HOME)/.ynf/bin
COVERAGE    ?= 80
DOCS_PORT   ?= 3100
CONFORMANCE_FORMAT ?= text

include images/factory/versions.env
# The golangci-lint release `lint`, CI and the sandbox agent image run. The one place it is pinned:
# CI reads the same file, and sandbox/Makefile passes it to the agent image build.
GOLANGCI_LINT_VERSION := $(shell cat .golangci-lint-version)
FACTORY_IMAGE ?= ynf-factory:dev
YNH_SRC       ?=
YNM_SRC       ?=

.PHONY: help deps docs check build install test cover lint vet fmt fmt-check conformance fullchain e2e calibrate clean factory-image

check: fmt-check vet seed-pin lint cover

help:
	@sed -n '2,/^$$/p' Makefile | sed -e 's/^# \{0,1\}//'

deps:
	@command -v go >/dev/null 2>&1 || { echo "Installing Go..."; brew install go; }
	@want="$(GOLANGCI_LINT_VERSION:v%=%)"; \
	golangci-lint version 2>/dev/null | grep -q "version $$want " || { \
	  echo "Installing golangci-lint $(GOLANGCI_LINT_VERSION)..."; \
	  go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) || exit 1; \
	  golangci-lint version 2>/dev/null | grep -q "version $$want " || { \
	    bindir=$$(go env GOBIN); bindir=$${bindir:-$$(go env GOPATH)/bin}; \
	    echo "deps: installed golangci-lint $(GOLANGCI_LINT_VERSION) in $$bindir, but the golangci-lint that runs is not it."; \
	    found=$$(command -v golangci-lint || true); \
	    if [ -n "$$found" ]; then echo "  first on PATH: $$found ($$(golangci-lint version 2>&1 | head -1))"; else echo "  no golangci-lint is on PATH"; fi; \
	    echo "  fix: put $$bindir first on PATH, or remove the other golangci-lint."; \
	    exit 1; }; }
	go mod download
	cd sandbox/e2e && go mod download
	@echo "All prerequisites installed."

# bin/ynf for this machine, plus static linux builds the docker executor runs as its egress proxy.
build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/ynf ./cmd/ynf
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/ynf-linux-arm64 ./cmd/ynf
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/ynf-linux-amd64 ./cmd/ynf

install: build
	@mkdir -p $(INSTALL_DIR)
	@# Copy to a temporary name, then rename over the old binary. Overwriting a binary in place
	@# keeps the same file, and on macOS the kernel's cached code-signature check for it can go
	@# stale: the next launch is killed with SIGKILL (exit 137) and no message. A rename puts a
	@# new file in place.
	@for f in ynf ynf-linux-arm64 ynf-linux-amd64; do \
	  cp bin/$$f $(INSTALL_DIR)/.$$f.tmp && mv -f $(INSTALL_DIR)/.$$f.tmp $(INSTALL_DIR)/$$f; \
	done
	@echo "installed ynf $(VERSION) to $(INSTALL_DIR)"

test:
	go test -race -count=1 ./...

seed-pin:
	@scripts/check-seed-pin.sh

cover:
	@scripts/coverage.sh $(COVERAGE)

lint:
	@golangci-lint version 2>/dev/null | grep -q "version $(GOLANGCI_LINT_VERSION:v%=%) " || { echo "lint: golangci-lint $(GOLANGCI_LINT_VERSION) is required (CI's version); run 'make deps'"; exit 1; }
	golangci-lint run ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

fmt-check:
	@out=$$(gofmt -l . | grep -v '^sandbox/seed/' || true); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

# docs/index.html loads docsify from a CDN, so a static server is all it needs.
docs:
	@echo "docs at http://localhost:$(DOCS_PORT) (ctrl-c to stop)"
	@python3 -m http.server $(DOCS_PORT) --directory docs

# ynr conformance runs .ynr/conformance.yaml against bin/ynf and the offline forge in .ynr/fakeforge,
# both first on the PATH for the run: no network, no model, and nothing of yours is touched.
conformance:
	@command -v ynr >/dev/null 2>&1 || { echo "ynr is not on your PATH: see docs/how-to/see-ynf-in-opentelemetry.md"; exit 1; }
	@go build -trimpath -ldflags "$(LDFLAGS)" -o bin/ynf ./cmd/ynf
	@go build -trimpath -o bin/fakeforge ./.ynr/fakeforge
	@PATH="$(CURDIR)/bin:$$PATH" ynr conformance --file .ynr/conformance.yaml --format $(CONFORMANCE_FORMAT)

# The full-chain check runs bin/ynf, ynr, ynh and ynr's stub vendor on a local repository and an
# offline forge, in a temporary directory with its own HOME: no network, no model, no docker.
fullchain:
	@for t in ynr ynh; do command -v $$t >/dev/null 2>&1 || { echo "$$t is not on your PATH: see docs/how-to/see-ynf-in-opentelemetry.md"; exit 1; }; done
	@go build -trimpath -ldflags "$(LDFLAGS)" -o bin/ynf ./cmd/ynf
	@go build -trimpath -o bin/fakeforge ./.ynr/fakeforge
	@go build -trimpath -o bin/fullchain ./.ynr/fullchain
	@PATH="$(CURDIR)/bin:$$PATH" fullchain

e2e:
	$(MAKE) -C sandbox e2e

calibrate:
	$(MAKE) -C sandbox calibrate

clean:
	rm -rf bin

# The factory image, for docker's architecture. Each tool is a release unless a checkout is given.
factory-image:
	@set -e; arch=$$(docker version --format '{{.Server.Arch}}'); ctx=$$(mktemp -d); \
	trap 'rm -rf "$$ctx"' EXIT; \
	cp images/factory/Dockerfile "$$ctx/"; mkdir -p "$$ctx/ynh" "$$ctx/ynm"; \
	echo "ynf $(VERSION) from this checkout"; \
	CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o "$$ctx/ynf-linux-$$arch" ./cmd/ynf; \
	if [ -n "$(YNH_SRC)" ]; then \
	  echo "ynh from $(YNH_SRC), over ghcr.io/eyelock/ynh:$(YNH_VERSION)"; \
	  (cd "$(YNH_SRC)" && CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -o "$$ctx/ynh/ynh" ./cmd/ynh); \
	else echo "ynh $(YNH_VERSION)"; fi; \
	if [ -n "$(YNM_SRC)" ]; then \
	  echo "ynm from $(YNM_SRC)"; \
	  (cd "$(YNM_SRC)" && pnpm -s build >/dev/null && node scripts/release/build-slim.mjs dev >/dev/null); \
	  tar -xzf "$(YNM_SRC)/dist-release/ynm_dev_slim.tar.gz" -C "$$ctx/ynm"; \
	else \
	  echo "ynm $(YNM_VERSION)"; \
	  gh release download v$(YNM_VERSION) -R eyelock/ynm -p 'ynm_$(YNM_VERSION)_slim.tar.gz' -D "$$ctx"; \
	  tar -xzf "$$ctx/ynm_$(YNM_VERSION)_slim.tar.gz" -C "$$ctx/ynm"; \
	fi; \
	docker build -q --build-arg YNH_BASE=ghcr.io/eyelock/ynh:$(YNH_VERSION) --build-arg YNF_VERSION=$(VERSION) -t $(FACTORY_IMAGE) "$$ctx" >/dev/null; \
	echo "built $(FACTORY_IMAGE):"; \
	docker run --rm --entrypoint sh $(FACTORY_IMAGE) -c 'printf "  ynf %s\n  ynh %s\n  ynm %s\n" "$$(ynf version)" "$$(ynh version)" "$$(ynm --version 2>/dev/null | tail -1)"'
