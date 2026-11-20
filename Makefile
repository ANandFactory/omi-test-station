# omi-test-station — Omi CV1 Manufacturing Test Station
#
# Workflow:
#
#   1. Develop locally:
#      make dev PHASE=mfg                         Build + run + report (local)
#
#   2. Test via platform (release stays draft — manufacturers can't see it):
#      make deploy PHASE=mfg VERSION=v3.0.30      Push → build → test → report
#
#   3. After verifying the report, publish to manufacturers:
#      make promote PHASE=mfg                     Publish the draft release
#
# Phases: fct, rf, acoustic, slt, system, flash-golden, mfg (full pipeline)

CONFIG_FILE  := $(firstword $(wildcard config.yaml) config.yaml.example)
GOMOD        := omi-test-station
BUILDDIR     := build
OUTPUT_PATH  ?= $(ANF_OUTPUT_PATH)
GOOS         ?=
GOARCH       ?=

# GoCV/OpenCV support (board detection, camera alignment)
# Set GOCV=1 to build with OpenCV support: make local-build PHASE=fct GOCV=1
OPENCV4_PREFIX := $(shell brew --prefix opencv@4 2>/dev/null)
ifeq ($(GOCV),1)
  GO_TAGS       := -tags gocv
  export CGO_ENABLED=1
  export CGO_CPPFLAGS=-I$(OPENCV4_PREFIX)/include/opencv4
  export CGO_LDFLAGS=-L$(OPENCV4_PREFIX)/lib
else
  GO_TAGS       :=
endif

# Read per-phase version: $(call phase_ver,<phase>)
phase_ver = $(shell python3 -c "import yaml; print(yaml.safe_load(open('$(CONFIG_FILE)')).get('build',{}).get('phases',{}).get('$(1)','dev'))" 2>/dev/null || echo "dev")

# Companion app version + hash
COMPANION_VERSION := $(shell python3 -c "import yaml; print(yaml.safe_load(open('$(CONFIG_FILE)')).get('build',{}).get('companion_version','dev'))" 2>/dev/null || echo "dev")
COMPANION_APK     := station/embed/companion/omi-companion.apk
COMPANION_HASH    := $(shell shasum -a 256 $(COMPANION_APK) 2>/dev/null | cut -d' ' -f1)

# Read per-phase program ID: $(call program_id,<phase>)
program_id = $(shell python3 -Ic "import yaml; print(yaml.safe_load(open('$(CONFIG_FILE)')).get('platform',{}).get('programs',{}).get('$(1)',''))" 2>/dev/null)

# Read platform config: $(call platform,<field>)
platform = $(shell python3 -Ic "import yaml; print(yaml.safe_load(open('$(CONFIG_FILE)')).get('platform',{}).get('$(1)',''))" 2>/dev/null)

# Read station ID: $(call station_id,<name>)
station_id = $(shell python3 -Ic "import yaml; print(yaml.safe_load(open('$(CONFIG_FILE)')).get('platform',{}).get('stations',{}).get('$(1)',''))" 2>/dev/null)

# Station identity — injected at build time via -ldflags
# Defaults enable zero-friction local dev: `make dev PHASE=fct` just works.
# Override for production: make local-build PHASE=fct STATION_ID=FCT-SZ-01 ...
STATION_ID       ?= $(shell python3 -Ic "import yaml; print(yaml.safe_load(open('$(CONFIG_FILE)')).get('station',{}).get('id','DEV'))" 2>/dev/null || echo "DEV")
STATION_LOCATION ?= $(shell python3 -Ic "import yaml; print(yaml.safe_load(open('$(CONFIG_FILE)')).get('station',{}).get('location','local'))" 2>/dev/null || echo "local")
STATION_OPERATOR ?= $(shell python3 -Ic "import yaml; print(yaml.safe_load(open('$(CONFIG_FILE)')).get('station',{}).get('operator','dev'))" 2>/dev/null || echo "dev")
BOARD_REV        ?= $(shell python3 -Ic "import yaml; print(yaml.safe_load(open('$(CONFIG_FILE)')).get('station',{}).get('board_rev',''))" 2>/dev/null)
BUILD_MODE       ?=
ANF_BASE_URL           ?=
ANF_UPLOAD_URL         ?=
ANF_TOKEN              ?=
ANF_PUBLIC_KEY         ?=
ANF_BUILD_TIME         ?=
ANF_PRODUCT_ID         := $(or $(ANF_PRODUCT_ID),$(call platform,product_id))
ANF_PRODUCT_NAME       ?=
ANF_REVISION_ID        := $(or $(ANF_REVISION_ID),$(call platform,revision_id))
ANF_REVISION_NAME      ?=
ANF_PROGRAM_ID         ?=
ANF_PROGRAM_NAME       ?=
ANF_PROGRAM_VERSION    ?=
ANF_PROGRAM_RELEASE_ID ?=
ANF_STT_PROVIDER    ?= $(shell python3 -Ic "import yaml; print(yaml.safe_load(open('$(CONFIG_FILE)')).get('platform',{}).get('stt_provider',''))" 2>/dev/null)
ANF_VISION_PROVIDER ?= $(shell python3 -Ic "import yaml; print(yaml.safe_load(open('$(CONFIG_FILE)')).get('platform',{}).get('vision_provider',''))" 2>/dev/null)
ANF_STATION_UUID    ?= $(shell python3 -Ic "import yaml; print(yaml.safe_load(open('$(CONFIG_FILE)')).get('station',{}).get('platform_id',''))" 2>/dev/null)

# Platform mode: fail fast if required vars are missing
ifeq ($(BUILD_MODE),platform)
  $(if $(ANF_TOKEN),,$(error ANF_TOKEN required in platform mode))
  $(if $(ANF_PUBLIC_KEY),,$(error ANF_PUBLIC_KEY required in platform mode))
  $(if $(filter DEV,$(STATION_ID)),$(error STATION_ID cannot be DEV in platform mode),)
endif

