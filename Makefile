# omi-test-station — Omi CV1 Manufacturing Test Station
#
# Quick start:
#   make help              Show all targets
#   make doctor            Check prerequisites
#   make run-fct           Build + flash + run FCT tests
#   make run-all           Run all 6 phases sequentially
#   make af-build          Trigger AnandFactory platform build

VERSIONS_FILE := versions.json
STATION_VER  ?= $(shell python3 -c "import json; print(json.load(open('$(VERSIONS_FILE)'))['station'])" 2>/dev/null || echo "dev")
FW_VERSION   ?= $(shell python3 -c "import json; print(json.load(open('$(VERSIONS_FILE)'))['firmware'])" 2>/dev/null || echo "dev")
GOMOD        := omi-test-station
BUILDDIR     := build
OUTPUT_PATH  ?=
GOOS         ?=
GOARCH       ?=

# Read per-phase version: $(call phase_ver,<phase>)
phase_ver = $(shell python3 -c "import json; print(json.load(open('$(VERSIONS_FILE)'))['phases'].get('$(1)','dev'))" 2>/dev/null || echo "dev")

# Read per-phase program ID from versions.json (platform mode)
program_id = $(shell python3 -c "import json; print(json.load(open('$(VERSIONS_FILE)'))['programs'].get('$(1)',''))" 2>/dev/null)

# Read mfg_bundle config: $(call mfg_field,<sub-phase>,<field>)
# e.g. $(call mfg_field,fct,program_id) → 8b2b4615-...
#      $(call mfg_field,fct,version) → v2.9.0
mfg_field = $(shell python3 -c "import json; print(json.load(open('$(VERSIONS_FILE)'))['mfg_bundle']['$(1)']['$(2)'])" 2>/dev/null)

# Station identity — injected at build time via -ldflags
# Defaults enable zero-friction local dev: `make run-fct` just works.
# Override for production: make build-fct STATION_ID=FCT-SZ-01 ...
STATION_ID       ?= DEV
STATION_LOCATION ?= local
STATION_OPERATOR ?= dev
UPLOAD_URL       ?=
AGE_PUBLIC       ?=
AUTH_TOKEN       ?=
PROGRAM_ID       ?=
AF_PRODUCT_ID    ?= a503ef31-8b58-4b47-a693-8e2075728b71
AF_REVISION_ID   ?= ab97a79f-52ad-43d6-a115-ba89e9a53835
STATION_ONLY     ?=
RELEASE_ID       ?=
PROGRAM_VERSION  ?=

BASE_LDFLAGS := -s -w \
  -X '$(GOMOD)/station.StationID=$(STATION_ID)' \
  -X '$(GOMOD)/station.StationLocation=$(STATION_LOCATION)' \
  -X '$(GOMOD)/station.StationOperator=$(STATION_OPERATOR)' \
  -X '$(GOMOD)/station.StationVersion=$(STATION_VER)' \
  -X '$(GOMOD)/station.FwVersion=$(FW_VERSION)' \
  -X '$(GOMOD)/station.BuildTime=$(shell date -u +%Y-%m-%dT%H:%M:%SZ)' \
  -X '$(GOMOD)/station.GitSHA=$(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)' \
  -X '$(GOMOD)/station.UploadURL=$(UPLOAD_URL)' \
  -X '$(GOMOD)/station.AgePublicKey=$(AGE_PUBLIC)' \
  -X '$(GOMOD)/station.AuthToken=$(AUTH_TOKEN)' \
  -X '$(GOMOD)/station.AFProductID=$(AF_PRODUCT_ID)' \
  -X '$(GOMOD)/station.AFRevisionID=$(AF_REVISION_ID)' \
  -X '$(GOMOD)/station.StationOnlyFlag=$(STATION_ONLY)' \
  -X '$(GOMOD)/station.ReleaseID=$(RELEASE_ID)'

ldflags_for = $(BASE_LDFLAGS) \
  -X '$(GOMOD)/station.ProgramID=$(if $(PROGRAM_ID),$(PROGRAM_ID),$(1)-dev)' \
  -X '$(GOMOD)/station.ProgramVersion=$(if $(PROGRAM_VERSION),$(PROGRAM_VERSION),$(call phase_ver,$(1)))'

FWKIT_DIR      := $(shell cd .. && pwd)/omi-fwkit
FW_DIR         := $(CURDIR)/firmware
QUALIFY_SCRIPT := scripts/system/golden_base_qualify.py
MOCK_VERSION   ?= 3.0.999

.PHONY: help build build-provision build-fct build-rf build-acoustic build-slt build-system build-flash-golden \
        build-mfg build-all clean setup doctor \
        run-provision run-fct run-rf run-acoustic run-slt run-system run-flash-golden run-all \
        embed-system-firmware update-golden-fw \
        package-provision package-fct package-rf package-acoustic package-slt package-system package-flash-golden \
        package-mfg \
        fw-build-fct fw-build-rf fw-build-acoustic fw-build-slt fw-build-all \
        fw-build fw-verify qualify \
        af-status af-releases af-download af-run af-release af-release-all \
        af-build af-sync af-update-programs af-pipeline af-upload af-render

# ============================================================================
#  Help
# ============================================================================

