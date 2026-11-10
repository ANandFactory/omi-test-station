# omi-test-station — Omi CV1 Manufacturing Test Station
#
# Separate binaries per phase:
#   omi-provision, omi-fct, omi-rf, omi-acoustic, omi-slt, omi-system

VERSIONS_FILE := versions.json
STATION_VER  ?= $(shell python3 -c "import json; print(json.load(open('$(VERSIONS_FILE)'))['station'])" 2>/dev/null || echo "dev")
FW_VERSION   ?= $(shell python3 -c "import json; print(json.load(open('$(VERSIONS_FILE)'))['firmware'])" 2>/dev/null || echo "dev")
GOMOD        := omi-test-station
BUILDDIR     := build
OUTPUT_PATH  ?=
PRODUCT_NAME ?=
GOOS         ?=
GOARCH       ?=

# Read per-phase version: $(call phase_ver,<phase>)
phase_ver = $(shell python3 -c "import json; print(json.load(open('$(VERSIONS_FILE)'))['phases'].get('$(1)','dev'))" 2>/dev/null || echo "dev")

# Station identity — injected at build time via -ldflags
STATION_ID       ?=
STATION_LOCATION ?=
STATION_OPERATOR ?=
UPLOAD_URL       ?=
AGE_PUBLIC       ?=
AUTH_TOKEN        ?=
PROGRAM_ID       ?=
AF_PRODUCT_ID    ?= a503ef31-8b58-4b47-a693-8e2075728b71
AF_REVISION_ID   ?= ab97a79f-52ad-43d6-a115-ba89e9a53835
STATION_ONLY     ?=

# Base ldflags shared by all phases (phase-specific ProgramVersion added per-target)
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
  -X '$(GOMOD)/station.ProgramID=$(PROGRAM_ID)' \
  -X '$(GOMOD)/station.AFProductID=$(AF_PRODUCT_ID)' \
  -X '$(GOMOD)/station.AFRevisionID=$(AF_REVISION_ID)' \
  -X '$(GOMOD)/station.StationOnlyFlag=$(STATION_ONLY)'

# Per-phase ldflags (adds ProgramVersion)
ldflags_for = $(BASE_LDFLAGS) -X '$(GOMOD)/station.ProgramVersion=$(call phase_ver,$(1))'

# Backward compat
LDFLAGS = $(call ldflags_for,fct)

FWKIT_DIR    := $(shell cd .. && pwd)/omi-fwkit
FW_DIR       := $(CURDIR)/firmware
QUALIFY_SCRIPT := scripts/system/golden_base_qualify.py
MOCK_VERSION ?= 3.0.999

.PHONY: build build-provision build-fct build-rf build-acoustic build-slt build-system \
        build-all clean setup doctor \
        package-provision package-fct package-rf package-acoustic package-slt package-system \
        fw-build fw-verify qualify provision \
        af-status af-releases af-download af-run af-release af-build af-sync af-update-programs release-all

# --- Build individual binaries ---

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
	go build -ldflags "$(call ldflags_for,system)" -o $(BUILDDIR)/omi-system ./cmd/omi-system/
	@echo "Built: $(BUILDDIR)/omi-system (v$(call phase_ver,system))"

build-all: build-provision build-fct build-rf build-acoustic build-slt build-system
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
	@for phase in provision fct rf acoustic slt system; do \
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

# --- Platform-compatible packaging ---
# Each package-* target builds cross-platform zips (or a single binary when
# OUTPUT_PATH is set by the platform build server).
#
# Usage:
#   Local:  make package-fct STATION_ID=HAL-MAC-01 PROGRAM_ID=8b2b...
#   Server: make package-fct OUTPUT_PATH=/tmp/out GOOS=darwin GOARCH=arm64 ...

DISPLAY_NAMES := darwin-arm64=macOS-Apple-Silicon darwin-amd64=macOS-Intel \
                 linux-amd64=Linux-x64 linux-arm64=Linux-ARM64 \
                 windows-amd64=Windows-x64

# Friendly display name for a GOOS-GOARCH pair
os_display = $(or $(patsubst $(1)-$(2)=%,%,$(filter $(1)-$(2)=%,$(DISPLAY_NAMES))),$(1)-$(2))