BASE_LDFLAGS := -s -w \
  -X '$(GOMOD)/station.StationID=$(STATION_ID)' \
  -X '$(GOMOD)/station.StationLocation=$(STATION_LOCATION)' \
  -X '$(GOMOD)/station.StationOperator=$(STATION_OPERATOR)' \
  -X '$(GOMOD)/station.BoardRev=$(BOARD_REV)' \
  -X '$(GOMOD)/station.GitSHA=$(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)' \
  -X '$(GOMOD)/station.BuildMode=$(BUILD_MODE)' \
  -X '$(GOMOD)/station.ANFBaseURL=$(ANF_BASE_URL)' \
  -X '$(GOMOD)/station.ANFUploadURL=$(ANF_UPLOAD_URL)' \
  -X '$(GOMOD)/station.ANFToken=$(ANF_TOKEN)' \
  -X '$(GOMOD)/station.ANFPublicKey=$(ANF_PUBLIC_KEY)' \
  -X '$(GOMOD)/station.ANFBuildTime=$(ANF_BUILD_TIME)' \
  -X '$(GOMOD)/station.ANFProductID=$(ANF_PRODUCT_ID)' \
  -X '$(GOMOD)/station.ANFProductName=$(ANF_PRODUCT_NAME)' \
  -X '$(GOMOD)/station.ANFRevisionID=$(ANF_REVISION_ID)' \
  -X '$(GOMOD)/station.ANFRevisionName=$(ANF_REVISION_NAME)' \
  -X '$(GOMOD)/station.ANFProgramVersion=$(ANF_PROGRAM_VERSION)' \
  -X '$(GOMOD)/station.ANFProgramReleaseID=$(ANF_PROGRAM_RELEASE_ID)' \
  -X '$(GOMOD)/station.ANFSTTProvider=$(ANF_STT_PROVIDER)' \
  -X '$(GOMOD)/station.ANFVisionProvider=$(ANF_VISION_PROVIDER)' \
  -X '$(GOMOD)/station.ANFStationUUID=$(ANF_STATION_UUID)' \
  -X '$(GOMOD)/station.CompanionVersion=$(COMPANION_VERSION)'

ldflags_for = $(BASE_LDFLAGS) \
  -X '$(GOMOD)/station.ANFProgramID=$(if $(ANF_PROGRAM_ID),$(ANF_PROGRAM_ID),$(call program_id,$(1)))' \
  -X '$(GOMOD)/station.ANFProgramName=$(ANF_PROGRAM_NAME)' \
  -X '$(GOMOD)/station.Version=$(call phase_ver,$(1))'


.PHONY: help clean setup doctor mode dev deploy promote \
        companion-build companion-embed \
        local-build local-run local-build-all local-run-all local-doctor \
        build-provision build-fct build-rf build-acoustic build-slt build-system build-flash-golden \
        build-omi-1 build-all \
        run-provision run-fct run-rf run-acoustic run-slt run-system run-flash-golden run-all \
        embed-system-firmware update-golden-fw \
        platform-anf-package-provision platform-anf-package-fct platform-anf-package-rf \
        platform-anf-package-acoustic platform-anf-package-slt platform-anf-package-system \
        platform-anf-package-flash-golden platform-anf-package-omi-1 \
        firmware-build-fct firmware-build-rf firmware-build-acoustic firmware-build-slt firmware-build-all \
        platform-anf-status platform-anf-releases platform-anf-release platform-anf-release-all \
        platform-anf-push platform-anf-build platform-anf-download platform-anf-run \
        platform-anf-programs-sync platform-anf-pipeline platform-anf-upload platform-anf-full \
        platform-setup-builder \
        report-preview

# ============================================================================
#  Help
# ============================================================================

help:
	@echo "omi-test-station — Omi CV1 Manufacturing Test Station"
	@echo ""
	@echo "─── Workflow ───"
	@echo ""
	@echo "  1. Develop + test locally:"
	@echo "     make dev PHASE=mfg                         Build + run + generate report"
	@echo "     make dev PHASE=fct NO_FLASH=1              Re-run without flashing"
	@echo ""
	@echo "  2. Deploy to platform (creates draft — not visible to manufacturers):"
	@echo "     make deploy PHASE=mfg VERSION=v3.0.30      Push → build → test → report"
	@echo ""
	@echo "  3. After verifying the report, publish to manufacturers:"
	@echo "     make promote PHASE=mfg                     Publish the draft release"
	@echo ""
	@echo "  Phases: fct, rf, acoustic, slt, system, flash-golden, mfg (full pipeline)"
	@echo ""
	@echo "─── Status ───"
	@echo ""
	@echo "  make doctor                         Check prerequisites"
	@echo "  make mode                           Show current build mode + vars"
	@echo "  make platform-anf-status            Programs + latest releases"
	@echo "  make platform-anf-release PHASE=fct VERSION=v3.1.0"
	@echo "                                      Create + publish release"
	@echo "  make platform-anf-release-all VERSION=v3.1.0"
	@echo "                                      Release all phases"
	@echo "  make platform-anf-build PHASE=fct   Trigger build on platform"
	@echo "  make platform-anf-download PHASE=fct"
	@echo "                                      Download built binary"
	@echo "  make platform-anf-run PHASE=fct     Run downloaded binary"
	@echo "  make platform-anf-pipeline PHASE=fct VERSION=v3.1.0"
	@echo "                                      push → release → build → download → run"
	@echo "  make platform-setup-builder         Install cross-compile toolchains (all 3 OS)"
	@echo "  make platform-anf-programs-sync              Sync build configs to platform"
	@echo "  make platform-anf-upload RUN_DIR=runs/..."
	@echo "                                      Upload test results"
	@echo ""
	@echo "─── Report ───"
	@echo ""
	@echo "  make report-preview                 Preview ANF report from latest run"
	@echo "  make report-preview RUN_DIR=runs/..."
	@echo "                                      Preview ANF report from specific run"
	@echo ""
	@echo "─── Firmware ───"
	@echo ""
	@echo "  make firmware-build-fct             Build FCT test firmware + embed hex"
	@echo "  make firmware-build-all             Build all 4 test firmwares"
	@echo "  make update-golden-fw VERSION=3.0.18"
	@echo ""
	@echo "─── Other ───"
	@echo ""
	@echo "  make report-preview                 Render WATS report from latest run"
	@echo "  make companion-build                Build companion APK (requires VPS)"
	@echo "  make setup / make clean"

.DEFAULT_GOAL := help

# ============================================================================
#  dev / deploy / promote — the three commands you need
# ============================================================================
#
#  dev     — Build from local source, flash + run on hardware, render report.
#            Fastest iteration loop. No platform interaction.
#
#  deploy  — Push code to platform, create a DRAFT release, build on platform,
#            download the binary, run on hardware, render report.
#            The release stays draft — manufacturers cannot see or download it.
#            After verifying the report, run `make promote` to publish.
#
#  promote — Publish the latest draft release for a phase.
#            Only after this can manufacturers download the firmware.
#
# Phase-to-binary mapping: mfg → omi-1, everything else → omi-$(PHASE)

_BIN = $(if $(filter mfg,$(PHASE)),omi-1,omi-$(PHASE))
_BUILD = $(if $(filter mfg,$(PHASE)),build-omi-1,build-$(PHASE))

# dev: build locally + run on hardware + auto-generate WATS report
dev: $(_BUILD)
	@echo ""
	@echo "=== Running $(_BIN) ==="
	@$(BUILDDIR)/$(_BIN) run \
		$(if $(NO_FLASH),--no-flash,) \
		$(DEV_ARGS); \
	_rc=$$?; \
	$(MAKE) --no-print-directory report-preview || true; \
	exit $$_rc