help:
	@echo "omi-test-station — Omi CV1 Manufacturing Test Station"
	@echo ""
	@echo "Dev workflow (local build, no platform):"
	@echo "  make doctor              Check prerequisites (Go, Python, nrfjprog)"
	@echo "  make build-fct           Build omi-fct binary"
	@echo "  make build-mfg           Build omi-mfg orchestrator"
	@echo "  make build-all           Build all phase binaries + mfg"
	@echo "  make run-fct             Build + flash + run FCT"
	@echo "  make run-fct NO_FLASH=1  Build + run tests only (skip flash)"
	@echo "  make run-rf              Build + flash + run RF"
	@echo "  make run-acoustic        Build + flash + run Acoustic"
	@echo "  make run-slt             Build + flash + run SLT"
	@echo "  make run-system          Build + flash + run System"
	@echo "  make run-flash-golden    Build + flash golden production FW"
	@echo "  make run-all             Run all phases sequentially"
	@echo ""
	@echo "Manufacturing package (Provision + FCT + Flash Golden):"
	@echo "  make package-mfg         Build omi-mfg bundle (4 binaries in one zip)"
	@echo ""
	@echo "AnandFactory platform:"
	@echo "  make af-pipeline PHASE=fct VERSION=v3.0.0"
	@echo "                           One command: sync → release → build → download → run"
	@echo "  make af-status           Show programs + latest releases"
	@echo "  make af-sync             Push code to VPS"
	@echo "  make af-release-all VERSION=v3.0.0"
	@echo "                           Create + publish release for all phases"
	@echo "  make af-build PHASE=fct  Trigger platform build for one phase"
	@echo "  make af-download PHASE=fct  Download built binary from platform"
	@echo "  make af-run PHASE=fct    Extract + run from downloaded package"
	@echo "  make af-render RUN_DIR=runs/...  Render WATS report locally (HTML)"
	@echo "  make af-upload RUN_DIR=runs/...  Upload test results to platform"
	@echo ""
	@echo "Firmware:"
	@echo "  make fw-build-fct                  Build FCT from submodule + embed hex"
	@echo "  make fw-build-rf                   Build RF from submodule + embed hex"
	@echo "  make fw-build-acoustic             Build Acoustic from submodule + embed hex"
	@echo "  make fw-build-slt                  Build SLT from submodule + embed hex"
	@echo "  make fw-build-all                  Build all 4 test firmwares"
	@echo "  make fw-build FW_VERSION=3.0.24    Build with fwkit (custom MCUboot)"
	@echo "  make fw-verify FW_VERSION=3.0.24   Verify firmware signature"
	@echo "  make qualify FW_VERSION=3.0.24     Golden base qualification on HW"
	@echo ""
	@echo "Golden firmware:"
	@echo "  make update-golden-fw VERSION=3.0.18"
	@echo "                           Update flash-golden embed from firmware/golden-base/"
	@echo ""
	@echo "Other:"
	@echo "  make setup               Install Python + Go dependencies"
	@echo "  make clean               Remove build/"
	@echo "  make embed-system-firmware  Copy FW + scripts into system embed dir"
	@echo ""
	@echo "Dev builds auto-skip encrypt + upload (no platform credentials)."
	@echo "Results land in ./runs/"

.DEFAULT_GOAL := help

# ============================================================================
#  Build
# ============================================================================

build-provision:
	@mkdir -p $(BUILDDIR)
	go build -ldflags "$(call ldflags_for,provision)" -o $(BUILDDIR)/omi-provision ./cmd/omi-provision/
	@echo "Built: $(BUILDDIR)/omi-provision (v$(call phase_ver,provision))"

build-fct:
	@mkdir -p $(BUILDDIR)
	go build -ldflags "$(call ldflags_for,fct)" -o $(BUILDDIR)/omi-fct ./cmd/omi-fct/
	@echo "Built: $(BUILDDIR)/omi-fct (v$(call phase_ver,fct))"

build-rf:
	@mkdir -p $(BUILDDIR)
	go build -ldflags "$(call ldflags_for,rf)" -o $(BUILDDIR)/omi-rf ./cmd/omi-rf/
	@echo "Built: $(BUILDDIR)/omi-rf (v$(call phase_ver,rf))"

build-acoustic:
	@mkdir -p $(BUILDDIR)
	go build -ldflags "$(call ldflags_for,acoustic)" -o $(BUILDDIR)/omi-acoustic ./cmd/omi-acoustic/
	@echo "Built: $(BUILDDIR)/omi-acoustic (v$(call phase_ver,acoustic))"

build-slt:
	@mkdir -p $(BUILDDIR)
	go build -ldflags "$(call ldflags_for,slt)" -o $(BUILDDIR)/omi-slt ./cmd/omi-slt/
	@echo "Built: $(BUILDDIR)/omi-slt (v$(call phase_ver,slt))"

