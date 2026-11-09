# omi-test-station — Omi CV1 Manufacturing Test Station
#
# Separate binaries per phase (same CLI as omi-fwkit):
#   omi-fct, omi-rf, omi-acoustic, omi-slt, omi-system

VERSION ?= $(shell cat version.txt 2>/dev/null || echo "dev")
GOMOD   := omi-test-station
BUILDDIR := build

# Station identity — injected at build time via -ldflags
STATION_ID       ?=
STATION_LOCATION ?=
STATION_OPERATOR ?=
UPLOAD_URL       ?=
AGE_PUBLIC       ?=
AUTH_TOKEN       ?=
PROGRAM_ID       ?=
STATION_ONLY     ?=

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
  -X '$(GOMOD)/station.ProgramID=$(PROGRAM_ID)' \
  -X '$(GOMOD)/station.StationOnlyFlag=$(STATION_ONLY)'

.PHONY: build build-fct build-rf build-acoustic build-slt build-system \
        build-all clean setup doctor

# --- Build individual binaries ---

build-fct:
	@mkdir -p $(BUILDDIR)
	go build -ldflags "$(LDFLAGS)" -o $(BUILDDIR)/omi-fct ./cmd/omi-fct/
	@echo "Built: $(BUILDDIR)/omi-fct"

build-rf:
	@mkdir -p $(BUILDDIR)
	go build -ldflags "$(LDFLAGS)" -o $(BUILDDIR)/omi-rf ./cmd/omi-rf/
	@echo "Built: $(BUILDDIR)/omi-rf"

build-acoustic:
	@mkdir -p $(BUILDDIR)
	go build -ldflags "$(LDFLAGS)" -o $(BUILDDIR)/omi-acoustic ./cmd/omi-acoustic/
	@echo "Built: $(BUILDDIR)/omi-acoustic"

build-slt:
	@mkdir -p $(BUILDDIR)
	go build -ldflags "$(LDFLAGS)" -o $(BUILDDIR)/omi-slt ./cmd/omi-slt/
	@echo "Built: $(BUILDDIR)/omi-slt"

build-system:
	@mkdir -p $(BUILDDIR)
	go build -ldflags "$(LDFLAGS)" -o $(BUILDDIR)/omi-system ./cmd/omi-system/
	@echo "Built: $(BUILDDIR)/omi-system"

build-all: build-fct build-rf build-acoustic build-slt build-system
	@echo ""
	@echo "All binaries:"
	@ls -lh $(BUILDDIR)/omi-*

build: build-all

clean:
	rm -rf $(BUILDDIR)

setup:
	pip3 install -r requirements.txt
	go mod download

doctor:
	@echo "Checking Go builds..."
	@for phase in fct rf acoustic slt system; do \
		go build -o /dev/null ./cmd/omi-$$phase/ && echo "  omi-$$phase: OK" || echo "  omi-$$phase: FAIL"; \
	done
	@echo "Checking Python deps..."
	@python3 -c "import bleak; print('  bleak:', bleak.__version__)" 2>/dev/null || echo "  bleak: NOT INSTALLED"
	@python3 -c "import serial; print('  pyserial:', serial.__version__)" 2>/dev/null || echo "  pyserial: NOT INSTALLED"
	@echo "Checking tools..."
	@which nrfjprog >/dev/null 2>&1 && echo "  nrfjprog: OK" || echo "  nrfjprog: NOT FOUND"
	@which python3 >/dev/null 2>&1 && echo "  python3: OK" || echo "  python3: NOT FOUND"

# --- Firmware embedding ---
# UART phases (fct/rf/acoustic/slt): firmware hex embedded at build time
#   Copy merged.hex + merged_CPUNET.hex into cmd/omi-<phase>/embed/ before building.
#
# System phase: Python scripts + OTA firmware embedded at build time
#   Already in cmd/omi-system/embed/ — update with embed-system-firmware if needed.

embed-system-firmware:
	@echo "Embedding system test firmware..."
	cp -r firmware/* cmd/omi-system/embed/firmware/
	cp scripts/system/*.py cmd/omi-system/embed/scripts/
	cp scripts/shared/*.py cmd/omi-system/embed/scripts/
	cp scripts/slt/slt_ble_central.py cmd/omi-system/embed/scripts/
	@echo "Done."