# deploy: push → draft release → platform build → download → test on hardware
# Release stays DRAFT until you explicitly run `make promote`.
deploy:
	@test -n "$(PHASE)" || { echo "Usage: make deploy PHASE=mfg VERSION=v3.0.30"; exit 1; }
	@test -n "$(VERSION)" || { echo "Usage: make deploy PHASE=mfg VERSION=v3.0.30"; exit 1; }
	$(MAKE) platform-anf-push
	$(MAKE) platform-anf-release PHASE=$(PHASE) VERSION=$(VERSION)
	$(MAKE) platform-anf-build PHASE=$(PHASE)
	$(MAKE) platform-anf-download PHASE=$(PHASE)
	@echo ""
	@echo "=== Running platform binary on hardware ==="
	@$(MAKE) --no-print-directory platform-anf-run PHASE=$(PHASE); \
	_rc=$$?; \
	$(MAKE) --no-print-directory report-preview || true; \
	echo ""; \
	if [ $$_rc -eq 0 ]; then \
		echo "✓ Deploy complete — release is DRAFT (not visible to manufacturers)"; \
		echo "  To publish: make promote PHASE=$(PHASE)"; \
	else \
		echo "✗ Tests failed — release stays DRAFT"; \
		echo "  Fix issues and re-deploy, or delete the draft release"; \
	fi; \
	exit $$_rc

# promote: find the latest draft release for a phase and publish it.
# After this, manufacturers can download the firmware.
promote:
	@test -n "$(PHASE)" || { echo "Usage: make promote PHASE=mfg"; exit 1; }
	@pid=$(call program_id,$(PHASE)); \
	test -n "$$pid" || { echo "Unknown PHASE=$(PHASE)"; exit 1; }; \
	echo "=== Publishing latest draft for $(PHASE) ==="; \
	RID=$$($(ANF_CLI) releases latest "$$pid" --json 2>/dev/null \
		| python3 -Ic "import sys,json; d=json.load(sys.stdin); print(d['id']) if d.get('status')=='draft' else (print('No draft release — latest is already published (' + d.get('version','?') + ')') or exit(1))" 2>/dev/null); \
	if [ -z "$$RID" ]; then \
		echo "  Looking for any draft release..."; \
		RID=$$($(ANF_CLI) releases list "$$pid" --json 2>/dev/null \
			| python3 -Ic "import sys,json; rs=[r for r in json.load(sys.stdin) if r.get('status')=='draft']; print(rs[0]['id']) if rs else (print('No draft releases found') or exit(1))" 2>/dev/null); \
	fi; \
	test -n "$$RID" || { echo "  ERROR: No draft release found for $(PHASE)"; exit 1; }; \
	VER=$$($(ANF_CLI) releases get "$$RID" --json 2>/dev/null \
		| python3 -Ic "import sys,json; print(json.load(sys.stdin).get('version','?'))" 2>/dev/null); \
	echo "  Release: $$RID ($$VER)"; \
	$(ANF_CLI) releases publish "$$RID" && echo "  Published — manufacturers can now download $$VER"

# ============================================================================
#  Mode — show current build config
# ============================================================================

mode:
	@echo "=== Build Mode ==="
	@if [ -n "$(BUILD_MODE)" ]; then \
		echo "  Mode:     PLATFORM ($(BUILD_MODE))"; \
		echo "  Token:    $(if $(ANF_TOKEN),$(shell echo $(ANF_TOKEN) | cut -c1-8)...,MISSING)"; \
		echo "  Key:      $(if $(ANF_PUBLIC_KEY),set,MISSING)"; \
		echo "  Station:  $(STATION_ID)"; \
		echo "  Program:  $(ANF_PROGRAM_ID)"; \
	else \
		echo "  Mode:     LOCAL (dev)"; \
		echo "  Station:  $(STATION_ID)"; \
		echo "  Encrypt:  skipped"; \
		echo "  Upload:   skipped"; \
	fi

# ============================================================================
#  Companion App — Android companion for phone-based instruments
# ============================================================================

COMPANION_SRC := companion/android

companion-version:
	@echo "Companion app: v$(COMPANION_VERSION)"
	@echo "APK: $(COMPANION_APK)"
	@if [ -f "$(COMPANION_APK)" ]; then \
		echo "Size: $$(du -h $(COMPANION_APK) | cut -f1)"; \
		echo "Hash: $(COMPANION_HASH)"; \
	else \
		echo "APK not found — run 'make companion-build'"; \
	fi

companion-build:
	@echo "Building companion APK on VPS..."
	ssh vps 'rm -rf /tmp/companion-build && \
		git clone /home/claude/git/omi-test-station.git /tmp/companion-build/repo && \
		cd /tmp/companion-build/repo/companion/android && \
		JAVA_HOME=~/tools/jdk-21.0.6+7 ~/tools/gradle-8.5/bin/gradle wrapper && \
		ANDROID_HOME=~/Android/Sdk JAVA_HOME=~/tools/jdk-21.0.6+7 ./gradlew assembleDebug'
	scp vps:/tmp/companion-build/repo/companion/android/app/build/outputs/apk/debug/app-debug.apk $(COMPANION_SRC)/anandfactory-omi.apk
	@echo "Built: $(COMPANION_SRC)/anandfactory-omi.apk ($$(du -h $(COMPANION_SRC)/anandfactory-omi.apk | cut -f1))"
	$(MAKE) companion-embed

companion-embed:
	@mkdir -p station/embed/companion
	@cp $(COMPANION_SRC)/anandfactory-omi.apk $(COMPANION_APK)
	@echo "Embedded: $(COMPANION_APK)"
	@echo "  Version: $(COMPANION_VERSION)"
	@echo "  Hash:    $$(shasum -a 256 $(COMPANION_APK) | cut -d' ' -f1)"

# ============================================================================
#  local-* — dev mode aliases (PHASE= parameter)
# ============================================================================

PHASE ?= fct

local-doctor: doctor

local-build:
	$(MAKE) build-$(PHASE)

local-run:
	$(MAKE) run-$(PHASE)

local-build-all: build-all

local-run-all: run-all

# ============================================================================
#  Build (internal — use dev-build or dev-build-all)
# ============================================================================

build-provision:
	@mkdir -p $(BUILDDIR)
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,provision)" -o $(BUILDDIR)/omi-provision ./cmd/omi-provision/
	@echo "Built: $(BUILDDIR)/omi-provision (v$(call phase_ver,provision))"

build-fct:
	@mkdir -p $(BUILDDIR)
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,fct)" -o $(BUILDDIR)/omi-fct ./cmd/omi-fct/
	@echo "Built: $(BUILDDIR)/omi-fct (v$(call phase_ver,fct))"

build-rf:
	@mkdir -p $(BUILDDIR)
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,rf)" -o $(BUILDDIR)/omi-rf ./cmd/omi-rf/
	@echo "Built: $(BUILDDIR)/omi-rf (v$(call phase_ver,rf))"