build-system:
	@mkdir -p $(BUILDDIR)
	@SYS_APP_HEX=$$(find cmd/omi-system/embed/firmware/golden-base -name 'Omi_CV1_*.hex' ! -name '*CPUNET*' 2>/dev/null | head -1); \
	SYS_NET_HEX=$$(find cmd/omi-system/embed/firmware/golden-base -name '*_CPUNET.hex' 2>/dev/null | head -1); \
	SYS_APP_HASH=""; SYS_NET_HASH=""; \
	if [ -n "$$SYS_APP_HEX" ]; then SYS_APP_HASH=$$(sha256sum "$$SYS_APP_HEX" 2>/dev/null || shasum -a 256 "$$SYS_APP_HEX" 2>/dev/null); SYS_APP_HASH=$${SYS_APP_HASH%% *}; fi; \
	if [ -n "$$SYS_NET_HEX" ]; then SYS_NET_HASH=$$(sha256sum "$$SYS_NET_HEX" 2>/dev/null || shasum -a 256 "$$SYS_NET_HEX" 2>/dev/null); SYS_NET_HASH=$${SYS_NET_HASH%% *}; fi; \
	go build -ldflags "$(call ldflags_for,system) \
	  -X '$(GOMOD)/station.HashAppHex=$$SYS_APP_HASH' \
	  -X '$(GOMOD)/station.HashNetHex=$$SYS_NET_HASH'" \
	  -o $(BUILDDIR)/omi-system ./cmd/omi-system/
	@echo "Built: $(BUILDDIR)/omi-system (v$(call phase_ver,system))"

build-flash-golden:
	@mkdir -p $(BUILDDIR)
	@FG_APP_HASH=$$(sha256sum cmd/omi-flash-golden/embed/merged.hex 2>/dev/null || shasum -a 256 cmd/omi-flash-golden/embed/merged.hex 2>/dev/null); \
	FG_APP_HASH=$${FG_APP_HASH%% *}; \
	FG_NET_HASH=$$(sha256sum cmd/omi-flash-golden/embed/merged_CPUNET.hex 2>/dev/null || shasum -a 256 cmd/omi-flash-golden/embed/merged_CPUNET.hex 2>/dev/null); \
	FG_NET_HASH=$${FG_NET_HASH%% *}; \
	go build -ldflags "$(call ldflags_for,flash-golden) \
	  -X '$(GOMOD)/station.HashAppHex=$$FG_APP_HASH' \
	  -X '$(GOMOD)/station.HashNetHex=$$FG_NET_HASH'" \
	  -o $(BUILDDIR)/omi-flash-golden ./cmd/omi-flash-golden/
	@echo "Built: $(BUILDDIR)/omi-flash-golden (v$(call phase_ver,flash-golden))"

build-mfg:
	@mkdir -p $(BUILDDIR)
	go build -ldflags "$(call ldflags_for,mfg) -X 'main.Version=$(call phase_ver,mfg)'" \
		-o $(BUILDDIR)/omi-mfg ./cmd/omi-mfg/
	@echo "Built: $(BUILDDIR)/omi-mfg (v$(call phase_ver,mfg))"

build-all: build-provision build-fct build-rf build-acoustic build-slt build-system build-flash-golden build-mfg
	@echo ""
	@echo "All binaries:"
	@ls -lh $(BUILDDIR)/omi-*

build: build-all

# ============================================================================
#  Dev Run (build + run locally)
# ============================================================================
#
# Local builds auto-skip encrypt + upload (no platform credentials).
# To skip flash: make run-fct NO_FLASH=1

NO_FLASH  ?=
DEV_ARGS  ?=

define dev_run
	@echo ""
	@echo "=== Dev run: $(1) ==="
	$(MAKE) build-$(1)
	$(BUILDDIR)/omi-$(1) all \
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
#   make fw-build-fct        Build FCT firmware + embed hex
#   make fw-build-rf         Build RF firmware + embed hex
#   make fw-build-acoustic   Build Acoustic firmware + embed hex
#   make fw-build-slt        Build SLT firmware + embed hex
#   make fw-build-all        Build all 4 test firmwares
#
# Prerequisites: NCS v2.9.0 + Zephyr SDK 0.16.8 (see firmware/omi-fct-firmware/Makefile doctor)
# Submodules: firmware/omi-{fct,rf,acoustic,slt}-firmware + firmware/omi-cv1-bsp

BSP_DIR_ABS := $(CURDIR)/firmware/omi-cv1-bsp
NCS_DIR_ABS := $(shell cd $(CURDIR)/../../omi/firmware/v2.9.0 2>/dev/null && pwd)

# Generic build rule: $(1)=phase name, $(2)=submodule dir, $(3)=embed dir
define fw_build_phase
fw-build-$(1):
	@test -f "firmware/$(2)/Makefile" || { echo "ERROR: submodule not initialized — run: git submodule update --init"; exit 1; }
	@test -d "$$(NCS_DIR_ABS)" || { echo "ERROR: NCS SDK not found — set NCS_DIR or install at ../../omi/firmware/v2.9.0"; exit 1; }
	CMAKE_POLICY_VERSION_MINIMUM=3.5 $$(MAKE) -C firmware/$(2) build BSP_DIR=$$(BSP_DIR_ABS) NCS_DIR=$$(NCS_DIR_ABS)
	cp firmware/$(2)/build/merged.hex cmd/omi-$(1)/embed/merged.hex
	cp firmware/$(2)/build/merged_CPUNET.hex cmd/omi-$(1)/embed/merged_CPUNET.hex
	@echo ""
	@echo "=== $(1) firmware built and embedded ==="
	@ls -lh cmd/omi-$(1)/embed/merged.hex cmd/omi-$(1)/embed/merged_CPUNET.hex
endef