# Build one binary: $(call do_build,cmd_path,binary_name,goos,goarch,phase_id)
define do_build
	$(eval _suffix := $(if $(filter windows,$(3)),.exe,))
	$(eval _display := $(call os_display,$(3),$(4)))
	$(eval _pver := $(call phase_ver,$(5)))
	$(eval _dirname := $(2)-$(_pver)-$(_display))
	$(eval _binname := $(2)$(_suffix))
	@echo "  Building $(_dirname)..."
	@_tmp=$$(mktemp -d) && \
	mkdir -p "$$_tmp/$(_dirname)/runs" && \
	GOOS=$(3) GOARCH=$(4) CGO_ENABLED=0 go build -ldflags "$(call ldflags_for,$(5))" \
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

# Package a phase: $(call package_phase,cmd_path,binary_name,phase_id)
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

# --- Firmware build + golden base qualification ---
#
#   make fw-build FW_VERSION=3.0.24    # build with fwkit (custom MCUboot)
#   make fw-verify FW_VERSION=3.0.24   # verify signature against known key
#   make qualify FW_VERSION=3.0.24     # run golden base qualification on hardware

IMGTOOL    := $(shell cd ../../omi/firmware/v2.9.0/bootloader/mcuboot/scripts && pwd)/imgtool.py
SIGN_KEY   := $(shell cd ../../omi/firmware/bootloader/mcuboot && pwd)/root-rsa-2048.pem
FW_ARTIFACTS = $(FWKIT_DIR)/artifacts/builds/v$(FW_VERSION)

fw-build:
	@test -n "$(FW_VERSION)" || (echo "ERROR: FW_VERSION required (e.g. make fw-build FW_VERSION=3.0.24)" && exit 1)
	@echo "=== Building v$(FW_VERSION) with fwkit (custom MCUboot) ==="
	cd $(FWKIT_DIR) && firmware/build.sh --env release --version $(FW_VERSION) --copy-artifacts
	@echo ""
	@echo "Artifacts: $(FW_ARTIFACTS)/"
	@ls -lh $(FW_ARTIFACTS)/

fw-verify:
	@test -n "$(FW_VERSION)" || (echo "ERROR: FW_VERSION required" && exit 1)
	@echo "=== Verifying v$(FW_VERSION) signature ==="
	@_tmp=$$(mktemp -d) && \
	unzip -q $(FW_ARTIFACTS)/dfu_application.zip -d $$_tmp && \
	python3 $(IMGTOOL) verify -k $(SIGN_KEY) $$_tmp/omi.signed.bin && \
	rm -rf $$_tmp

qualify:
	@test -n "$(FW_VERSION)" || (echo "ERROR: FW_VERSION required (e.g. make qualify FW_VERSION=3.0.24)" && exit 1)
	@echo "=== Golden Base Qualification: v$(FW_VERSION) ==="
	OMI_FW_DIR=$(FW_DIR) python3 -u $(QUALIFY_SCRIPT) --base $(FW_VERSION) --ota-targets $(MOCK_VERSION)

# --- Device provisioning ---
#
#   make provision   # provision device on platform (reads chip UID, mints serial, writes UICR)
#
# Requires: PROVISION_TOKEN (platform auth token)
# Optional: PLATFORM_URL (default: https://platform.anandfactory.com)

PROVISION_SCRIPT  := scripts/provision/provision.py
PLATFORM_URL      ?= https://platform.anandfactory.com
PRODUCT_ID        ?= a503ef31-8b58-4b47-a693-8e2075728b71
REVISION_ID       ?= ab97a79f-52ad-43d6-a115-ba89e9a53835
PROVISION_TOKEN   ?=
PROVISION_PROGRAM ?= f7dc6a58-d754-4699-9890-207fd65735f5

provision:
	@test -n "$(PROVISION_TOKEN)" || (echo "ERROR: PROVISION_TOKEN required (platform auth token)" && exit 1)
	@echo "=== Device Provisioning ==="
	OMI_STATION_ID="$(STATION_ID)" \
	OMI_STATION_LOCATION="$(STATION_LOCATION)" \
	OMI_OPERATOR="$(STATION_OPERATOR)" \
	OMI_PROGRAM_ID="$(PROVISION_PROGRAM)" \
	OMI_UPLOAD_URL="$(UPLOAD_URL)" \
	OMI_AGE_PUBLIC_KEY="$(AGE_PUBLIC)" \
	OMI_AUTH_TOKEN="$(PROVISION_TOKEN)" \
	OMI_PRODUCT_ID="$(PRODUCT_ID)" \
	OMI_REVISION_ID="$(REVISION_ID)" \
	python3 -u $(PROVISION_SCRIPT) \
		--platform-url $(PLATFORM_URL)