build-acoustic:
	@mkdir -p $(BUILDDIR)
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,acoustic)" -o $(BUILDDIR)/omi-acoustic ./cmd/omi-acoustic/
	@echo "Built: $(BUILDDIR)/omi-acoustic (v$(call phase_ver,acoustic))"

build-slt:
	@mkdir -p $(BUILDDIR)
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,slt)" -o $(BUILDDIR)/omi-slt ./cmd/omi-slt/
	@echo "Built: $(BUILDDIR)/omi-slt (v$(call phase_ver,slt))"

build-system:
	@mkdir -p $(BUILDDIR)
	@SYS_APP_HEX=$$(find phases/system/embed/firmware/golden-base -name 'Omi_CV1_*.hex' ! -name '*CPUNET*' 2>/dev/null | head -1); \
	SYS_NET_HEX=$$(find phases/system/embed/firmware/golden-base -name '*_CPUNET.hex' 2>/dev/null | head -1); \
	SYS_APP_HASH=""; SYS_NET_HASH=""; \
	if [ -n "$$SYS_APP_HEX" ]; then SYS_APP_HASH=$$(sha256sum "$$SYS_APP_HEX" 2>/dev/null || shasum -a 256 "$$SYS_APP_HEX" 2>/dev/null); SYS_APP_HASH=$${SYS_APP_HASH%% *}; fi; \
	if [ -n "$$SYS_NET_HEX" ]; then SYS_NET_HASH=$$(sha256sum "$$SYS_NET_HEX" 2>/dev/null || shasum -a 256 "$$SYS_NET_HEX" 2>/dev/null); SYS_NET_HASH=$${SYS_NET_HASH%% *}; fi; \
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,system) \
	  -X '$(GOMOD)/station.AppHash=$$SYS_APP_HASH' \
	  -X '$(GOMOD)/station.NetHash=$$SYS_NET_HASH'" \
	  -o $(BUILDDIR)/omi-system ./cmd/omi-system/
	@echo "Built: $(BUILDDIR)/omi-system (v$(call phase_ver,system))"

build-flash-golden:
	@mkdir -p $(BUILDDIR)
	@FG_APP_HASH=$$(sha256sum phases/flashgolden/embed/merged.hex 2>/dev/null || shasum -a 256 phases/flashgolden/embed/merged.hex 2>/dev/null); \
	FG_APP_HASH=$${FG_APP_HASH%% *}; \
	FG_NET_HASH=$$(sha256sum phases/flashgolden/embed/merged_CPUNET.hex 2>/dev/null || shasum -a 256 phases/flashgolden/embed/merged_CPUNET.hex 2>/dev/null); \
	FG_NET_HASH=$${FG_NET_HASH%% *}; \
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,flash-golden) \
	  -X '$(GOMOD)/station.AppHash=$$FG_APP_HASH' \
	  -X '$(GOMOD)/station.NetHash=$$FG_NET_HASH'" \
	  -o $(BUILDDIR)/omi-flash-golden ./cmd/omi-flash-golden/
	@echo "Built: $(BUILDDIR)/omi-flash-golden (v$(call phase_ver,flash-golden))"

build-omi-1:
	@mkdir -p $(BUILDDIR)
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,mfg)" \
		-o $(BUILDDIR)/omi-1 ./cmd/omi-1/
	@echo "Built: $(BUILDDIR)/omi-1 (v$(call phase_ver,mfg))"

build-all: build-provision build-fct build-rf build-acoustic build-slt build-system build-flash-golden build-omi-1
	@echo ""
	@echo "All binaries:"
	@ls -lh $(BUILDDIR)/omi-*

build: build-all

# ============================================================================
#  Dev Run (build + run locally)
# ============================================================================
#
# Local builds auto-skip encrypt + upload (no platform credentials).
# To skip flash: make local-run PHASE=fct NO_FLASH=1

NO_FLASH  ?=
DEV_ARGS  ?=

define dev_run
	@echo ""
	@echo "=== Dev run: $(1) ==="
	$(MAKE) build-$(1)
	$(BUILDDIR)/omi-$(1) run \
		$(if $(NO_FLASH),--no-flash,) \
		$(DEV_ARGS)
endef

run-provision: build-provision
	@echo ""
	@echo "=== Dev run: provision ==="
	$(BUILDDIR)/omi-provision run $(DEV_ARGS)

run-fct:
	$(call dev_run,fct)

run-rf:
	$(call dev_run,rf)

run-acoustic:
	$(call dev_run,acoustic)

run-slt:
	$(call dev_run,slt)

run-system:
	$(call dev_run,system)

run-flash-golden:
	$(call dev_run,flash-golden)

run-all: run-provision run-fct run-rf run-acoustic run-slt run-system run-flash-golden
	@echo ""
	@echo "=== All 7 phases complete ==="

# ============================================================================
#  Setup / Doctor / Clean
# ============================================================================

clean:
	rm -rf $(BUILDDIR)

setup:
	pip3 install -r requirements.txt
	go mod download

doctor:
	@echo "Checking Go builds..."
	@for phase in provision fct rf acoustic slt system flash-golden; do \
		go build -o /dev/null ./cmd/omi-$$phase/ && echo "  omi-$$phase: OK" || echo "  omi-$$phase: FAIL"; \
	done
	@echo "Checking Python deps..."
	@python3 -c "import bleak; print('  bleak:', bleak.__version__)" 2>/dev/null || echo "  bleak: NOT INSTALLED"
	@python3 -c "import serial; print('  pyserial:', serial.__version__)" 2>/dev/null || echo "  pyserial: NOT INSTALLED"
	@echo "Checking tools..."
	@which nrfjprog >/dev/null 2>&1 && echo "  nrfjprog: OK" || echo "  nrfjprog: NOT FOUND"
	@which python3 >/dev/null 2>&1 && echo "  python3: OK" || echo "  python3: NOT FOUND"

# ============================================================================
#  Firmware Build from Submodules
# ============================================================================
#   make firmware-build-fct        Build FCT test firmware + embed hex
#   make firmware-build-rf         Build RF test firmware + embed hex
#   make firmware-build-acoustic   Build Acoustic test firmware + embed hex
#   make firmware-build-slt        Build SLT test firmware + embed hex
#   make firmware-build-all        Build all 4 test firmwares
#
# Prerequisites: NCS v2.9.0 + Zephyr SDK 0.16.8 (see firmware/omi-fct-firmware/Makefile doctor)
# Submodules: firmware/omi-{fct,rf,acoustic,slt}-firmware + firmware/omi-cv1-bsp

BSP_DIR_ABS := $(CURDIR)/firmware/omi-cv1-bsp
NCS_DIR_ABS := $(shell cd $(CURDIR)/../../omi/firmware/v2.9.0 2>/dev/null && pwd)