$(eval $(call fw_build_phase,fct,omi-fct-firmware))
$(eval $(call fw_build_phase,rf,omi-rf-firmware))
$(eval $(call fw_build_phase,acoustic,omi-acoustic-firmware))
$(eval $(call fw_build_phase,slt,omi-slt-firmware))

fw-build-all: fw-build-fct fw-build-rf fw-build-acoustic fw-build-slt

# ============================================================================
#  Firmware Embedding
# ============================================================================
# UART phases (fct/rf/acoustic/slt): copy merged.hex + merged_CPUNET.hex
#   into cmd/omi-<phase>/embed/ before building.
# System phase: use this target to refresh embedded scripts + firmware.

embed-system-firmware:
	@echo "Embedding system test firmware..."
	cp -r firmware/* cmd/omi-system/embed/firmware/
	cp scripts/system/*.py cmd/omi-system/embed/scripts/
	cp scripts/shared/*.py cmd/omi-system/embed/scripts/
	cp scripts/slt/slt_ble_central.py cmd/omi-system/embed/scripts/
	@echo "Done."

# ============================================================================
#  Golden Firmware Management
# ============================================================================
#   make update-golden-fw VERSION=3.0.18
#   Copies hex files from firmware/golden-base/vVERSION/ into flash-golden embed/,
#   updates golden.json manifest with hashes.

GOLDEN_EMBED := cmd/omi-flash-golden/embed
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
#  Platform Packaging (used by AF build server + local distribution)
# ============================================================================
#
#   Local:  make package-fct STATION_ID=HAL-MAC-01 PROGRAM_ID=8b2b...
#   Server: make package-fct OUTPUT_PATH=/tmp/out GOOS=darwin GOARCH=arm64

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
	if [ "$(5)" = "flash-golden" ] && [ -f cmd/omi-flash-golden/embed/merged.hex ]; then \
		_ah=$$(sha256sum cmd/omi-flash-golden/embed/merged.hex 2>/dev/null || shasum -a 256 cmd/omi-flash-golden/embed/merged.hex 2>/dev/null); _ah=$${_ah%% *}; \
		_nh=$$(sha256sum cmd/omi-flash-golden/embed/merged_CPUNET.hex 2>/dev/null || shasum -a 256 cmd/omi-flash-golden/embed/merged_CPUNET.hex 2>/dev/null); _nh=$${_nh%% *}; \
		_extra_ldflags="-X '$(GOMOD)/station.HashAppHex=$$_ah' -X '$(GOMOD)/station.HashNetHex=$$_nh'"; \
	fi; \
	if [ "$(5)" = "system" ]; then \
		_sys_app=$$(find cmd/omi-system/embed/firmware/golden-base -name 'Omi_CV1_*.hex' ! -name '*CPUNET*' 2>/dev/null | head -1); \
		_sys_net=$$(find cmd/omi-system/embed/firmware/golden-base -name '*_CPUNET.hex' 2>/dev/null | head -1); \
		if [ -n "$$_sys_app" ]; then _ah=$$(sha256sum "$$_sys_app" 2>/dev/null || shasum -a 256 "$$_sys_app" 2>/dev/null); _ah=$${_ah%% *}; \
		  if [ -n "$$_sys_net" ]; then _nh=$$(sha256sum "$$_sys_net" 2>/dev/null || shasum -a 256 "$$_sys_net" 2>/dev/null); _nh=$${_nh%% *}; fi; \
		  _extra_ldflags="-X '$(GOMOD)/station.HashAppHex=$$_ah' -X '$(GOMOD)/station.HashNetHex=$$_nh'"; \
		fi; \
	fi; \
	GOOS=$(3) GOARCH=$(4) CGO_ENABLED=0 go build -ldflags "$(call ldflags_for,$(5)) $$_extra_ldflags" \
		-o "$$_tmp/$(_dirname)/$(_binname)" $(1) && \
	printf 'Omi CV1 — %s\nProgram: v%s  Station: v%s  Firmware: v%s\n\nSetup (macOS only — run once after download):\n  xattr -cr %s\n  chmod +x %s\n\nQuick start:\n  ./%s doctor\n  ./%s all\n' \
		"$(2)" "$(_pver)" "$(STATION_VER)" "$(FW_VERSION)" "$(_binname)" "$(_binname)" "$(_binname)" "$(_binname)" \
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
	@echo "=== Packaging $(2) v$(call phase_ver,$(3)) (station v$(STATION_VER), fw v$(FW_VERSION)) ==="
	@echo "  Station: $(STATION_ID)"
	@echo "  Program: $(PROGRAM_ID)"
	@echo ""
	@mkdir -p $(BUILDDIR)
	$(if $(and $(GOOS),$(GOARCH)), \
		$(call do_build,$(1),$(2),$(GOOS),$(GOARCH),$(3)), \
		$(call do_build,$(1),$(2),darwin,arm64,$(3)) \
		$(call do_build,$(1),$(2),linux,amd64,$(3)) \
		$(call do_build,$(1),$(2),windows,amd64,$(3)))
endef

package-provision:
	$(call package_phase,./cmd/omi-provision,omi-provision,provision)

package-fct:
	$(call package_phase,./cmd/omi-fct,omi-fct,fct)

package-rf:
	$(call package_phase,./cmd/omi-rf,omi-rf,rf)

package-acoustic:
	$(call package_phase,./cmd/omi-acoustic,omi-acoustic,acoustic)

package-slt:
	$(call package_phase,./cmd/omi-slt,omi-slt,slt)

package-system:
	$(call package_phase,./cmd/omi-system,omi-system,system)

package-flash-golden:
	$(call package_phase,./cmd/omi-flash-golden,omi-flash-golden,flash-golden)

# Manufacturing bundle: download pre-built sub-binaries from the platform,
# build only the omi-mfg orchestrator from source.
# Sub-binaries are the EXACT same artifacts the platform built for each program —
# no code divergence risk.
# Requires: UPLOAD_URL, AUTH_TOKEN, STATION_ID (injected by the platform builder).
# Prerequisite: each sub-program (provision, fct, flash-golden) must already be
# built for this station + target OS. If not, the build fails with a clear error.
AF_DOWNLOAD_BIN := scripts/af-download-binary.sh

# $(call do_mfg_build,goos,goarch)
define do_mfg_build
	$(eval _suffix := $(if $(filter windows,$(1)),.exe,))
	$(eval _display := $(call os_display,$(1),$(2)))
	$(eval _mver := $(call phase_ver,mfg))
	$(eval _dirname := omi-mfg-$(_mver)-$(_display))
	$(eval _target := $(1)-$(2))
	@echo "  Assembling $(_dirname) (download 3 + build 1)..."
	@echo "  Pinned sub-programs (from versions.json mfg_bundle):"
	@echo "    provision:    $(call mfg_field,provision,version) ($(call mfg_field,provision,release_id))"
	@echo "    fct:          $(call mfg_field,fct,version) ($(call mfg_field,fct,release_id))"
	@echo "    flash-golden: $(call mfg_field,flash-golden,version) ($(call mfg_field,flash-golden,release_id))"
	@_tmp=$$(mktemp -d) && \
	mkdir -p "$$_tmp/$(_dirname)/runs" && \
	echo "    Downloading omi-provision ($(call mfg_field,provision,version) → $(_target))..." && \
	$(AF_DOWNLOAD_BIN) "$(call mfg_field,provision,program_id)" "$(_target)" "omi-provision" "$$_tmp/$(_dirname)/omi-provision$(_suffix)" "$(call mfg_field,provision,version)" && \
	echo "    Downloading omi-fct ($(call mfg_field,fct,version) → $(_target))..." && \
	$(AF_DOWNLOAD_BIN) "$(call mfg_field,fct,program_id)" "$(_target)" "omi-fct" "$$_tmp/$(_dirname)/omi-fct$(_suffix)" "$(call mfg_field,fct,version)" && \
	echo "    Downloading omi-flash-golden ($(call mfg_field,flash-golden,version) → $(_target))..." && \
	$(AF_DOWNLOAD_BIN) "$(call mfg_field,flash-golden,program_id)" "$(_target)" "omi-flash-golden" "$$_tmp/$(_dirname)/omi-flash-golden$(_suffix)" "$(call mfg_field,flash-golden,version)" && \
	echo "    Building omi-mfg (orchestrator only)..." && \
	GOOS=$(1) GOARCH=$(2) CGO_ENABLED=0 go build -ldflags "$(call ldflags_for,mfg) -X 'main.Version=$(call phase_ver,mfg)'" \
		-o "$$_tmp/$(_dirname)/omi-mfg$(_suffix)" ./cmd/omi-mfg/ && \
	printf 'Omi CV1 — Manufacturing Pipeline\nomi-mfg v%s\n\nIncludes: omi-provision, omi-fct, omi-flash-golden\n(Sub-binaries are pre-built platform artifacts — identical to standalone releases.)\n\nSetup (macOS only — run once after download):\n  xattr -cr omi-mfg omi-provision omi-fct omi-flash-golden\n  chmod +x omi-mfg omi-provision omi-fct omi-flash-golden\n\nQuick start:\n  ./omi-mfg doctor\n  ./omi-mfg all\n' \
		"$(_mver)" > "$$_tmp/$(_dirname)/README.txt" && \
	if [ -n "$(OUTPUT_PATH)" ]; then \
		(cd "$$_tmp" && zip -rq "$(_dirname).zip" "$(_dirname)") && \
		mv "$$_tmp/$(_dirname).zip" "$(OUTPUT_PATH)" && \
		echo "  Assembled: $(OUTPUT_PATH)"; \
	else \
		(cd "$$_tmp" && zip -rq "$(_dirname).zip" "$(_dirname)") && \
		mv "$$_tmp/$(_dirname).zip" "$(BUILDDIR)/$(_dirname).zip" && \
		echo "  Assembled: $(BUILDDIR)/$(_dirname).zip"; \
	fi && \
	rm -rf "$$_tmp"
endef

package-mfg:
	@echo "=== Packaging omi-mfg v$(call phase_ver,mfg) (Provision + FCT + Flash Golden) ==="
	@echo "  Station:        $(STATION_ID)"
	@echo "  Provision:      $(call mfg_field,provision,version)"
	@echo "  FCT:            $(call mfg_field,fct,version)"
	@echo "  Flash Golden:   $(call mfg_field,flash-golden,version)"
	@echo ""
	@mkdir -p $(BUILDDIR)
	$(if $(and $(GOOS),$(GOARCH)), \
		$(call do_mfg_build,$(GOOS),$(GOARCH)), \
		$(call do_mfg_build,darwin,arm64) \
		$(call do_mfg_build,linux,amd64) \
		$(call do_mfg_build,windows,amd64))

# ============================================================================
#  Firmware Build + Golden Base Qualification
# ============================================================================
#
#   make fw-build FW_VERSION=3.0.24    Build with fwkit (custom MCUboot)
#   make fw-verify FW_VERSION=3.0.24   Verify firmware signature
#   make qualify FW_VERSION=3.0.24     Run golden base qualification on HW

IMGTOOL    := $(shell cd ../../omi/firmware/v2.9.0/bootloader/mcuboot/scripts 2>/dev/null && pwd)/imgtool.py
SIGN_KEY   := $(shell cd ../../omi/firmware/bootloader/mcuboot 2>/dev/null && pwd)/root-rsa-2048.pem
FW_ARTIFACTS = $(FWKIT_DIR)/artifacts/builds/v$(FW_VERSION)

fw-build:
	@test -n "$(FW_VERSION)" || { echo "Usage: make fw-build FW_VERSION=3.0.24"; exit 1; }
	@echo "=== Building v$(FW_VERSION) with fwkit (custom MCUboot) ==="
	cd $(FWKIT_DIR) && firmware/build.sh --env release --version $(FW_VERSION) --copy-artifacts
	@echo ""
	@echo "Artifacts: $(FW_ARTIFACTS)/"
	@ls -lh $(FW_ARTIFACTS)/

fw-verify:
	@test -n "$(FW_VERSION)" || { echo "Usage: make fw-verify FW_VERSION=3.0.24"; exit 1; }
	@echo "=== Verifying v$(FW_VERSION) signature ==="
	@_tmp=$$(mktemp -d) && \
	unzip -q $(FW_ARTIFACTS)/dfu_application.zip -d $$_tmp && \
	python3 $(IMGTOOL) verify -k $(SIGN_KEY) $$_tmp/omi.signed.bin && \
	rm -rf $$_tmp

qualify:
	@test -n "$(FW_VERSION)" || { echo "Usage: make qualify FW_VERSION=3.0.24"; exit 1; }
	@echo "=== Golden Base Qualification: v$(FW_VERSION) ==="
	OMI_FW_DIR=$(FW_DIR) python3 -u $(QUALIFY_SCRIPT) --base $(FW_VERSION) --ota-targets $(MOCK_VERSION)

# ============================================================================
#  AnandFactory Platform Operations
# ============================================================================
#
#   make af-pipeline PHASE=fct VERSION=v3.0.0 One command: sync → release → build → download → run
#   make af-status                           Show programs + latest releases
#   make af-releases PHASE=fct               List releases for a phase
#   make af-release PHASE=fct VERSION=v3.0.0 Create + publish one release
#   make af-release-all VERSION=v3.0.0       Release all phases at once
#   make af-sync                             Push code to VPS
#   make af-build PHASE=fct                  Trigger platform build for one phase
#   make af-download PHASE=fct               Download built binary via VPS → SCP
#   make af-run PHASE=fct                    Extract + run from package
#   make af-upload RUN_DIR=runs/...          Upload test results to platform
#   make af-render RUN_DIR=runs/...          Render WATS report locally (HTML)
#   make af-update-programs                  Update build configs on platform
#
# CLI runs locally (darwin-arm64 binary at ~/bin/anandfactory).
# Builder on triassic-4 fetches from VPS bare repo at build time.

AF_CLI        := $(HOME)/bin/anandfactory
AF_LOOKUP     := scripts/af-lookup-pid.sh
AF_REVISION   := ab97a79f-52ad-43d6-a115-ba89e9a53835
AF_STATION    := 12321560-c45f-4da0-a9b2-ae534753b50b
AF_STATION_SHORT := $(firstword $(subst -, ,$(AF_STATION)))
AF_REPO_PATH  := /var/lib/anandfactory/repos/omi-test-station.git
AF_VPS_BARE   := /home/claude/git/omi-test-station.git
AF_DL_DIR     := $(BUILDDIR)/downloads
PHASE         ?= fct
TARGET_OS     ?= darwin-arm64

af-status:
	@echo "=== AnandFactory — Omi CV1 Programs ==="
	@echo ""
	@printf "  %-12s %-38s %-10s %s\n" "PHASE" "PROGRAM_ID" "LATEST" "STATUS"
	@printf "  %-12s %-38s %-10s %s\n" "-----" "----------" "------" "------"
	@for phase in provision fct rf acoustic slt system flash-golden; do \
		pid=$$($(AF_LOOKUP) $$phase); \
		if [ -z "$$pid" ]; then \
			printf "  %-14s %-38s %-10s %s\n" "$$phase" "(not registered)" "—" "—"; \
			continue; \
		fi; \
		info=$$($(AF_CLI) releases latest "$$pid" --json 2>/dev/null \
			| python3 -Ic "import sys,json; d=json.load(sys.stdin); print(d.get('version','—') + ' ' + d.get('status','—'))" 2>/dev/null \
			|| echo "— —"); \
		ver=$$(echo "$$info" | cut -d' ' -f1); \
		st=$$(echo "$$info" | cut -d' ' -f2); \
		printf "  %-14s %-38s %-10s %s\n" "$$phase" "$$pid" "$$ver" "$$st"; \
	done
	@echo ""
	@echo "  Platform: https://platform.anandfactory.com/#revisions/$(AF_REVISION)"

af-releases:
	@pid=$$($(AF_LOOKUP) $(PHASE)); \
	test -n "$$pid" || { echo "Usage: make af-releases PHASE=fct|rf|acoustic|slt|system|provision"; exit 1; }; \
	echo "=== Releases for $(PHASE) ($$pid) ==="; \
	$(AF_CLI) releases list "$$pid"

af-release:
	@test -n "$(VERSION)" || { echo "Usage: make af-release PHASE=fct VERSION=v3.0.0 [NOTES='...']"; exit 1; }
	@pid=$$($(AF_LOOKUP) $(PHASE)); \
	test -n "$$pid" || { echo "Unknown PHASE=$(PHASE). Valid: provision fct rf acoustic slt system flash-golden mfg"; exit 1; }; \
	echo "=== Creating release $(PHASE) $(VERSION) ==="; \
	REF=$$(ssh vps "cd $(AF_VPS_BARE) && git rev-parse refs/heads/main" 2>/dev/null); \
	test -n "$$REF" || { echo "  ERROR: cannot resolve HEAD on VPS — push first"; exit 1; }; \
	echo "  Commit: $$REF"; \
	RID=$$($(AF_CLI) releases create "$$pid" "$(VERSION)" build_ref="$$REF" $(if $(NOTES),notes="$(NOTES)",) 2>&1 \
		| python3 -Ic "import sys,json; print(json.load(sys.stdin)['id'])" 2>/dev/null); \
	test -n "$$RID" || { echo "  ERROR: Create failed (version already exists?)"; exit 1; }; \
	echo "  Release ID: $$RID"; \
	echo "  Publishing..."; \
	$(AF_CLI) releases update "$$RID" status=published \
		&& echo "  Published." || echo "  WARNING: Publish failed."

af-release-all:
	@test -n "$(VERSION)" || { echo "Usage: make af-release-all VERSION=v3.0.0"; exit 1; }
	@REF=$$(ssh vps "cd $(AF_VPS_BARE) && git rev-parse refs/heads/main" 2>/dev/null); \
	test -n "$$REF" || { echo "ERROR: cannot resolve HEAD on VPS — push first"; exit 1; }; \
	echo "Commit: $$REF"; \
	for phase in provision fct rf acoustic slt system flash-golden; do \
		echo ""; echo "========== Releasing $$phase $(VERSION) =========="; \
		pid=$$($(AF_LOOKUP) $$phase); \
		RID=$$($(AF_CLI) releases create "$$pid" "$(VERSION)" build_ref="$$REF" 2>&1 \
			| python3 -Ic "import sys,json; print(json.load(sys.stdin)['id'])" 2>/dev/null); \
		test -n "$$RID" || { echo "  Skipped (exists?)"; continue; }; \
		$(AF_CLI) releases update "$$RID" status=published && echo "  Published."; \
	done
	@echo ""; echo "=== All phases released: $(VERSION) ==="

af-push:
	@echo "=== Pushing to VPS ==="
	@git push origin main --tags 2>&1 | sed 's/^/  /'

af-build:
	@pid=$$($(AF_LOOKUP) $(PHASE)); \
	test -n "$$pid" || { echo "Unknown PHASE=$(PHASE). Valid: fct rf acoustic slt system"; exit 1; }; \
	echo "=== Building $(PHASE) on station ($(TARGET_OS)) ==="; \
	$(AF_CLI) --org gettop stations build "$(AF_STATION)" "$(TARGET_OS)" --program "$$pid" \
		&& echo "  Build complete." \
		|| { echo "  ERROR: Build failed."; exit 1; }

af-download:
	@mkdir -p $(AF_DL_DIR)
	@pid=$$($(AF_LOOKUP) $(PHASE)); \
	test -n "$$pid" || { echo "Unknown PHASE=$(PHASE). Valid: fct rf acoustic slt system mfg"; exit 1; }; \
	echo "=== Downloading $(PHASE) build ($(TARGET_OS)) ==="; \
	$(AF_CLI) --org gettop stations download "$(AF_STATION)" "$(TARGET_OS)" --program "$$pid" 2>&1 | tail -1; \
	DL=$$(ls -t omi-*-$(PHASE)-*.zip station-$(AF_STATION_SHORT)-$(TARGET_OS).zip 2>/dev/null | head -1); \
	test -n "$$DL" || { echo "  ERROR: Download failed — trigger a build first: make af-build"; exit 1; }; \
	mv -f "$$DL" $(AF_DL_DIR)/station-$(PHASE)-$(TARGET_OS).zip \
		&& echo "  Saved to $(AF_DL_DIR)/station-$(PHASE)-$(TARGET_OS).zip"

af-run:
	@test -n "$(PHASE)" || { echo "Usage: make af-run PHASE=fct|rf|acoustic|slt|system"; exit 1; }; \
	ZIP="$$(pwd)/$(AF_DL_DIR)/station-$(PHASE)-$(TARGET_OS).zip"; \
	if [ ! -f "$$ZIP" ]; then \
		echo "No $(PHASE) build found at $$ZIP"; \
		echo "Run first: make af-download PHASE=$(PHASE)"; \
		exit 1; \
	fi; \
	EXTRACT_DIR="$$(pwd)/$(AF_DL_DIR)/station-run"; \
	rm -rf "$$EXTRACT_DIR"; \
	unzip -qo "$$ZIP" -d "$$EXTRACT_DIR"; \
	BIN=$$(find "$$EXTRACT_DIR" -name "omi-$(PHASE)" -o -name "omi-$(PHASE).exe" | head -1); \
	if [ -z "$$BIN" ]; then \
		echo "ERROR: omi-$(PHASE) not found in $$ZIP"; \
		echo "Available binaries:"; \
		find "$$EXTRACT_DIR" -type f -perm +111 | sed 's/^/  /'; \
		exit 1; \
	fi; \
	chmod +x "$$BIN"; \
	echo "=== Running omi-$(PHASE) (from platform package) ==="; \
	echo "  Binary: $$BIN"; \
	echo "  Source: $$ZIP"; \
	echo ""; \
	BINDIR=$$(dirname "$$BIN"); \
	cd "$$BINDIR" && "./omi-$(PHASE)" doctor && echo "" && "./omi-$(PHASE)" all

AF_VPS_REPO   := claude@100.125.36.102:$(AF_VPS_BARE)

af-update-programs:
	@echo "=== Updating program build configs on platform ==="
	@for phase in provision fct rf acoustic slt system flash-golden; do \
		pid=$$($(AF_LOOKUP) $$phase); \
		if [ -z "$$pid" ]; then \
			echo "  $$phase: (not registered — skipping)"; \
			continue; \
		fi; \
		echo "  $$phase ($$pid):"; \
		$(AF_CLI) programs update "$$pid" \
			"repo_url=$(AF_VPS_REPO)" \
			repo_ref="main" \
			"build_cmd=make package-$$phase OUTPUT_PATH={{.OutputPath}} PROGRAM_VERSION={{.ProgramVersion}}" \
			2>&1 | sed 's/^/    /'; \
	done
	@pid=$$($(AF_LOOKUP) mfg); \
	if [ -n "$$pid" ]; then \
		echo "  mfg ($$pid):"; \
		$(AF_CLI) programs update "$$pid" \
			"repo_url=$(AF_VPS_REPO)" \
			repo_ref="main" \
			"build_cmd=make package-mfg OUTPUT_PATH={{.OutputPath}} PROGRAM_VERSION={{.ProgramVersion}}" \
			2>&1 | sed 's/^/    /'; \
	fi
	@echo ""
	@echo "  Done. Builder fetches from VPS at build time."

af-pipeline:
	@test -n "$(VERSION)" || { echo "Usage: make af-pipeline PHASE=fct VERSION=v3.0.0"; exit 1; }
	@test -n "$(PHASE)" || { echo "Usage: make af-pipeline PHASE=fct VERSION=v3.0.0"; exit 1; }
	@echo "============================================================"
	@echo "  af-pipeline: $(PHASE) $(VERSION) → $(TARGET_OS)"
	@echo "============================================================"
	@echo ""
	$(MAKE) af-push
	@echo ""
	$(MAKE) af-release PHASE=$(PHASE) VERSION=$(VERSION) $(if $(NOTES),NOTES="$(NOTES)",)
	@echo ""
	$(MAKE) af-build PHASE=$(PHASE)
	@echo ""
	$(MAKE) af-download PHASE=$(PHASE)
	@echo ""
	$(MAKE) af-run PHASE=$(PHASE)

RUN_DIR ?=

af-render:
	@if [ -z "$(RUN_DIR)" ]; then \
		RD=$$(ls -dt runs/*/ 2>/dev/null | head -1); \
		if [ -z "$$RD" ]; then echo "No runs found. Usage: make af-render RUN_DIR=runs/..."; exit 1; fi; \
		echo "=== Rendering latest run: $$RD ==="; \
		$(AF_CLI) reports render "$$RD"; \
	else \
		echo "=== Rendering WATS report: $(RUN_DIR) ==="; \
		$(AF_CLI) reports render "$(RUN_DIR)"; \
	fi

af-upload:
	@if [ -z "$(RUN_DIR)" ]; then \
		RD=$$(ls -dt runs/*/ 2>/dev/null | head -1); \
		if [ -z "$$RD" ]; then echo "No runs found. Usage: make af-upload RUN_DIR=runs/..."; exit 1; fi; \
	else \
		RD="$(RUN_DIR)"; \
	fi; \
	MANIFEST="$$RD/manifest.json"; \
	RESULTS=$$(ls "$$RD"/*_results.json 2>/dev/null | head -1); \
	test -f "$$MANIFEST" || { echo "  ERROR: $$MANIFEST not found"; exit 1; }; \
	test -n "$$RESULTS" || { echo "  ERROR: no *_results.json in $$RD"; exit 1; }; \
	echo "=== Uploading: $$RD ==="; \
	echo "  Manifest: $$MANIFEST"; \
	echo "  Results:  $$RESULTS"; \
	$(AF_CLI) --org gettop stations upload-run "$(AF_STATION)" "$$MANIFEST" "$$RESULTS"