# --- AnandFactory Platform Operations ---
# Full lifecycle: release, sync, build, download, run.
#
# Usage:
#   make af-status                                 Show all programs + latest releases
#   make af-releases PHASE=fct                     List all releases for a phase
#   make af-release VERSION=v3.0.0 PHASE=fct       Create + publish release
#   make release-all VERSION=v3.0.0                Release all phases at once
#   make af-sync                                   Push code → VPS → triassic-4
#   make af-build                                  Trigger platform build
#   make af-download PHASE=fct                     Download latest binary
#   make af-run PHASE=fct                          Extract + run downloaded binary
#   make af-update-programs                        Update all program build configs

AF_CLI        := $(HOME)/bin/anandfactory
AF_LOOKUP     := scripts/af-lookup-pid.sh
AF_REVISION   := ab97a79f-52ad-43d6-a115-ba89e9a53835
AF_STATION    := 12321560-c45f-4da0-a9b2-ae534753b50b
AF_REPO_PATH  := /var/lib/anandfactory/repos/omi-test-station.git
AF_VPS_BARE   := /home/claude/git/omi-test-station.git
AF_DL_DIR     := $(BUILDDIR)/downloads
PHASE         ?= fct
TARGET_OS     ?= darwin-arm64

af-status:
	@echo "=== AnandFactory — Revision 5.0 Programs ==="
	@echo ""
	@printf "  %-12s %-38s %-10s %s\n" "PHASE" "PROGRAM_ID" "LATEST" "STATUS"
	@printf "  %-12s %-38s %-10s %s\n" "-----" "----------" "------" "------"
	@for phase in provision fct rf acoustic slt system; do \
		pid=$$($(AF_LOOKUP) $$phase); \
		info=$$($(AF_CLI) releases latest "$$pid" --json 2>/dev/null \
			| python3 -Ic "import sys,json; d=json.load(sys.stdin); print(d.get('version','—') + ' ' + d.get('status','—'))" 2>/dev/null \
			|| echo "— —"); \
		ver=$$(echo "$$info" | cut -d' ' -f1); \
		st=$$(echo "$$info" | cut -d' ' -f2); \
		printf "  %-12s %-38s %-10s %s\n" "$$phase" "$$pid" "$$ver" "$$st"; \
	done
	@echo ""
	@echo "  Platform: https://platform.anandfactory.com/#revisions/$(AF_REVISION)"

af-releases:
	@pid=$$($(AF_LOOKUP) $(PHASE)); \
	test -n "$$pid" || { echo "Usage: make af-releases PHASE=fct|rf|acoustic|slt|system|provision"; exit 1; }; \
	echo "=== Releases for $(PHASE) ($$pid) ==="; \
	$(AF_CLI) releases list "$$pid"

af-release:
	@test -n "$(VERSION)" || { echo "Usage: make af-release VERSION=v3.0.0 PHASE=fct [NOTES='...']"; exit 1; }
	@pid=$$($(AF_LOOKUP) $(PHASE)); \
	test -n "$$pid" || { echo "Unknown PHASE=$(PHASE)"; exit 1; }; \
	echo "=== Creating release $(PHASE) $(VERSION) ==="; \
	REF=$$(git rev-parse HEAD 2>/dev/null || echo "$(VERSION)"); \
	$(AF_CLI) releases create "$$pid" "$(VERSION)" build_ref="$$REF" $(if $(NOTES),notes="$(NOTES)",) \
		&& echo "  Release created." || { echo "  ERROR: Create failed (already exists?)"; exit 1; }; \
	RID=$$($(AF_CLI) releases latest "$$pid" --json 2>/dev/null \
		| python3 -Ic "import sys,json; print(json.load(sys.stdin)['id'])" 2>/dev/null); \
	echo "  Release ID: $$RID"; \
	echo "  Publishing..."; \
	$(AF_CLI) releases update "$$RID" status=published \
		&& echo "  Published." || echo "  WARNING: Publish failed."