# Generic build rule: $(1)=phase name, $(2)=submodule dir
define fw_build_phase
firmware-build-$(1):
	@test -f "firmware/$(2)/Makefile" || { echo "ERROR: submodule not initialized — run: git submodule update --init"; exit 1; }
	@test -d "$$(NCS_DIR_ABS)" || { echo "ERROR: NCS SDK not found — set NCS_DIR or install at ../../omi/firmware/v2.9.0"; exit 1; }
	CMAKE_POLICY_VERSION_MINIMUM=3.5 $$(MAKE) -C firmware/$(2) build BSP_DIR=$$(BSP_DIR_ABS) NCS_DIR=$$(NCS_DIR_ABS)
	cp firmware/$(2)/build/merged.hex phases/$(1)/embed/merged.hex
	cp firmware/$(2)/build/merged_CPUNET.hex phases/$(1)/embed/merged_CPUNET.hex
	@echo ""
	@echo "=== $(1) firmware built and embedded ==="
	@ls -lh phases/$(1)/embed/merged.hex phases/$(1)/embed/merged_CPUNET.hex
endef

$(eval $(call fw_build_phase,fct,omi-fct-firmware))
$(eval $(call fw_build_phase,rf,omi-rf-firmware))
$(eval $(call fw_build_phase,acoustic,omi-acoustic-firmware))
$(eval $(call fw_build_phase,slt,omi-slt-firmware))

firmware-build-all: firmware-build-fct firmware-build-rf firmware-build-acoustic firmware-build-slt

# ============================================================================
#  Firmware Embedding
# ============================================================================
# Phase packages own their embeds under phases/<phase>/embed/.
# UART phases (fct/rf/acoustic/slt): firmware-build-<phase> copies hex there.
# System phase: update scripts/firmware in phases/system/embed/ directly.

