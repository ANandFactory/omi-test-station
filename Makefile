# omi-test-station — Unified Omi CV1 Manufacturing Test Station
#
# One binary: omi-station <phase> <command>
# Phases: fct, rf, acoustic, slt, system

VERSION ?= $(shell cat version.txt 2>/dev/null || echo "dev")
BINARY  := omi-station
GOMOD   := omi-test-station
BUILDDIR := build

# Station identity — injected at build time via -ldflags
STATION_ID       ?=
STATION_LOCATION ?=
STATION_OPERATOR ?=
UPLOAD_URL       ?=
AGE_PUBLIC       ?=
AUTH_TOKEN        ?=
PROGRAM_ID       ?=

LDFLAGS := -s -w \
  -X '$(GOMOD)/station.StationID=$(STATION_ID)' \
  -X '$(GOMOD)/station.StationLocation=$(STATION_LOCATION)' \
  -X '$(GOMOD)/station.StationOperator=$(STATION_OPERATOR)' \
  -X '$(GOMOD)/station.FwVersion=$(VERSION)' \
  -X '$(GOMOD)/station.BuildTime=$(shell date -u +%Y-%m-%dT%H:%M:%SZ)' \
  -X '$(GOMOD)/station.GitSHA=$(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)' \
  -X '$(GOMOD)/station.UploadURL=$(UPLOAD_URL)' \
  -X '$(GOMOD)/station.AgePublicKey=$(AGE_PUBLIC)' \
  -X '$(GOMOD)/station.AuthToken=$(AUTH_TOKEN)' \
  -X '$(GOMOD)/station.ProgramID=$(PROGRAM_ID)'

.PHONY: build clean setup doctor test

build:
	go build -ldflags "$(LDFLAGS)" -o $(BUILDDIR)/$(BINARY) ./cmd/omi-station/
	@echo "Built: $(BUILDDIR)/$(BINARY)"
	@ls -lh $(BUILDDIR)/$(BINARY)

clean:
	rm -rf $(BUILDDIR)

setup:
	pip3 install -r requirements.txt
	go mod download

doctor:
	@echo "Checking Go build..."
	go build -o /dev/null ./cmd/omi-station/
	@echo "  Go: OK"
	@echo "Checking Python deps..."
	@python3 -c "import bleak; print('  bleak:', bleak.__version__)" 2>/dev/null || echo "  bleak: NOT INSTALLED"
	@python3 -c "import serial; print('  pyserial:', serial.__version__)" 2>/dev/null || echo "  pyserial: NOT INSTALLED"
	@echo "Checking tools..."
	@which nrfjprog >/dev/null 2>&1 && echo "  nrfjprog: OK" || echo "  nrfjprog: NOT FOUND"
	@which python3 >/dev/null 2>&1 && echo "  python3: OK" || echo "  python3: NOT FOUND"

# --- Firmware embedding ---
# Copy phase-specific firmware into embed directory before building.
# UART phases: provide --app-hex/--net-hex at runtime, no embedding needed.
# System phase: firmware embedded at build time.

embed-system-firmware:
	@echo "Embedding system test firmware..."
	cp -r firmware/* cmd/omi-station/embed/firmware/
	cp scripts/system/*.py cmd/omi-station/embed/scripts/
	cp scripts/shared/*.py cmd/omi-station/embed/scripts/
	cp scripts/slt/slt_ble_central.py cmd/omi-station/embed/scripts/
	@echo "Done."