release-all:
	@test -n "$(VERSION)" || { echo "Usage: make release-all VERSION=v3.0.0"; exit 1; }
	@for phase in provision fct rf acoustic slt system; do \
		echo ""; echo "========== Releasing $$phase $(VERSION) =========="; \
		pid=$$($(AF_LOOKUP) $$phase); \
		REF=$$(git rev-parse HEAD); \
		$(AF_CLI) releases create "$$pid" "$(VERSION)" build_ref="$$REF" || { echo "  Skipped (exists?)"; continue; }; \
		RID=$$($(AF_CLI) releases latest "$$pid" --json 2>/dev/null \
			| python3 -Ic "import sys,json; print(json.load(sys.stdin)['id'])" 2>/dev/null); \
		$(AF_CLI) releases update "$$RID" status=published && echo "  Published."; \
	done
	@echo ""; echo "=== All phases released: $(VERSION) ==="

af-sync:
	@echo "=== Syncing omi-test-station → VPS → triassic-4 ==="
	@echo "  [1/3] Pushing to VPS bare repo..."
	@git push origin main --tags 2>&1 | sed 's/^/    /'
	@echo "  [2/3] Syncing VPS → triassic-4..."
	@ssh vps "cd $(AF_VPS_BARE) && git push triassic4 main --tags" 2>&1 | sed 's/^/    /'
	@echo "  [3/3] Verifying triassic-4 HEAD..."
	@LOCAL_HEAD=$$(git rev-parse --short HEAD); \
	REMOTE_HEAD=$$(ssh vps "ssh triassic-4 'cd $(AF_REPO_PATH) && git log --oneline -1 main'" 2>/dev/null | cut -d' ' -f1); \
	echo "    Local:     $$LOCAL_HEAD"; \
	echo "    triassic4: $$REMOTE_HEAD"; \
	if [ "$$LOCAL_HEAD" = "$$REMOTE_HEAD" ]; then \
		echo "  SYNCED."; \
	else \
		echo "  WARNING: Heads differ — check push output above."; \
	fi

af-build:
	@echo "=== Triggering build on station ($(TARGET_OS)) ==="
	@$(AF_CLI) --org gettop stations build "$(AF_STATION)" "$(TARGET_OS)" \
		&& echo "  Build triggered for $(TARGET_OS)." \
		|| echo "  ERROR: Build trigger failed."

af-download:
	@mkdir -p $(AF_DL_DIR)
	@echo "=== Downloading station build ($(TARGET_OS)) ==="
	@cd $(AF_DL_DIR) && $(AF_CLI) --org gettop stations download "$(AF_STATION)" "$(TARGET_OS)" \
		&& echo "  Saved to $(AF_DL_DIR)/" \
		|| echo "  ERROR: Download failed — trigger a build first: make af-build"

af-run:
	@test -n "$(PHASE)" || { echo "Usage: make af-run PHASE=fct|rf|acoustic|slt|system"; exit 1; }; \
	ZIP=$$(ls -t $(AF_DL_DIR)/station-*-$(TARGET_OS).zip 2>/dev/null | head -1); \
	if [ -z "$$ZIP" ] || [ ! -f "$$ZIP" ]; then \
		echo "No station build found in $(AF_DL_DIR)/"; \
		echo "Run first: make af-download"; \
		exit 1; \
	fi; \
	EXTRACT_DIR="$(AF_DL_DIR)/station-run"; \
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
	echo "=== Running omi-$(PHASE) ==="; \
	echo "  Binary: $$BIN"; \
	echo "  Source: $$ZIP"; \
	echo ""; \
	"$$BIN" doctor && echo "" && "$$BIN" all

af-update-programs:
	@echo "=== Updating program build configs on platform ==="
	@for phase in fct rf acoustic slt system; do \
		pid=$$($(AF_LOOKUP) $$phase); \
		echo "  $$phase ($$pid):"; \
		$(AF_CLI) programs update "$$pid" \
			repo_url="$(AF_REPO_PATH)" \
			repo_ref="main" \
			build_cmd="make package-$$phase OUTPUT_PATH={{.OutputPath}} FW_VERSION={{.ReleaseVersion}}" \
			2>&1 | sed 's/^/    /'; \
	done
	@echo ""
	@echo "  Done. Provision is firmware-only (no build_cmd)."