embed-system-firmware:
	@echo "Embedding system test firmware..."
	cp -r firmware/* phases/system/embed/firmware/
	cp scripts/system/*.py phases/system/embed/scripts/
	cp scripts/shared/*.py phases/system/embed/scripts/
	cp scripts/slt/slt_ble_central.py phases/system/embed/scripts/
	@echo "Done."

# ============================================================================
#  Golden Firmware Management
# ============================================================================
#   make update-golden-fw VERSION=3.0.18
#   Copies hex files from firmware/golden-base/vVERSION/ into flash-golden embed/,
#   updates golden.json manifest with hashes.

GOLDEN_EMBED := phases/flashgolden/embed
GOLDEN_JSON  := $(GOLDEN_EMBED)/golden.json

update-golden-fw:
	@test -n "$(VERSION)" || { echo "Usage: make update-golden-fw VERSION=3.0.18"; exit 1; }
	@_src="firmware/golden-base/v$(VERSION)"; \
	test -d "$$_src" || { echo "ERROR: $$_src not found. Available:"; ls firmware/golden-base/; exit 1; }; \
	_app=""; _net=""; \
	for f in "$$_src"/Omi_CV1_v$(VERSION).hex "$$_src"/merged.hex; do \
		[ -f "$$f" ] && { _app="$$f"; break; }; \
	done; \
	for f in "$$_src"/Omi_CV1_v$(VERSION)_CPUNET.hex "$$_src"/merged_CPUNET.hex; do \
		[ -f "$$f" ] && { _net="$$f"; break; }; \
	done; \
	test -n "$$_app" || { echo "ERROR: no APP hex in $$_src"; exit 1; }; \
	test -n "$$_net" || { echo "ERROR: no NET hex in $$_src"; exit 1; }; \
	echo "=== Updating golden firmware to v$(VERSION) ==="; \
	echo "  Source:  $$_src"; \
	echo "  APP hex: $$(basename $$_app)"; \
	echo "  NET hex: $$(basename $$_net)"; \
	cp "$$_app" "$(GOLDEN_EMBED)/merged.hex"; \
	cp "$$_net" "$(GOLDEN_EMBED)/merged_CPUNET.hex"; \
	_ah=$$(sha256sum $(GOLDEN_EMBED)/merged.hex 2>/dev/null || shasum -a 256 $(GOLDEN_EMBED)/merged.hex); _ah=$${_ah%% *}; \
	_nh=$$(sha256sum $(GOLDEN_EMBED)/merged_CPUNET.hex 2>/dev/null || shasum -a 256 $(GOLDEN_EMBED)/merged_CPUNET.hex); _nh=$${_nh%% *}; \
	_app_name=$$(basename "$$_app"); \
	_net_name=$$(basename "$$_net"); \
	_today=$$(date -u +%Y-%m-%d); \
	printf '{\n  "firmware_version": "$(VERSION)",\n  "source": "firmware/golden-base/v$(VERSION)",\n  "app_hex": {\n    "file": "merged.hex",\n    "source_name": "%s",\n    "sha256": "%s"\n  },\n  "net_hex": {\n    "file": "merged_CPUNET.hex",\n    "source_name": "%s",\n    "sha256": "%s"\n  },\n  "updated_at": "%s"\n}\n' "$$_app_name" "$$_ah" "$$_net_name" "$$_nh" "$$_today" > $(GOLDEN_JSON); \
	echo "  APP sha256: $$_ah"; \
	echo "  NET sha256: $$_nh"; \
	echo "  Updated: $(GOLDEN_JSON)"; \
	echo "=== Golden firmware updated to v$(VERSION) ==="

# ============================================================================
#  Builder Setup (cross-compile toolchains for all 3 platforms)
# ============================================================================

platform-setup-builder:
	@scripts/builder/setup-cross-compile.sh --all

# ============================================================================
#  Platform Packaging (used by AF build server + local distribution)
# ============================================================================
#
#   Local:  make platform-anf-package-fct STATION_ID=HAL-MAC-01
#   Server: make platform-anf-package-fct OUTPUT_PATH=/tmp/out GOOS=darwin GOARCH=arm64

DISPLAY_NAMES := darwin-arm64=macOS-Apple-Silicon darwin-amd64=macOS-Intel \
                 linux-amd64=Linux-x64 linux-arm64=Linux-ARM64 \
                 windows-amd64=Windows-x64

os_display = $(or $(patsubst $(1)-$(2)=%,%,$(filter $(1)-$(2)=%,$(DISPLAY_NAMES))),$(1)-$(2))

# $(call do_build,cmd_path,binary_name,goos,goarch,phase_id)
define do_build
	$(eval _suffix := $(if $(filter windows,$(3)),.exe,))
	$(eval _display := $(call os_display,$(3),$(4)))
	$(eval _pver := $(call phase_ver,$(5)))
	$(eval _dirname := $(2)-$(_pver)-$(_display))
	$(eval _binname := $(2)$(_suffix))
	@echo "  Building $(_dirname)..."
	@_tmp=$$(mktemp -d) && \
	mkdir -p "$$_tmp/$(_dirname)/runs" && \
	_extra_ldflags=""; \
	if [ "$(5)" = "flash-golden" ] && [ -f phases/flashgolden/embed/merged.hex ]; then \
		_ah=$$(sha256sum phases/flashgolden/embed/merged.hex 2>/dev/null || shasum -a 256 phases/flashgolden/embed/merged.hex 2>/dev/null); _ah=$${_ah%% *}; \
		_nh=$$(sha256sum phases/flashgolden/embed/merged_CPUNET.hex 2>/dev/null || shasum -a 256 phases/flashgolden/embed/merged_CPUNET.hex 2>/dev/null); _nh=$${_nh%% *}; \
		_extra_ldflags="-X '$(GOMOD)/station.AppHash=$$_ah' -X '$(GOMOD)/station.NetHash=$$_nh'"; \
	fi; \
	if [ "$(5)" = "system" ]; then \
		_sys_app=$$(find phases/system/embed/firmware/golden-base -name 'Omi_CV1_*.hex' ! -name '*CPUNET*' 2>/dev/null | head -1); \
		_sys_net=$$(find phases/system/embed/firmware/golden-base -name '*_CPUNET.hex' 2>/dev/null | head -1); \
		if [ -n "$$_sys_app" ]; then _ah=$$(sha256sum "$$_sys_app" 2>/dev/null || shasum -a 256 "$$_sys_app" 2>/dev/null); _ah=$${_ah%% *}; \
		  if [ -n "$$_sys_net" ]; then _nh=$$(sha256sum "$$_sys_net" 2>/dev/null || shasum -a 256 "$$_sys_net" 2>/dev/null); _nh=$${_nh%% *}; fi; \
		  _extra_ldflags="-X '$(GOMOD)/station.AppHash=$$_ah' -X '$(GOMOD)/station.NetHash=$$_nh'"; \
		fi; \
	fi; \
	_cgo=0; _cc=""; _cgo_flags=""; _tags=""; _strip=""; \
	_host_os=$$(go env GOHOSTOS); _host_arch=$$(go env GOHOSTARCH); \
	_setup="$(CURDIR)/scripts/builder/setup-cross-compile.sh"; \
	if [ "$(3)" = "$$_host_os" ] && [ "$(4)" = "$$_host_arch" ]; then \
		if ! pkg-config --exists opus 2>/dev/null && [ -x "$$_setup" ]; then \
			echo "    Auto-installing libopus for native build..."; \
			"$$_setup" --linux 2>&1 | sed 's/^/    /'; \
		fi; \
		if pkg-config --exists opus 2>/dev/null; then \
			_cgo=1; _tags="-tags nolibopusfile"; echo "    (CGO enabled — native build with libopus)"; \
		fi; \
	elif [ "$(3)" = "windows" ] && [ "$(4)" = "amd64" ]; then \
		if { ! which x86_64-w64-mingw32-gcc >/dev/null 2>&1 || [ ! -f /opt/opus-mingw64/lib/libopus.a ]; } && [ -x "$$_setup" ]; then \
			echo "    Auto-installing Windows cross-compile deps..."; \
			"$$_setup" --windows 2>&1 | sed 's/^/    /'; \
		fi; \
		if which x86_64-w64-mingw32-gcc >/dev/null 2>&1 && [ -f /opt/opus-mingw64/lib/libopus.a ]; then \
			_cgo=1; _cc="CC=x86_64-w64-mingw32-gcc"; \
			_cgo_flags="PKG_CONFIG_PATH=/opt/opus-mingw64/lib/pkgconfig"; \
			_tags="-tags nolibopusfile"; \
			echo "    (CGO enabled — mingw cross-compile with static libopus)"; \
		fi; \
	elif [ "$(3)" = "darwin" ] && [ "$(4)" = "arm64" ]; then \
		if { ! which zig-cc-darwin-arm64 >/dev/null 2>&1 || [ ! -f /opt/opus-darwin-arm64/lib/libopus.a ] || [ ! -d /opt/macos-sdk/System/Library/Frameworks ]; } && [ -x "$$_setup" ]; then \
			echo "    Auto-installing macOS cross-compile deps..."; \
			"$$_setup" --darwin 2>&1 | sed 's/^/    /'; \
		fi; \
		if which zig-cc-darwin-arm64 >/dev/null 2>&1 && [ -f /opt/opus-darwin-arm64/lib/libopus.a ] && [ -d /opt/macos-sdk/System/Library/Frameworks ]; then \
			_cgo=1; _cc="CC=zig-cc-darwin-arm64"; \
			_cgo_flags="PKG_CONFIG_PATH=/opt/opus-darwin-arm64/lib/pkgconfig"; \
			_tags="-tags nolibopusfile"; _strip="-s -w"; \
			echo "    (CGO enabled — zig cross-compile for macOS with static libopus)"; \
		fi; \
	fi; \
	env $$_cc $$_cgo_flags GOOS=$(3) GOARCH=$(4) CGO_ENABLED=$$_cgo \
	go build $$_tags -ldflags "$$_strip $(call ldflags_for,$(5)) $$_extra_ldflags" \
		-o "$$_tmp/$(_dirname)/$(_binname)" $(1) && \
	printf 'Omi CV1 — %s\nVersion: v%s\n\nSetup (macOS only — run once after download):\n  xattr -cr %s\n  chmod +x %s\n\nQuick start:\n  ./%s doctor\n  ./%s run\n' \
		"$(2)" "$(_pver)" "$(_binname)" "$(_binname)" "$(_binname)" "$(_binname)" \
		> "$$_tmp/$(_dirname)/README.txt" && \
	if [ -n "$(OUTPUT_PATH)" ]; then \
		(cd "$$_tmp" && zip -rq "$(_dirname).zip" "$(_dirname)") && \
		mv "$$_tmp/$(_dirname).zip" "$(OUTPUT_PATH)" && \
		echo "  Built: $(OUTPUT_PATH)"; \
	else \
		(cd "$$_tmp" && zip -rq "$(_dirname).zip" "$(_dirname)") && \
		mv "$$_tmp/$(_dirname).zip" "$(BUILDDIR)/$(_dirname).zip" && \
		echo "  Built: $(BUILDDIR)/$(_dirname).zip"; \
	fi && \
	rm -rf "$$_tmp"
endef

# $(call package_phase,cmd_path,binary_name,phase_id)
define package_phase
	@echo "=== Packaging $(2) v$(call phase_ver,$(3)) ==="
	@echo "  Station: $(STATION_ID)"
	@echo "  Mode: $(or $(BUILD_MODE),local)"
	@echo ""
	@mkdir -p $(BUILDDIR)
	$(if $(and $(GOOS),$(GOARCH)), \
		$(call do_build,$(1),$(2),$(GOOS),$(GOARCH),$(3)), \
		$(call do_build,$(1),$(2),darwin,arm64,$(3)) \
		$(call do_build,$(1),$(2),linux,amd64,$(3)) \
		$(call do_build,$(1),$(2),windows,amd64,$(3)))
endef

platform-anf-package-provision:
	$(call package_phase,./cmd/omi-provision,omi-provision,provision)

platform-anf-package-fct:
	$(call package_phase,./cmd/omi-fct,omi-fct,fct)

platform-anf-package-rf:
	$(call package_phase,./cmd/omi-rf,omi-rf,rf)

platform-anf-package-acoustic:
	$(call package_phase,./cmd/omi-acoustic,omi-acoustic,acoustic)

platform-anf-package-slt:
	$(call package_phase,./cmd/omi-slt,omi-slt,slt)

platform-anf-package-system:
	$(call package_phase,./cmd/omi-system,omi-system,system)

platform-anf-package-flash-golden:
	$(call package_phase,./cmd/omi-flash-golden,omi-flash-golden,flash-golden)

platform-anf-package-omi-1:
	$(call package_phase,./cmd/omi-1,omi-1,mfg)

# ============================================================================
#  ANF Platform (AnandFactory) — internal building blocks
# ============================================================================
#
# You normally don't need these directly — use `make deploy` and `make promote`.
# These targets are the individual steps that deploy orchestrates.
#
# All config lives in config.yaml (platform, versions, station, instruments).
# Builder injects all ANF_* env vars automatically.
#
# Individual steps (for debugging or advanced use):
#   make platform-anf-push                                Push code to VPS
#   make platform-anf-release PHASE=mfg VERSION=v3.0.30   Create draft release
#   make platform-anf-build PHASE=mfg                     Build on platform
#   make platform-anf-download PHASE=mfg                   Download built binary
#   make platform-anf-run PHASE=mfg                        Run on hardware
#   make platform-anf-status                               Show all programs + latest releases
#   make platform-anf-programs-sync                        Sync build configs to platform

ANF_CLI       := $(HOME)/bin/anandfactory
ANF_REVISION  := $(call platform,revision_id)
ANF_REPO      := $(call platform,repo_url)
ANF_REF       := $(call platform,repo_ref)
ANF_VPS_BARE  := /home/claude/git/omi-test-station.git
ANF_DL_DIR    := $(BUILDDIR)/downloads
TARGET_OS     ?= darwin-arm64
STATION       ?= hal
ANF_STATION   := $(call station_id,$(STATION))
ANF_ORG       := $(if $(filter hal,$(STATION)),andf,gettop)

# Standard phases (excludes mfg — separate binary)
ANF_PHASES    := provision fct rf acoustic slt system flash-golden

# Build command — builder injects all ANF_* env vars.
# Only BUILD_MODE is explicit (our decision); everything else from env.
ANF_BUILD_CMD     = make platform-anf-package-$(1) BUILD_MODE=platform
ANF_BUILD_CMD_MFG = make platform-anf-package-omi-1 BUILD_MODE=platform

platform-anf-status:
	@echo "=== Omi CV1 — AnandFactory Programs ==="
	@echo ""
	@printf "  %-14s %-38s %-10s %s\n" "PHASE" "PROGRAM_ID" "LATEST" "STATUS"
	@printf "  %-14s %-38s %-10s %s\n" "-----" "----------" "------" "------"
	@for phase in $(ANF_PHASES) mfg; do \
		pid=$$(python3 -Ic "import yaml; print(yaml.safe_load(open('$(CONFIG_FILE)')).get('platform',{}).get('programs',{}).get('$$phase',''))" 2>/dev/null); \
		if [ -z "$$pid" ]; then \
			printf "  %-14s %-38s %-10s %s\n" "$$phase" "(not registered)" "—" "—"; \
			continue; \
		fi; \
		info=$$($(ANF_CLI) releases latest "$$pid" --json 2>/dev/null \
			| python3 -Ic "import sys,json; d=json.load(sys.stdin); print(d.get('version','—') + ' ' + d.get('status','—'))" 2>/dev/null \
			|| echo "— —"); \
		ver=$$(echo "$$info" | cut -d' ' -f1); \
		st=$$(echo "$$info" | cut -d' ' -f2); \
		printf "  %-14s %-38s %-10s %s\n" "$$phase" "$$pid" "$$ver" "$$st"; \
	done
	@echo ""
	@echo "  Station ($(STATION)): $(ANF_STATION)"
	@echo "  Platform: https://platform.anandfactory.com/#revisions/$(ANF_REVISION)"

platform-anf-releases:
	@pid=$(call program_id,$(PHASE)); \
	test -n "$$pid" || { echo "Usage: make platform-anf-releases PHASE=fct"; exit 1; }; \
	echo "=== Releases for $(PHASE) ($$pid) ==="; \
	$(ANF_CLI) releases list "$$pid"

# Creates a draft release — not visible to manufacturers until `make promote`.
platform-anf-release:
	@test -n "$(VERSION)" || { echo "Usage: make platform-anf-release PHASE=fct VERSION=v3.0.0"; exit 1; }
	@pid=$(call program_id,$(PHASE)); \
	test -n "$$pid" || { echo "Unknown PHASE=$(PHASE)"; exit 1; }; \
	echo "=== Releasing $(PHASE) $(VERSION) ==="; \
	REF=$$(ssh vps "cd $(ANF_VPS_BARE) && git rev-parse refs/heads/main" 2>/dev/null); \
	test -n "$$REF" || { echo "  ERROR: cannot resolve HEAD on VPS — push first"; exit 1; }; \
	echo "  Commit: $$REF"; \
	RID=$$($(ANF_CLI) releases create "$$pid" "$(VERSION)" build_ref="$$REF" $(if $(NOTES),notes="$(NOTES)",) 2>&1 \
		| python3 -Ic "import sys,json; print(json.load(sys.stdin)['id'])" 2>/dev/null); \
	test -n "$$RID" || { echo "  ERROR: Create failed (exists?)"; exit 1; }; \
	echo "  Release: $$RID (draft)"

platform-anf-release-all:
	@test -n "$(VERSION)" || { echo "Usage: make platform-anf-release-all VERSION=v3.0.0"; exit 1; }
	@REF=$$(ssh vps "cd $(ANF_VPS_BARE) && git rev-parse refs/heads/main" 2>/dev/null); \
	test -n "$$REF" || { echo "ERROR: cannot resolve HEAD on VPS — push first"; exit 1; }; \
	echo "Commit: $$REF"; \
	for phase in $(ANF_PHASES); do \
		echo ""; echo "=== Releasing $$phase $(VERSION) ==="; \
		pid=$$(python3 -Ic "import yaml; print(yaml.safe_load(open('$(CONFIG_FILE)'))['platform']['programs']['$$phase'])" 2>/dev/null); \
		RID=$$($(ANF_CLI) releases create "$$pid" "$(VERSION)" build_ref="$$REF" 2>&1 \
			| python3 -Ic "import sys,json; print(json.load(sys.stdin)['id'])" 2>/dev/null); \
		test -n "$$RID" || { echo "  Skipped (exists?)"; continue; }; \
		echo "  $$phase: $$RID (draft)"; \
	done
	@echo ""; echo "=== All phases released: $(VERSION) ==="

platform-anf-push:
	@echo "=== Pushing to VPS ==="
	@git push origin main --tags 2>&1 | sed 's/^/  /'

platform-anf-build:
	@pid=$(call program_id,$(PHASE)); \
	test -n "$$pid" || { echo "Unknown PHASE=$(PHASE)"; exit 1; }; \
	echo "=== Building $(PHASE) on $(STATION) ($(TARGET_OS)) ==="; \
	$(ANF_CLI) --org $(ANF_ORG) stations build "$(ANF_STATION)" "$(TARGET_OS)" --program "$$pid" \
		&& echo "  Done." || { echo "  FAILED"; exit 1; }

platform-anf-download:
	@mkdir -p $(ANF_DL_DIR)
	@pid=$(call program_id,$(PHASE)); \
	test -n "$$pid" || { echo "Unknown PHASE=$(PHASE)"; exit 1; }; \
	echo "=== Downloading $(PHASE) ($(TARGET_OS)) ==="; \
	$(ANF_CLI) --org $(ANF_ORG) stations download "$(ANF_STATION)" "$(TARGET_OS)" --program "$$pid" 2>&1 | tail -1; \
	DL=$$(ls -t omi-*.zip station-*.zip 2>/dev/null | head -1); \
	test -n "$$DL" || { echo "  ERROR: no download — run platform-anf-build first"; exit 1; }; \
	mv -f "$$DL" $(ANF_DL_DIR)/$(PHASE)-$(TARGET_OS).zip \
		&& echo "  Saved: $(ANF_DL_DIR)/$(PHASE)-$(TARGET_OS).zip"

platform-anf-run:
	@ZIP="$$(pwd)/$(ANF_DL_DIR)/$(PHASE)-$(TARGET_OS).zip"; \
	test -f "$$ZIP" || { echo "No build. Run: make platform-anf-download PHASE=$(PHASE)"; exit 1; }; \
	DIR="$$(pwd)/$(ANF_DL_DIR)/run-$(PHASE)"; rm -rf "$$DIR"; \
	unzip -qo "$$ZIP" -d "$$DIR"; \
	BIN=$$(find "$$DIR" -name "omi-$(PHASE)" -o -name "omi-1" | head -1); \
	test -n "$$BIN" || { echo "ERROR: binary not found in $$ZIP"; exit 1; }; \
	chmod +x "$$BIN"; \
	echo "=== Running $$(basename $$BIN) ==="; \
	CONF="$$(pwd)/config.yaml"; \
	cd "$$(dirname $$BIN)" && OMI_CONFIG="$$CONF" "./$$(basename $$BIN)" run

platform-anf-full:
	@test -n "$(PHASE)" || { echo "Usage: make platform-anf-full PHASE=mfg VERSION=v3.0.10"; exit 1; }
	@test -n "$(VERSION)" || { echo "Usage: make platform-anf-full PHASE=mfg VERSION=v3.0.10"; exit 1; }
	$(MAKE) platform-anf-push
	$(MAKE) platform-anf-release PHASE=$(PHASE) VERSION=$(VERSION)
	$(MAKE) platform-anf-build PHASE=$(PHASE)
	$(MAKE) platform-anf-download PHASE=$(PHASE)
	$(MAKE) platform-anf-run PHASE=$(PHASE)

platform-anf-programs-sync:
	@echo "=== Syncing build configs to platform ==="
	@for phase in $(ANF_PHASES); do \
		pid=$$(python3 -Ic "import yaml; print(yaml.safe_load(open('$(CONFIG_FILE)'))['platform']['programs']['$$phase'])" 2>/dev/null); \
		echo "  $$phase ($$pid):"; \
		$(ANF_CLI) programs update "$$pid" \
			"repo_url=$(ANF_REPO)" "repo_ref=$(ANF_REF)" \
			"build_cmd=$(call ANF_BUILD_CMD,$$phase)" \
			2>&1 | sed 's/^/    /'; \
	done
	@pid=$(call program_id,mfg); \
	if [ -n "$$pid" ]; then \
		echo "  mfg ($$pid):"; \
		$(ANF_CLI) programs update "$$pid" \
			"repo_url=$(ANF_REPO)" "repo_ref=$(ANF_REF)" \
			"build_cmd=$(ANF_BUILD_CMD_MFG)" \
			2>&1 | sed 's/^/    /'; \
	fi
	@echo "  Done."

platform-anf-pipeline:
	@test -n "$(VERSION)" || { echo "Usage: make platform-anf-pipeline PHASE=fct VERSION=v3.0.0"; exit 1; }
	@echo "=== Pipeline: $(PHASE) $(VERSION) → $(STATION) ($(TARGET_OS)) ==="
	$(MAKE) platform-anf-push
	$(MAKE) platform-anf-release PHASE=$(PHASE) VERSION=$(VERSION)
	$(MAKE) platform-anf-build PHASE=$(PHASE)
	$(MAKE) platform-anf-download PHASE=$(PHASE)
	$(MAKE) platform-anf-run PHASE=$(PHASE)

RUN_DIR ?=

report-preview:
	@RD="$(or $(RUN_DIR),$(shell ls -dt runs/*/ 2>/dev/null | head -1))"; \
	test -n "$$RD" || { echo "No runs. Usage: make report-preview RUN_DIR=runs/..."; exit 1; }; \
	echo "=== Preview ANF report: $$RD ==="; \
	if [ ! -f "$$RD/system_results.json" ]; then \
		RF=$$(ls "$$RD"/*_results.json 2>/dev/null | head -1); \
		if [ -n "$$RF" ]; then \
			ln -sf "$$(basename $$RF)" "$$RD/system_results.json"; \
			echo "  (linked $$(basename $$RF) → system_results.json)"; \
		fi; \
	fi; \
	anandfactory reports render "$$RD"

platform-anf-upload:
	@RD="$(or $(RUN_DIR),$(shell ls -dt runs/*/ 2>/dev/null | head -1))"; \
	test -n "$$RD" || { echo "No runs. Usage: make platform-anf-upload RUN_DIR=runs/..."; exit 1; }; \
	MANIFEST="$$RD/manifest.json"; \
	RESULTS=$$(ls "$$RD"/*_results.json 2>/dev/null | head -1); \
	test -f "$$MANIFEST" || { echo "ERROR: $$MANIFEST not found"; exit 1; }; \
	test -n "$$RESULTS" || { echo "ERROR: no *_results.json in $$RD"; exit 1; }; \
	echo "=== Uploading: $$RD ==="; \
	$(ANF_CLI) --org gettop stations upload-run "$(ANF_STATION)" "$$MANIFEST" "$$RESULTS"
