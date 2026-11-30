# Example Makefile — copy to your product repo root
#
# Three-command workflow:
#   make dev PHASE=fct                    Build + run on hardware + report
#   make deploy PHASE=fct VERSION=v1.0.0  Push + platform build + test
#   make promote PHASE=fct                Publish draft to manufacturers

BINARY   = my-test-station
BUILDDIR = build
GOMOD    = $(shell go list -m)

# Phase mapping: PHASE=fct → binary=my-fct, build target=build-fct
PHASE    ?= fct
_BIN     = my-$(PHASE)
_BUILD   = build-$(PHASE)

# Build-time variables injected via ldflags
STATION_ID       ?= $(shell yq '.station.id' config.yaml 2>/dev/null || echo "DEV")
STATION_LOCATION ?= $(shell yq '.station.location' config.yaml 2>/dev/null || echo "local")
STATION_OPERATOR ?= $(shell yq '.station.operator' config.yaml 2>/dev/null || echo "dev")
BOARD_REV        ?= $(shell yq '.station.board_rev' config.yaml 2>/dev/null || echo "1.0")
GIT_SHA          := $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
VERSION          ?= $(shell yq ".build.phases.$(PHASE)" config.yaml 2>/dev/null || echo "0.0.0")

# ldflags target the SDK station package directly.
# Production repos may prefer the exports.go pattern: define vars in your own
# station/ package, target those with ldflags, and sync to SDK via init().
# See omi-test-station/station/exports.go for that approach.
LDFLAGS = -s -w \
  -X 'anf-station-sdk/station.StationID=$(STATION_ID)' \
  -X 'anf-station-sdk/station.StationLocation=$(STATION_LOCATION)' \
  -X 'anf-station-sdk/station.StationOperator=$(STATION_OPERATOR)' \
  -X 'anf-station-sdk/station.BoardRev=$(BOARD_REV)' \
  -X 'anf-station-sdk/station.GitSHA=$(GIT_SHA)' \
  -X 'anf-station-sdk/station.Version=$(VERSION)'

# --- Build targets ---

build-fct:
	go build -ldflags "$(LDFLAGS)" -o $(BUILDDIR)/$(_BIN) ./cmd/$(PHASE)/

build-all: build-fct
	@echo "All binaries built."

# --- Dev workflow ---

dev: $(_BUILD)
	@echo ""
	@echo "=== Running $(_BIN) ==="
	@$(BUILDDIR)/$(_BIN) run \
		$(if $(NO_FLASH),--no-flash,) \
		$(if $(NO_UPLOAD),--no-upload,)

# --- Diagnostics ---

doctor:
	@go build -o $(BUILDDIR)/$(_BIN) ./cmd/$(PHASE)/
	@$(BUILDDIR)/$(_BIN) doctor

describe:
	@go build -o $(BUILDDIR)/$(_BIN) ./cmd/$(PHASE)/
	@$(BUILDDIR)/$(_BIN) describe

# --- Platform deploy (customize for your CI/platform setup) ---

deploy:
	@test -n "$(PHASE)" || { echo "Usage: make deploy PHASE=fct VERSION=v1.0.0"; exit 1; }
	@test -n "$(VERSION)" || { echo "Usage: make deploy PHASE=fct VERSION=v1.0.0"; exit 1; }
	@echo "TODO: implement deploy for your platform"
	@echo "  Typical steps: git push → create release → trigger build → download → run"
	@echo "  See omi-test-station/Makefile for a full example."

promote:
	@test -n "$(PHASE)" || { echo "Usage: make promote PHASE=fct"; exit 1; }
	@echo "TODO: implement promote for your platform"
	@echo "  Publishes a draft release so manufacturers can download it."

# --- Checks ---

check:
	go build ./...
	go vet ./...
	go test ./...

.PHONY: build-fct build-all dev doctor describe deploy promote check
