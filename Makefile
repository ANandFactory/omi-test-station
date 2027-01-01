# omi-test-station — Omi CV1 Manufacturing Test Station
#
# Architecture:
#   omi-test-station/           Station code — phases, tests, config
#   sdk/anf-station-sdk/        Station SDK (git submodule, Go replace → local path)
#   sdk/anandfactory-sdk/       Platform SDK (git submodule, Go replace → local path)
#
#   go.mod uses `replace` directives so Go always reads SDK from the local directory.
#   Edit SDK files, `go build` picks them up immediately — no extra step for dev.
#   Submodule refs only matter at commit time (git tracks which SDK commit to pin).
#
# Dev workflow:
#
#   1. Develop locally:
#      make dev PROGRAM=mfg                         Build + run + report (local)
#      make dev PROGRAM=mfg BOARD_REV=5.1            Build for HW rev 5.1
#
#   2. Test via platform (release stays draft — manufacturers can't see it):
#      make deploy PROGRAM=mfg                      Push → build → test → report
#
#   3. After verifying the report, publish to manufacturers:
#      make promote PROGRAM=mfg                     Publish the draft release
#
# Cross-repo changes (station + SDK in one feature):
#
#   1. Create matching branch in both repos:
#      cd sdk/anf-station-sdk && git checkout -b feat/X
#      cd ../.. && git checkout -b feat/X
#
#   2. Edit both freely — `go build` uses local files via replace directive.
#
#   3. Commit SDK first, push, then commit parent (which pins SDK commit):
#      cd sdk/anf-station-sdk && git add -A && git commit && git push origin feat/X
#      cd ../.. && git add sdk/anf-station-sdk station/ && git commit && git push
#
#   4. Merge SDK branch first, then parent:
#      cd sdk/anf-station-sdk && git checkout main && git merge feat/X && git push
#      cd ../.. && git submodule update --init
#      git checkout main && git merge feat/X && git push
#
#   Note: `git format-patch` from the parent repo does NOT include submodule changes.
#   SDK-only changes need a separate patch from inside sdk/anf-station-sdk/.
#
# Programs: fct, rf, acoustic, slt, system, flash-golden, mfg (full pipeline), mfg-fast (provision+fct+flash-golden)
#
# Windows: scoop install make git msys2
#   Then: make setup                       (installs deps + adds scoop tools to PATH)

SHELL := bash

BOARD_REV    ?= 5.1
ROOT_CONFIG  := $(firstword $(wildcard config.yaml) config.yaml.example)
REV_CONFIG   := $(firstword $(wildcard revisions/hw$(BOARD_REV)/config.yaml) revisions/hw$(BOARD_REV)/config.yaml.example)
GOMOD        := omi-test-station
BUILDDIR     := build
OUTPUT_PATH  ?= $(ANF_OUTPUT_PATH)
GOOS         ?=
GOARCH       ?=

# Load per-program platform env vars for local dev (optional — contains tokens, gitignored)
# Generate with: make dev-env PROGRAM=mfg → .local.mfg.env
#            or: make dev-env PROGRAM=mfg BOARD_REV=5.1 → .local.mfg.hw5.1.env
ENV_SUFFIX   := $(if $(BOARD_REV),.hw$(BOARD_REV),)
-include .local.$(PROGRAM)$(ENV_SUFFIX).env

# GoCV/OpenCV support (board detection, camera alignment)
# Set GOCV=1 to build with OpenCV support: make dev PROGRAM=fct GOCV=1
OPENCV4_PREFIX := $(shell brew --prefix opencv@4 2>/dev/null)
ifeq ($(GOCV),1)
  GO_TAGS       := -tags gocv
  export CGO_ENABLED=1
  export CGO_CPPFLAGS=-I$(OPENCV4_PREFIX)/include/opencv4
  export CGO_LDFLAGS=-L$(OPENCV4_PREFIX)/lib
else
  GO_TAGS       :=
endif

# CGo + libopus: auto-detect per platform (needed for Opus decode, WER, keyword tests)
# Static linking on all platforms so the binary is self-contained.
MINGW64_PREFIX := $(wildcard $(subst \,/,$(HOME))/scoop/apps/msys2/current/mingw64)
ifeq ($(CGO_ENABLED),)
  ifneq ($(shell pkg-config --exists opus 2>/dev/null && echo yes),)
    export CGO_ENABLED=1
    GO_TAGS += -tags nolibopusfile
  else ifneq ($(MINGW64_PREFIX),)
    export CGO_ENABLED=1
    export CC=$(MINGW64_PREFIX)/bin/gcc
    export PKG_CONFIG_PATH=$(MINGW64_PREFIX)/lib/pkgconfig
    export PATH:=$(MINGW64_PREFIX)/bin:$(PATH)
    export CGO_LDFLAGS=-static -L$(MINGW64_PREFIX)/lib -lopus -logg
    GO_TAGS += -tags nolibopusfile
  endif
endif

# Config reader: deep-merge root + revision YAML (revision overrides root).
# Uses yq (https://github.com/mikefarah/yq) — auto-installs to build/ if not in PATH.
YQ_VERSION := 4.55.1
_YQ_DL = https://github.com/mikefarah/yq/releases/download/v$(YQ_VERSION)/yq_$$(uname -s | tr A-Z a-z)_amd64
YQ := $(shell which yq 2>/dev/null || \
  { mkdir -p $(BUILDDIR) && \
    { curl -sfL $(_YQ_DL) -o $(BUILDDIR)/yq 2>/dev/null || wget -qO $(BUILDDIR)/yq $(_YQ_DL) 2>/dev/null; } && \
    chmod +x $(BUILDDIR)/yq && echo $(BUILDDIR)/yq; })
CFGMERGE = $(YQ) eval-all 'select(fileIndex == 0) * select(fileIndex == 1)'

# $(call cfg,<dotpath>) — read merged config value
cfg = $(shell $(CFGMERGE) $(ROOT_CONFIG) $(REV_CONFIG) | $(YQ) '.$(1)' 2>/dev/null)

# Convenience aliases
program_id     = $(call cfg,programs.$(1).id)
program_name   = $(call cfg,programs.$(1).name)
program_ver    = $(or $(call cfg,programs.$(1).version),dev)
program_fw     = $(call cfg,programs.$(1).firmware.$(2))
station_cfg    = $(call cfg,station.$(1))
instrument_cfg = $(call cfg,instruments.$(1))

# Companion app version + hash
COMPANION_VERSION := 1.3.0
COMPANION_APK     := station/embed/companion/anf-instrument.apk
COMPANION_HASH    := $(shell shasum -a 256 $(COMPANION_APK) 2>/dev/null | cut -d' ' -f1)

# Station identity — injected at build time via -ldflags
# Defaults enable zero-friction local dev: `make dev PROGRAM=fct` just works.
# Override for production: make dev PROGRAM=fct STATION_ID=FCT-SZ-01
STATION_ID       ?= $(or $(ANF_STATION_ID),$(call station_cfg,name))
STATION_ID       := $(or $(STATION_ID),DEV)
STATION_LOCATION ?= $(or $(ANF_STATION_LOCATION),$(call station_cfg,location))
STATION_LOCATION := $(or $(STATION_LOCATION),local)
STATION_OPERATOR ?= $(or $(ANF_STATION_OPERATOR),$(call station_cfg,operator))
STATION_OPERATOR := $(or $(STATION_OPERATOR),dev)
BOARD_REV        := $(or $(BOARD_REV),$(call station_cfg,board_revision))
HWREV_SUFFIX     := $(if $(BOARD_REV),-hwrev$(BOARD_REV),)
BUILD_MODE       ?=
ANF_BASE_URL           ?=
ANF_UPLOAD_URL         ?=
ANF_TOKEN              ?=
ANF_PUBLIC_KEY         ?=
ANF_BUILD_TIME         ?=
ANF_PRODUCT_ID         := $(or $(ANF_PRODUCT_ID),$(call station_cfg,product_id))
ANF_PRODUCT_NAME       ?=
ANF_REVISION_ID        := $(or $(ANF_REVISION_ID),$(call station_cfg,revision_id))
ANF_REVISION_NAME      ?=
ANF_PROGRAM_ID         ?=
ANF_PROGRAM_NAME       ?=
ANF_PROGRAM_VERSION    ?=
ANF_PROGRAM_RELEASE_ID ?=
ANF_STT_PROVIDER    ?= $(call station_cfg,stt_service_id)
ANF_VISION_PROVIDER ?= $(call station_cfg,vision_service_id)
ANF_STATION_UUID    ?= $(or $(ANF_STATION_ID),$(call station_cfg,id))

# Platform mode: fail fast if required vars are missing
ifeq ($(BUILD_MODE),platform)
  $(if $(ANF_TOKEN),,$(error ANF_TOKEN required in platform mode))
  $(if $(ANF_PUBLIC_KEY),,$(error ANF_PUBLIC_KEY required in platform mode))
  $(if $(filter DEV,$(STATION_ID)),$(error STATION_ID cannot be DEV in platform mode),)
endif

SDKMOD       := anf-station-sdk
BASE_LDFLAGS := -s -w \
  -X '$(SDKMOD)/station.StationID=$(STATION_ID)' \
  -X '$(SDKMOD)/station.StationLocation=$(STATION_LOCATION)' \
  -X '$(SDKMOD)/station.StationOperator=$(STATION_OPERATOR)' \
  -X '$(SDKMOD)/station.BoardRev=$(BOARD_REV)' \
  -X '$(SDKMOD)/station.GitSHA=$(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)' \
  -X '$(SDKMOD)/station.BuildMode=$(BUILD_MODE)' \
  -X '$(SDKMOD)/station.ANFBaseURL=$(ANF_BASE_URL)' \
  -X '$(SDKMOD)/station.ANFUploadURL=$(ANF_UPLOAD_URL)' \
  -X '$(SDKMOD)/station.ANFToken=$(ANF_TOKEN)' \
  -X '$(SDKMOD)/station.ANFPublicKey=$(ANF_PUBLIC_KEY)' \
  -X '$(SDKMOD)/station.ANFBuildTime=$(ANF_BUILD_TIME)' \
  -X '$(SDKMOD)/station.ANFProductID=$(ANF_PRODUCT_ID)' \
  -X '$(SDKMOD)/station.ANFProductName=$(ANF_PRODUCT_NAME)' \
  -X '$(SDKMOD)/station.ANFRevisionID=$(ANF_REVISION_ID)' \
  -X '$(SDKMOD)/station.ANFRevisionName=$(ANF_REVISION_NAME)' \
  -X '$(SDKMOD)/station.ANFProgramVersion=$(ANF_PROGRAM_VERSION)' \
  -X '$(SDKMOD)/station.ANFProgramReleaseID=$(ANF_PROGRAM_RELEASE_ID)' \
  -X '$(SDKMOD)/station.ANFSTTProvider=$(ANF_STT_PROVIDER)' \
  -X '$(SDKMOD)/station.ANFVisionProvider=$(ANF_VISION_PROVIDER)' \
  -X '$(SDKMOD)/station.ANFStationUUID=$(ANF_STATION_UUID)' \
  -X '$(SDKMOD)/station.CompanionVersion=$(COMPANION_VERSION)'

ldflags_for = $(BASE_LDFLAGS) \
  -X '$(SDKMOD)/station.ANFProgramID=$(if $(ANF_PROGRAM_ID),$(ANF_PROGRAM_ID),$(call program_id,$(1)))' \
  -X '$(SDKMOD)/station.ANFProgramName=$(if $(ANF_PROGRAM_NAME),$(ANF_PROGRAM_NAME),$(call program_name,$(1)))' \
  -X '$(SDKMOD)/station.Version=$(if $(ANF_PROGRAM_VERSION),$(patsubst v%,%,$(ANF_PROGRAM_VERSION)),$(call program_ver,$(1)))'


.PHONY: help clean setup doctor dev-env status dev deploy promote report-preview programs-sync vet fmt lint test sync-sdk check-sdk \
        embed-ref companion-build companion-embed mirror \
        build-provision build-fct build-rf build-acoustic build-slt build-system build-flash-golden \
        build-power-profile build-mfg build-all \
        embed-system-firmware promote-golden promote-mock update-golden-fw check-golden \
        platform-anf-package-provision platform-anf-package-fct platform-anf-package-rf \
        platform-anf-package-acoustic platform-anf-package-slt platform-anf-package-system \
        platform-anf-package-flash-golden platform-anf-package-power-profile \
        platform-anf-package-mfg platform-anf-package-mfg-fast \
        firmware-build-fct firmware-build-rf firmware-build-acoustic firmware-build-slt firmware-build-all \
        _deploy-push _deploy-release _deploy-build _deploy-download _deploy-run

# ============================================================================
#  Help
# ============================================================================

help:
	@echo "omi-test-station — Omi CV1 Manufacturing Test Station"
	@echo ""
	@echo "─── Daily Workflow (3 commands) ───"
	@echo ""
	@echo "  make dev PROGRAM=fct                           Build + run + report (local)"
	@echo "  make dev PROGRAM=fct NO_FLASH=1                Re-run without flashing"
	@echo "  make dev PROGRAM=mfg BOARD_REV=5.1              Build for HW rev 5.1"
	@echo "  make deploy PROGRAM=fct                        Push → build → test (draft)"
	@echo "  make promote PROGRAM=fct                       Publish draft to manufacturers"
	@echo ""
	@echo "  Programs: provision, fct, rf, acoustic, slt, system, flash-golden,"
	@echo "            mfg, mfg-fast, power-profile"
	@echo "  BOARD_REV: 5.1 (default) → merges revisions/hw5.1/config.yaml on top of config.yaml"
	@echo ""
	@echo "─── Diagnostics ───"
	@echo ""
	@echo "  make doctor                                  Check Go, Python, J-Link, UART"
	@echo "  make dev-env PROGRAM=mfg                       Pull platform env for local dev"
	@echo "  make dev-env PROGRAM=mfg BOARD_REV=5.1          Pull env for HW rev 5.1"
	@echo "  make status PROGRAM=fct                        Show latest platform release"
	@echo "  make report-preview                          Preview report from latest run"
	@echo ""
	@echo "─── Lint / Test ───"
	@echo ""
	@echo "  make vet                                     Go vet (static analysis)"
	@echo "  make fmt                                     Format Go + Python"
	@echo "  make lint                                    Vet + lint check"
	@echo "  make test                                    Build all + vet"
	@echo ""
	@echo "─── SDK Sync ───"
	@echo ""
	@echo "  make sync-sdk                                Pull latest submodules + build"
	@echo "  make check-sdk                               Check if submodules are behind origin"
	@echo ""
	@echo "─── Maintenance ───"
	@echo ""
	@echo "  make build-all                               Compile all binaries"
	@echo "  make programs-sync                           Sync build configs to platform"
	@echo "  make embed-ref                               Re-transcribe speech WAV → ref JSON"
	@echo "  make firmware-build-fct                      Build test firmware + embed hex"
	@echo "  make promote-golden                           Promote golden (from config.yaml) to ALL embed locations"
	@echo "  make promote-mock                              Promote mock DFU (from config.yaml) to system test embed"
	@echo "  make companion-build                         Build companion APK (requires VPS)"
	@echo "  make setup / make clean"
	@echo ""
	@echo "─── Config ───"
	@echo ""
	@echo "  config.yaml   Source of truth — versions, program IDs, instruments"
	@echo "  AGENTS.md     Architecture + workflow docs"

.DEFAULT_GOAL := help

# ============================================================================
#  dev / deploy / promote — the three commands you need
# ============================================================================
#
#  dev     — Build from local source, flash + run on hardware, render report.
#            Fastest iteration loop. No platform interaction.
#
#  deploy  — Push code to platform, create a DRAFT release, build on platform,
#            download the binary, run on hardware, upload results to ANF, render report.
#            The platform-built binary has ANF credentials baked in via ldflags,
#            so it auto-uploads test results when it runs. Get the report link:
#              anandfactory program-releases runs <release_id> --json
#              anandfactory runs get <station_id> <run_id> --json  → report_url
#            The release stays draft — manufacturers cannot see or download it.
#            After verifying the report, run `make promote` to publish.
#
#  promote — Publish the latest draft release for a program.
#            Only after this can manufacturers download the firmware.
#
# Program-to-binary mapping: omi-$(PROGRAM)

_BIN = omi-$(PROGRAM)$(HWREV_SUFFIX)
_BUILD = build-$(PROGRAM)
NO_FLASH  ?=
DEV_ARGS  ?=

# dev: build locally + run on hardware + auto-generate WATS report
dev: $(_BUILD)
	@$(MAKE) --no-print-directory check-sdk 2>/dev/null || true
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
#
# DO:  commit + add program to config.yaml programs section (id + version) before deploy
# DO:  bump version in config.yaml before each deploy — platform rejects duplicates
# DO:  delete stale local tags first if push fails: git tag -d <tag>
# DO:  resume mid-chain if a step fails: make _deploy-build PROGRAM=x VERSION=vy.z.w
# DON'T: reuse a version that already exists — bump or delete the draft first
# DON'T: run promote before verifying the report from deploy
#
# macOS:   make deploy PROGRAM=mfg                          (default: darwin-arm64)
# Windows: make deploy PROGRAM=mfg TARGET_OS=windows-amd64
#
# On Windows the default deploy builds darwin-arm64 which can't run locally.
# After `make deploy` creates the draft release, build+download+run Windows:
#   make _deploy-build PROGRAM=mfg VERSION=v3.0.87 TARGET_OS=windows-amd64
#   make _deploy-download PROGRAM=mfg TARGET_OS=windows-amd64
#   # extract build/downloads/mfg-windows-amd64.zip, run the .exe:
#   #   omi-mfg-hwrev5.0.exe run --output runs
#   make promote PROGRAM=mfg
deploy:
	@test -n "$(PROGRAM)" || { echo "Usage: make deploy PROGRAM=fct"; exit 1; }
	@pid=$(call program_id,$(PROGRAM)); \
	test -n "$$pid" || { echo "ERROR: PROGRAM=$(PROGRAM) not in config.yaml programs"; exit 1; }
	$(eval _VER := $(or $(VERSION),v$(call program_ver,$(PROGRAM))))
	@test "$(_VER)" != "vdev" || { echo "ERROR: no version for $(PROGRAM) in config.yaml"; exit 1; }
	@if [ -n "$$(git status --porcelain 2>/dev/null)" ]; then \
		echo "ERROR: uncommitted changes — commit before deploy"; \
		git status --short; \
		exit 1; \
	fi
	$(MAKE) _deploy-push
	$(MAKE) programs-sync
	$(MAKE) _deploy-release PROGRAM=$(PROGRAM) VERSION=$(_VER)
	$(MAKE) _deploy-build PROGRAM=$(PROGRAM) VERSION=$(_VER)
	$(MAKE) _deploy-download PROGRAM=$(PROGRAM)
	@echo ""
	@echo "=== Running platform binary on hardware ==="
	@$(MAKE) --no-print-directory _deploy-run PROGRAM=$(PROGRAM); \
	_rc=$$?; \
	$(MAKE) --no-print-directory report-preview || true; \
	echo ""; \
	_pid=$(call program_id,$(PROGRAM)); \
	_rid=$$($(ANF_CLI) releases latest "$$_pid" --json 2>/dev/null \
		| python3 -Ic "import sys,json; print(json.load(sys.stdin).get('id',''))" 2>/dev/null); \
	if [ -n "$$_rid" ]; then \
		_run=$$($(ANF_CLI) program-releases runs "$$_rid" --json 2>/dev/null \
			| python3 -Ic "import sys,json; rs=json.load(sys.stdin); print(rs[0]['run_id']) if rs else print('')" 2>/dev/null); \
		if [ -n "$$_run" ]; then \
			_url=$$($(ANF_CLI) runs get "$(ANF_STATION_UUID)" "$$_run" --json 2>/dev/null \
				| python3 -Ic "import sys,json; print(json.load(sys.stdin).get('report_url',''))" 2>/dev/null); \
			if [ -n "$$_url" ]; then \
				echo "  ANF Report: $$_url"; \
			fi; \
		fi; \
	fi; \
	if [ $$_rc -eq 0 ]; then \
		echo "✓ Deploy complete — release is DRAFT (not visible to manufacturers)"; \
		echo "  To publish: make promote PROGRAM=$(PROGRAM)"; \
	else \
		echo "✗ Tests failed — release stays DRAFT"; \
		echo "  Fix issues and re-deploy, or delete the draft release"; \
	fi; \
	exit $$_rc

# promote: find the latest draft release for a program and publish it.
# After this, manufacturers can download the firmware.
promote:
	@test -n "$(PROGRAM)" || { echo "Usage: make promote PROGRAM=mfg"; exit 1; }
	@pid=$(call program_id,$(PROGRAM)); \
	test -n "$$pid" || { echo "Unknown PROGRAM=$(PROGRAM)"; exit 1; }; \
	echo "=== Publishing latest draft for $(PROGRAM) ==="; \
	RID=$$($(ANF_CLI) releases latest "$$pid" --json 2>/dev/null \
		| python3 -Ic "import sys,json; d=json.load(sys.stdin); print(d['id']) if d.get('status')=='draft' else (print('  Latest is already published (' + d.get('version','?') + ') — checking for older drafts...',file=sys.stderr) or exit(1))"); \
	if [ -z "$$RID" ]; then \
		RID=$$($(ANF_CLI) releases list "$$pid" --json 2>/dev/null \
			| python3 -Ic "import sys,json; rs=[r for r in json.load(sys.stdin) if r.get('status')=='draft']; print(rs[0]['id']) if rs else (print('  No draft releases found for this program',file=sys.stderr) or exit(1))"); \
	fi; \
	test -n "$$RID" || { echo "  ERROR: No draft release found for $(PROGRAM)"; exit 1; }; \
	VER=$$($(ANF_CLI) releases get "$$RID" --json 2>/dev/null \
		| python3 -Ic "import sys,json; print(json.load(sys.stdin).get('version','?'))" 2>/dev/null); \
	echo "  Release: $$RID ($$VER)"; \
	$(ANF_CLI) releases publish "$$RID" && echo "  Published — manufacturers can now download $$VER"

# ============================================================================
#  dev-env — pull platform env vars for local dev
# ============================================================================
#
#  Pulls the same env vars the platform builder would inject, saves to .local.env.
#  After this, `make dev PROGRAM=mfg` builds a platform-mode binary locally —
#  same encrypt/upload/auth paths as factory, zero deploy round-trip.
#
#  Usage:
#    make dev-env PROGRAM=mfg                       Pull for HAL station (default)
#    make dev-env PROGRAM=mfg BOARD_REV=5.1          Pull for HW rev 5.1
#    make dev-env PROGRAM=mfg STATION=12321560-...  Pull for Gettop station
#
#  Creates .local.<program>[.hw<rev>].env — `make dev PROGRAM=<program>` auto-loads it.
#  Each program gets its own file (different program IDs/versions).

DEV_ENV_STATION ?= $(ANF_STATION_UUID)

dev-env:
	@test -n "$(PROGRAM)" || { echo "Usage: make dev-env PROGRAM=mfg [BOARD_REV=5.1]"; exit 1; }
	@PID="$(call program_id,$(PROGRAM))"; \
	PNAME="$(call program_name,$(PROGRAM))"; \
	test -n "$$PID" || { echo "ERROR: PROGRAM=$(PROGRAM) not found (root: $(ROOT_CONFIG), rev: $(REV_CONFIG))"; exit 1; }; \
	ENVFILE=.local.$(PROGRAM)$(ENV_SUFFIX).env; \
	echo "=== Pulling dev env for $(PROGRAM) ($$PNAME) [rev: $(REV_CONFIG)] ==="; \
	$(ANF_CLI) stations dev-env "$(DEV_ENV_STATION)" --program "$$PID" > .local.env.tmp 2>&1; \
	rc=$$?; \
	if [ $$rc -ne 0 ]; then \
		echo "  ERROR: $$(cat .local.env.tmp)"; \
		rm -f .local.env.tmp; \
		exit 1; \
	fi; \
	echo "# Generated by: make dev-env PROGRAM=$(PROGRAM) BOARD_REV=$(BOARD_REV)" > $$ENVFILE; \
	echo "# Station: $(DEV_ENV_STATION)  Program: $$PNAME  Rev: $(REV_CONFIG)" >> $$ENVFILE; \
	echo "# $(shell date -u +%Y-%m-%dT%H:%M:%SZ)" >> $$ENVFILE; \
	grep -E '^(BUILD_MODE|ANF_[A-Z_]*)=' .local.env.tmp | sed 's/\xe2\x80\x94/-/g' >> $$ENVFILE; \
	rm -f .local.env.tmp; \
	VARS=$$(grep -c '=' $$ENVFILE); \
	echo "  Saved $$VARS vars to $$ENVFILE"; \
	echo "  Now: make dev PROGRAM=$(PROGRAM) $(if $(BOARD_REV),BOARD_REV=$(BOARD_REV) ,)→ platform-mode binary"

# ============================================================================
#  Status — show latest release for a program on the platform
# ============================================================================

status:
	@test -n "$(PROGRAM)" || { echo "Usage: make status PROGRAM=fct"; exit 1; }
	@pid=$(call program_id,$(PROGRAM)); \
	test -n "$$pid" || { echo "Unknown PROGRAM=$(PROGRAM) — not in config.yaml"; exit 1; }; \
	echo "=== $(PROGRAM) — platform status ==="; \
	echo "  Program:  $$pid"; \
	echo "  Version:  v$(call program_ver,$(PROGRAM)) (config.yaml)"; \
	echo ""; \
	echo "  Latest releases:"; \
	$(ANF_CLI) releases list "$$pid" 2>&1 | head -6 | sed 's/^/  /'

# ============================================================================
#  Companion App — Android companion for phone-based instruments
# ============================================================================

COMPANION_SRC := companion/android

companion-build:
	@echo "Building companion APK on VPS..."
	ssh vps 'rm -rf /tmp/companion-build && \
		git clone /home/claude/git/omi-test-station.git /tmp/companion-build/repo && \
		cd /tmp/companion-build/repo/companion/android && \
		JAVA_HOME=~/tools/jdk-21.0.6+7 ~/tools/gradle-8.5/bin/gradle wrapper && \
		ANDROID_HOME=~/Android/Sdk JAVA_HOME=~/tools/jdk-21.0.6+7 ./gradlew assembleDebug'
	scp vps:/tmp/companion-build/repo/companion/android/app/build/outputs/apk/debug/app-debug.apk $(COMPANION_SRC)/anf-instrument.apk
	@echo "Built: $(COMPANION_SRC)/anf-instrument.apk ($$(du -h $(COMPANION_SRC)/anf-instrument.apk | cut -f1))"
	$(MAKE) companion-embed

companion-embed:
	@mkdir -p station/embed/companion
	@cp $(COMPANION_SRC)/anf-instrument.apk $(COMPANION_APK)
	@echo "Embedded: $(COMPANION_APK)"
	@echo "  Version: $(COMPANION_VERSION)"
	@echo "  Hash:    $$(shasum -a 256 $(COMPANION_APK) | cut -d' ' -f1)"

# ============================================================================
#  Embed Reference Transcription
# ============================================================================
#   make embed-ref                 Transcribe embedded speech WAV → ref JSON
#
# Regenerates sdk/anf-station-sdk/station/embed/audio/conv_speech_10s.ref.json
# with {hash, text} from the platform ASR. Run after changing the speech WAV.
# Requires platform env vars (run `make dev-env PROGRAM=mfg` first).

embed-ref:
	@echo "=== Embedding reference transcription ==="
	go run $(GO_TAGS) -ldflags "$(call ldflags_for,mfg)" ./cmd/embed-ref/
	@echo "=== Done — commit the updated ref JSON ==="

PROGRAM ?= fct

# ============================================================================
#  Build (internal — used by dev and deploy)
# ============================================================================

build-provision:
	@mkdir -p $(BUILDDIR)
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,provision)" -o $(BUILDDIR)/omi-provision$(HWREV_SUFFIX) ./cmd/omi-provision/
	@echo "Built: $(BUILDDIR)/omi-provision$(HWREV_SUFFIX) (v$(call program_ver,provision))"

build-fct:
	@mkdir -p $(BUILDDIR)
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,fct)" -o $(BUILDDIR)/omi-fct$(HWREV_SUFFIX) ./cmd/omi-fct/
	@echo "Built: $(BUILDDIR)/omi-fct$(HWREV_SUFFIX) (v$(call program_ver,fct))"

build-rf:
	@mkdir -p $(BUILDDIR)
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,rf)" -o $(BUILDDIR)/omi-rf$(HWREV_SUFFIX) ./cmd/omi-rf/
	@echo "Built: $(BUILDDIR)/omi-rf$(HWREV_SUFFIX) (v$(call program_ver,rf))"

build-acoustic:
	@mkdir -p $(BUILDDIR)
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,acoustic)" -o $(BUILDDIR)/omi-acoustic$(HWREV_SUFFIX) ./cmd/omi-acoustic/
	@echo "Built: $(BUILDDIR)/omi-acoustic$(HWREV_SUFFIX) (v$(call program_ver,acoustic))"

build-slt:
	@mkdir -p $(BUILDDIR)
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,slt)" -o $(BUILDDIR)/omi-slt$(HWREV_SUFFIX) ./cmd/omi-slt/
	@echo "Built: $(BUILDDIR)/omi-slt$(HWREV_SUFFIX) (v$(call program_ver,slt))"

build-system:
	@mkdir -p $(BUILDDIR)
	@_gv="$(call program_fw,system,golden_version)"; \
	_mv="$(call program_fw,system,mock_version)"; \
	SYS_APP_HEX="phases/system/embed/firmware/golden-base/v$${_gv}/merged.hex"; \
	SYS_NET_HEX="phases/system/embed/firmware/golden-base/v$${_gv}/merged_CPUNET.hex"; \
	test -f "$$SYS_APP_HEX" || { echo "ERROR: $$SYS_APP_HEX not found — run make promote-golden"; exit 1; }; \
	SYS_APP_HASH=""; SYS_NET_HASH=""; \
	if [ -n "$$SYS_APP_HEX" ]; then SYS_APP_HASH=$$(sha256sum "$$SYS_APP_HEX" 2>/dev/null || shasum -a 256 "$$SYS_APP_HEX" 2>/dev/null); SYS_APP_HASH=$${SYS_APP_HASH%% *}; fi; \
	if [ -n "$$SYS_NET_HEX" ]; then SYS_NET_HASH=$$(sha256sum "$$SYS_NET_HEX" 2>/dev/null || shasum -a 256 "$$SYS_NET_HEX" 2>/dev/null); SYS_NET_HASH=$${SYS_NET_HASH%% *}; fi; \
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,system) \
	  -X '/station.AppHash=$$SYS_APP_HASH' \
	  -X '/station.NetHash=$$SYS_NET_HASH' \
	  -X '/station.GoldenBaseVersion=$$_gv' \
	  -X '/station.MockFWVersion=$$_mv'" \
	  -o $(BUILDDIR)/omi-system$(HWREV_SUFFIX) ./cmd/omi-system/
	@echo "Built: $(BUILDDIR)/omi-system$(HWREV_SUFFIX) (v$(call program_ver,system))"

build-flash-golden:
	@mkdir -p $(BUILDDIR)
	@FG_APP_HASH=$$(sha256sum phases/flashgolden/embed/merged.hex 2>/dev/null || shasum -a 256 phases/flashgolden/embed/merged.hex 2>/dev/null); \
	FG_APP_HASH=$${FG_APP_HASH%% *}; \
	FG_NET_HASH=$$(sha256sum phases/flashgolden/embed/merged_CPUNET.hex 2>/dev/null || shasum -a 256 phases/flashgolden/embed/merged_CPUNET.hex 2>/dev/null); \
	FG_NET_HASH=$${FG_NET_HASH%% *}; \
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,flash-golden) \
	  -X '/station.AppHash=$$FG_APP_HASH' \
	  -X '/station.NetHash=$$FG_NET_HASH'" \
	  -o $(BUILDDIR)/omi-flash-golden$(HWREV_SUFFIX) ./cmd/omi-flash-golden/
	@echo "Built: $(BUILDDIR)/omi-flash-golden$(HWREV_SUFFIX) (v$(call program_ver,flash-golden))"

build-power-profile:
	@mkdir -p $(BUILDDIR)
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,power-profile)" \
		-o $(BUILDDIR)/omi-power-profile$(HWREV_SUFFIX) ./cmd/omi-power-profile/
	@echo "Built: $(BUILDDIR)/omi-power-profile$(HWREV_SUFFIX) (v$(call program_ver,power-profile))"

build-mfg:
	@mkdir -p $(BUILDDIR)
	go build $(GO_TAGS) -ldflags "$(call ldflags_for,mfg)" \
		-o $(BUILDDIR)/omi-mfg$(HWREV_SUFFIX) ./cmd/mfg/
	@echo "Built: $(BUILDDIR)/omi-mfg$(HWREV_SUFFIX) (v$(call program_ver,mfg))"

build-all: build-provision build-fct build-rf build-acoustic build-slt build-system build-flash-golden build-power-profile build-mfg
	@echo ""
	@echo "All binaries:"
	@ls -lh $(BUILDDIR)/omi-*

# ============================================================================
#  Lint / Format / Test
# ============================================================================

vet:
	go vet ./...

fmt:
	gofmt -w .
	@if command -v black >/dev/null 2>&1; then \
		black --line-length 120 --skip-string-normalization scripts/ sdk/ station/ *.py 2>/dev/null || true; \
	fi

lint: vet check-sdk
	@echo "Lint OK"

test: check-golden build-all vet
	@echo "All binaries built + vet passed"
	@echo "Hardware tests: make dev PROGRAM=<program>"

# ============================================================================
#  Submodule Sync
# ============================================================================

SUBMODULES := sdk/anf-station-sdk sdk/anandfactory-sdk \
	firmware/omi-fct-firmware firmware/omi-rf-firmware \
	firmware/omi-acoustic-firmware firmware/omi-slt-firmware firmware/omi-cv1-bsp

sync-sdk:
	@echo "=== Syncing all submodules ==="
	@for sub in $(SUBMODULES); do \
		echo "  $$sub"; \
		git -C $$sub fetch origin; \
		git -C $$sub checkout main; \
		git -C $$sub pull origin main; \
	done
	@echo "=== Building ==="
	go build ./...
	go vet ./...
	@echo "=== All submodules synced and build clean ==="

check-sdk:
	@for sub in $(SUBMODULES); do \
		[ -e "$$sub/.git" ] || continue; \
		LOCAL=$$(git -C $$sub rev-parse HEAD); \
		git -C $$sub fetch origin --quiet 2>/dev/null; \
		REMOTE=$$(git -C $$sub rev-parse origin/main 2>/dev/null); \
		if [ "$$LOCAL" = "$$REMOTE" ]; then \
			echo "  [OK] $$sub ($$(echo $$LOCAL | cut -c1-7))"; \
		else \
			BEHIND=$$(git -C $$sub rev-list --count HEAD..origin/main 2>/dev/null || echo "?"); \
			echo "  [WARN] $$sub is $$BEHIND commit(s) behind origin/main"; \
			echo "         Run: make sync-sdk"; \
		fi; \
	done

# ============================================================================
#  Setup / Doctor / Clean
# ============================================================================

clean:
	rm -rf $(BUILDDIR)

setup:
	@echo "=== Installing dependencies ==="
	@case "$$(uname -s)" in \
	Darwin) \
		echo "  Platform: macOS"; \
		if ! pkg-config --exists opus 2>/dev/null; then \
			echo "  Installing libopus..."; \
			brew install opus opusfile; \
		else \
			echo "  libopus: OK"; \
		fi; \
		;; \
	Linux) \
		echo "  Platform: Linux"; \
		if ! pkg-config --exists opus 2>/dev/null; then \
			echo "  Installing libopus-dev..."; \
			sudo apt-get install -y libopus-dev libopusfile-dev; \
		else \
			echo "  libopus: OK"; \
		fi; \
		;; \
	MINGW*|MSYS*) \
		echo "  Platform: Windows"; \
		which scoop >/dev/null 2>&1 || { echo "  ERROR: scoop not found. See https://scoop.sh"; exit 1; }; \
		for pkg in make git msys2; do \
			if ! scoop list 2>/dev/null | grep -q "$$pkg"; then \
				echo "  Installing $$pkg..."; \
				scoop install $$pkg; \
			fi; \
		done; \
		GIT_USR_BIN="$$(scoop prefix git)/usr/bin"; \
		if [ -d "$$GIT_USR_BIN" ]; then \
			echo "  Adding git usr/bin to User PATH (bash, find, sha256sum)..."; \
			powershell.exe -NoProfile -Command " \
				\$$p = [Environment]::GetEnvironmentVariable('PATH','User'); \
				if (\$$p -notlike '*scoop*git*usr*bin*') { \
					[Environment]::SetEnvironmentVariable('PATH', '$$GIT_USR_BIN;' + \$$p, 'User'); \
					Write-Host '  Added to User PATH (persistent)' \
				} else { Write-Host '  Already on User PATH' }"; \
		fi; \
		ANF_BIN="$$HOME/bin"; \
		if [ -f "$$ANF_BIN/anandfactory.exe" ]; then \
			echo "  Adding ~/bin to User PATH (anandfactory CLI)..."; \
			powershell.exe -NoProfile -Command " \
				\$$p = [Environment]::GetEnvironmentVariable('PATH','User'); \
				if (\$$p -notlike '*\Users\*\bin*') { \
					[Environment]::SetEnvironmentVariable('PATH', '$$ANF_BIN;' + \$$p, 'User'); \
					Write-Host '  Added to User PATH (persistent)' \
				} else { Write-Host '  Already on User PATH' }"; \
		fi; \
		if [ -z "$(MINGW64_PREFIX)" ]; then \
			echo "  ERROR: MSYS2 not found after install. Re-run make setup."; \
			exit 1; \
		fi; \
		if ! "$(MINGW64_PREFIX)/bin/pkg-config" --exists opus 2>/dev/null; then \
			echo "  Installing mingw64 opus + gcc..."; \
			pacman -S --noconfirm --needed \
				mingw-w64-x86_64-opus mingw-w64-x86_64-opusfile \
				mingw-w64-x86_64-gcc mingw-w64-x86_64-pkg-config; \
		else \
			echo "  libopus: OK"; \
		fi; \
		;; \
	esac
	@echo "  Installing Python deps..."
	@pip3 install -r requirements.txt
	@echo "  Downloading Go modules..."
	@go mod download
	@echo "  Installing git hooks..."
	@cp hooks/pre-push .git/hooks/pre-push 2>/dev/null && chmod +x .git/hooks/pre-push && echo "  pre-push hook: OK" || echo "  pre-push hook: skipped (no hooks/ dir)"
	@echo "=== Setup complete ==="

doctor:
	@echo "Checking Go builds..."
	@for prog in provision fct rf acoustic slt system flash-golden; do \
		go build -o /dev/null ./cmd/omi-$$prog/ && echo "  omi-$$prog: OK" || echo "  omi-$$prog: FAIL"; \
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
#   Source of truth: firmware/golden-base/vVERSION/
#
#   HOW TO BUILD:
#     Golden hex comes from Gettop (factory). They deliver:
#       Omi_CV1_vX.Y.Z_blA.B.C_APP.hex  → rename to merged.hex
#       Omi_CV1_vX.Y.Z_blA.B.C_NET.hex  → rename to merged_CPUNET.hex
#     Place in firmware/golden-base/vVERSION/ with a golden.json manifest.
#
#   HOW TO PROMOTE:
#     make promote-golden                  (reads from config.yaml)
#     make promote-golden VERSION=3.0.24   (override)
#   Copies to ALL embed locations:
#     1. phases/flashgolden/embed/          (Flash Golden phase — production flash)
#     2. phases/system/embed/firmware/golden-base/vVERSION/  (System Test — OTA baseline)

GOLDEN_EMBED     := phases/flashgolden/embed
GOLDEN_JSON      := $(GOLDEN_EMBED)/golden.json
SYSTEM_GOLDEN    := phases/system/embed/firmware/golden-base

promote-golden:
	$(eval _GOLDEN_VER := $(or $(VERSION),$(call program_fw,flash-golden,golden_version)))
	@test -n "$(_GOLDEN_VER)" || { echo "ERROR: set VERSION= or programs.flash-golden.firmware.golden_version in config.yaml"; exit 1; }
	@_src="firmware/golden-base/v$(_GOLDEN_VER)"; \
	test -d "$$_src" || { echo "ERROR: $$_src not found. Available:"; ls firmware/golden-base/; exit 1; }; \
	_app=""; _net=""; \
	for f in "$$_src"/Omi_CV1_v$(_GOLDEN_VER).hex "$$_src"/merged.hex; do \
		[ -f "$$f" ] && { _app="$$f"; break; }; \
	done; \
	for f in "$$_src"/Omi_CV1_v$(_GOLDEN_VER)_CPUNET.hex "$$_src"/merged_CPUNET.hex; do \
		[ -f "$$f" ] && { _net="$$f"; break; }; \
	done; \
	test -n "$$_app" || { echo "ERROR: no APP hex in $$_src"; exit 1; }; \
	test -n "$$_net" || { echo "ERROR: no NET hex in $$_src"; exit 1; }; \
	echo "=== Promoting golden firmware v$(_GOLDEN_VER) ==="; \
	echo "  Source:  $$_src"; \
	echo "  APP hex: $$(basename $$_app)"; \
	echo "  NET hex: $$(basename $$_net)"; \
	echo ""; \
	echo "  [1/2] Flash Golden embed..."; \
	cp "$$_app" "$(GOLDEN_EMBED)/merged.hex"; \
	cp "$$_net" "$(GOLDEN_EMBED)/merged_CPUNET.hex"; \
	_ah=$$(sha256sum $(GOLDEN_EMBED)/merged.hex 2>/dev/null || shasum -a 256 $(GOLDEN_EMBED)/merged.hex); _ah=$${_ah%% *}; \
	_nh=$$(sha256sum $(GOLDEN_EMBED)/merged_CPUNET.hex 2>/dev/null || shasum -a 256 $(GOLDEN_EMBED)/merged_CPUNET.hex); _nh=$${_nh%% *}; \
	_app_name=$$(basename "$$_app"); \
	_net_name=$$(basename "$$_net"); \
	_today=$$(date -u +%Y-%m-%d); \
	printf '{\n  "firmware_version": "$(_GOLDEN_VER)",\n  "source": "firmware/golden-base/v$(_GOLDEN_VER)",\n  "app_hex": {\n    "file": "merged.hex",\n    "source_name": "%s",\n    "sha256": "%s"\n  },\n  "net_hex": {\n    "file": "merged_CPUNET.hex",\n    "source_name": "%s",\n    "sha256": "%s"\n  },\n  "updated_at": "%s"\n}\n' "$$_app_name" "$$_ah" "$$_net_name" "$$_nh" "$$_today" > $(GOLDEN_JSON); \
	echo "    APP sha256: $$_ah"; \
	echo "    NET sha256: $$_nh"; \
	echo ""; \
	echo "  [2/2] System Test golden-base..."; \
	rm -rf "$(SYSTEM_GOLDEN)"/*; \
	mkdir -p "$(SYSTEM_GOLDEN)/v$(_GOLDEN_VER)"; \
	cp "$$_app" "$(SYSTEM_GOLDEN)/v$(_GOLDEN_VER)/merged.hex"; \
	cp "$$_net" "$(SYSTEM_GOLDEN)/v$(_GOLDEN_VER)/merged_CPUNET.hex"; \
	cp "$(GOLDEN_JSON)" "$(SYSTEM_GOLDEN)/v$(_GOLDEN_VER)/golden.json"; \
	echo "    $(SYSTEM_GOLDEN)/v$(_GOLDEN_VER)/merged.hex"; \
	echo "    $(SYSTEM_GOLDEN)/v$(_GOLDEN_VER)/merged_CPUNET.hex"; \
	echo ""; \
	echo "=== Golden v$(_GOLDEN_VER) promoted to ALL embed locations ==="

update-golden-fw: promote-golden

check-golden:
	@_gv="$(call program_fw,system,golden_version)"; \
	_fg_app=$$(sha256sum $(GOLDEN_EMBED)/merged.hex 2>/dev/null || shasum -a 256 $(GOLDEN_EMBED)/merged.hex); _fg_app=$${_fg_app%% *}; \
	_fg_net=$$(sha256sum $(GOLDEN_EMBED)/merged_CPUNET.hex 2>/dev/null || shasum -a 256 $(GOLDEN_EMBED)/merged_CPUNET.hex); _fg_net=$${_fg_net%% *}; \
	_sys_dir="$(SYSTEM_GOLDEN)/v$${_gv}"; \
	test -f "$${_sys_dir}/merged.hex" || { echo "ERROR: $${_sys_dir}/merged.hex not found — run make promote-golden"; exit 1; }; \
	_sys_app=$$(sha256sum "$${_sys_dir}/merged.hex" 2>/dev/null || shasum -a 256 "$${_sys_dir}/merged.hex"); _sys_app=$${_sys_app%% *}; \
	_sys_net=$$(sha256sum "$${_sys_dir}/merged_CPUNET.hex" 2>/dev/null || shasum -a 256 "$${_sys_dir}/merged_CPUNET.hex"); _sys_net=$${_sys_net%% *}; \
	if [ "$$_fg_app" != "$$_sys_app" ]; then \
		echo "ERROR: golden APP hex mismatch!"; \
		echo "  flash-golden: $$_fg_app"; \
		echo "  system-test:  $$_sys_app"; \
		echo "  Run: make promote-golden"; \
		exit 1; \
	fi; \
	if [ "$$_fg_net" != "$$_sys_net" ]; then \
		echo "ERROR: golden NET hex mismatch!"; \
		echo "  flash-golden: $$_fg_net"; \
		echo "  system-test:  $$_sys_net"; \
		echo "  Run: make promote-golden"; \
		exit 1; \
	fi; \
	echo "Golden firmware check: OK ($$_fg_app)"

# ----------------------------------------------------------------------------
#  Mock DFU Management
# ----------------------------------------------------------------------------
#   Source of truth: firmware/mock/vVERSION/
#
#   HOW TO BUILD:
#     From omi-cv1-firmware repo (ssh://vps/home/claude/git/omi-cv1-firmware.git):
#       make firmware-build-ota-mock
#     Uses env/ota-mock.conf overlay (strips audio/SD/sensors for small DFU).
#     Output: dfu_application.zip + hex files.
#     Place in firmware/mock/vVERSION/ with a SOURCE.md noting the build.
#
#   HOW TO PROMOTE:
#     make promote-mock                    (reads from config.yaml)
#     make promote-mock VERSION=3.0.999    (override)
#   Copies mock DFU from firmware/mock/vVERSION/ into system test embed.

SYSTEM_MOCK := phases/system/embed/firmware/mock

promote-mock:
	$(eval _MOCK_VER := $(or $(VERSION),$(call program_fw,system,mock_version)))
	@test -n "$(_MOCK_VER)" || { echo "ERROR: set VERSION= or programs.system.firmware.mock_version in config.yaml"; exit 1; }
	@_src="firmware/mock/v$(_MOCK_VER)"; \
	test -d "$$_src" || { echo "ERROR: $$_src not found. Available:"; ls firmware/mock/; exit 1; }; \
	test -f "$$_src/dfu_application.zip" || { echo "ERROR: no dfu_application.zip in $$_src"; exit 1; }; \
	echo "=== Promoting mock DFU v$(_MOCK_VER) ==="; \
	echo "  Source: $$_src"; \
	rm -rf "$(SYSTEM_MOCK)"/*; \
	mkdir -p "$(SYSTEM_MOCK)/v$(_MOCK_VER)"; \
	cp -r "$$_src"/* "$(SYSTEM_MOCK)/v$(_MOCK_VER)/"; \
	_sh=$$(sha256sum "$(SYSTEM_MOCK)/v$(_MOCK_VER)/dfu_application.zip" 2>/dev/null || shasum -a 256 "$(SYSTEM_MOCK)/v$(_MOCK_VER)/dfu_application.zip"); _sh=$${_sh%% *}; \
	echo "  → $(SYSTEM_MOCK)/v$(_MOCK_VER)/"; \
	echo "  dfu_application.zip sha256: $$_sh"; \
	echo "=== Mock v$(_MOCK_VER) promoted ==="

# ============================================================================
#  Builder Setup (cross-compile toolchains for all 3 platforms)
# ============================================================================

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

# $(call do_build,cmd_path,binary_name,goos,goarch,program_id)
define do_build
	$(eval _suffix := $(if $(filter windows,$(3)),.exe,))
	$(eval _display := $(call os_display,$(3),$(4)))
	$(eval _pver := $(if $(ANF_PROGRAM_VERSION),$(patsubst v%,%,$(ANF_PROGRAM_VERSION)),$(call program_ver,$(5))))
	$(eval _dirname := $(2)-$(_pver)-$(_display))
	$(eval _binname := $(2)$(_suffix))
	@echo "  Building $(_dirname)..."
	@_tmp=$$(mktemp -d) && \
	mkdir -p "$$_tmp/$(_dirname)/runs" && \
	_extra_ldflags=""; \
	if [ "$(5)" = "flash-golden" ] && [ -f phases/flashgolden/embed/merged.hex ]; then \
		_ah=$$(sha256sum phases/flashgolden/embed/merged.hex 2>/dev/null || shasum -a 256 phases/flashgolden/embed/merged.hex 2>/dev/null); _ah=$${_ah%% *}; \
		_nh=$$(sha256sum phases/flashgolden/embed/merged_CPUNET.hex 2>/dev/null || shasum -a 256 phases/flashgolden/embed/merged_CPUNET.hex 2>/dev/null); _nh=$${_nh%% *}; \
		_extra_ldflags="-X '/station.AppHash=$$_ah' -X '/station.NetHash=$$_nh'"; \
	fi; \
	if [ "$(5)" = "system" ] || [ "$(5)" = "mfg" ] || [ "$(5)" = "mfg-fast" ]; then \
		_gv=$$($(YQ) '.programs.system.firmware.golden_version' $(REV_CONFIG) 2>/dev/null); \
		_mv=$$($(YQ) '.programs.system.firmware.mock_version' $(REV_CONFIG) 2>/dev/null); \
		_sys_app="phases/system/embed/firmware/golden-base/v$${_gv}/merged.hex"; \
		_sys_net="phases/system/embed/firmware/golden-base/v$${_gv}/merged_CPUNET.hex"; \
		if [ -n "$$_sys_app" ]; then _ah=$$(sha256sum "$$_sys_app" 2>/dev/null || shasum -a 256 "$$_sys_app" 2>/dev/null); _ah=$${_ah%% *}; \
		  if [ -n "$$_sys_net" ]; then _nh=$$(sha256sum "$$_sys_net" 2>/dev/null || shasum -a 256 "$$_sys_net" 2>/dev/null); _nh=$${_nh%% *}; fi; \
		  _extra_ldflags="-X '/station.AppHash=$$_ah' -X '/station.NetHash=$$_nh'"; \
		fi; \
		if [ -n "$$_gv" ]; then _extra_ldflags="$$_extra_ldflags -X '/station.GoldenBaseVersion=$$_gv'"; fi; \
		if [ -n "$$_mv" ]; then _extra_ldflags="$$_extra_ldflags -X '/station.MockFWVersion=$$_mv'"; fi; \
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

# $(call package_program,cmd_path,binary_name,program_id)
define package_program
	@echo "=== Packaging $(2) v$(call program_ver,$(3)) ==="
	@echo "  Station: $(STATION_ID)"
	@echo "  Mode: $(or $(BUILD_MODE),local)"
	@echo ""
	@if [ ! -f config.yaml ] && [ -f config.yaml.example ]; then \
		echo "  Copying config.yaml.example → config.yaml"; \
		cp config.yaml.example config.yaml; \
	fi
	@if [ ! -f revisions/hw$(BOARD_REV)/config.yaml ] && [ -f revisions/hw$(BOARD_REV)/config.yaml.example ]; then \
		echo "  Copying revisions/hw$(BOARD_REV)/config.yaml.example → config.yaml"; \
		cp revisions/hw$(BOARD_REV)/config.yaml.example revisions/hw$(BOARD_REV)/config.yaml; \
	fi
	@if [ -f .gitmodules ] && [ ! -f sdk/anandfactory-sdk/go.mod ]; then \
		echo "  Initializing SDK submodules..."; \
		git submodule update --init sdk/anandfactory-sdk sdk/anf-station-sdk 2>&1 | sed 's/^/    /'; \
	fi
	@mkdir -p $(BUILDDIR)
	$(if $(and $(GOOS),$(GOARCH)), \
		$(call do_build,$(1),$(2),$(GOOS),$(GOARCH),$(3)), \
		$(call do_build,$(1),$(2),darwin,arm64,$(3)) \
		$(call do_build,$(1),$(2),linux,amd64,$(3)) \
		$(call do_build,$(1),$(2),windows,amd64,$(3)))
endef

platform-anf-package-provision:
	$(call package_program,./cmd/omi-provision,omi-provision$(HWREV_SUFFIX),provision)

platform-anf-package-fct:
	$(call package_program,./cmd/omi-fct,omi-fct$(HWREV_SUFFIX),fct)

platform-anf-package-rf:
	$(call package_program,./cmd/omi-rf,omi-rf$(HWREV_SUFFIX),rf)

platform-anf-package-acoustic:
	$(call package_program,./cmd/omi-acoustic,omi-acoustic$(HWREV_SUFFIX),acoustic)

platform-anf-package-slt:
	$(call package_program,./cmd/omi-slt,omi-slt$(HWREV_SUFFIX),slt)

platform-anf-package-system:
	$(call package_program,./cmd/omi-system,omi-system$(HWREV_SUFFIX),system)

platform-anf-package-flash-golden:
	$(call package_program,./cmd/omi-flash-golden,omi-flash-golden$(HWREV_SUFFIX),flash-golden)

platform-anf-package-power-profile:
	$(call package_program,./cmd/omi-power-profile,omi-power-profile$(HWREV_SUFFIX),power-profile)

platform-anf-package-mfg:
	$(call package_program,./cmd/mfg,omi-mfg$(HWREV_SUFFIX),mfg)

platform-anf-package-mfg-fast:
	$(call package_program,./cmd/mfg-fast,omi-mfg-fast$(HWREV_SUFFIX),mfg-fast)

# ============================================================================
#  Build config sync
# ============================================================================

ANF_ALL_PROGRAMS := provision fct rf acoustic slt system flash-golden

programs-sync:
	@echo "=== Syncing build configs to platform ==="
	@_cfgread() { $(CFGMERGE) $(ROOT_CONFIG) $(REV_CONFIG) | $(YQ) ".$$1" 2>/dev/null; }; \
	_sync() { \
		_pid=$$1; _cmd=$$2; \
		_ver=$$($(ANF_CLI) programs get "$$_pid" 2>/dev/null \
			| grep -o '"config_version": *[0-9]*' | grep -o '[0-9]*' || echo 0); \
		$(ANF_CLI) programs update "$$_pid" \
			"repo_url=$(ANF_REPO)" "repo_ref=$(ANF_REF)" "build_cmd=$$_cmd" \
			"if_match=$$_ver" 2>&1; \
		if [ $$? -ne 0 ]; then \
			echo "REJECTED: config was modified by someone else (v$$_ver stale)"; \
			return 1; \
		fi; \
		echo "OK (v$$_ver → v$$(($$_ver + 1)))"; \
	}; \
	for prog in $(ANF_ALL_PROGRAMS); do \
		pid=$$(_cfgread "programs.$$prog.id"); \
		echo "  $$prog ($$pid):"; \
		_sync "$$pid" "make platform-anf-package-$$prog BUILD_MODE=platform BOARD_REV=$(BOARD_REV)" || exit 1; \
	done; \
	pid=$$(_cfgread "programs.mfg.id"); \
	if [ -n "$$pid" ]; then \
		echo "  mfg ($$pid):"; \
		_sync "$$pid" "make platform-anf-package-mfg BUILD_MODE=platform BOARD_REV=$(BOARD_REV)" || exit 1; \
	fi; \
	pid=$$(_cfgread "programs.mfg-fast.id"); \
	if [ -n "$$pid" ]; then \
		echo "  mfg-fast ($$pid):"; \
		_sync "$$pid" "make platform-anf-package-mfg-fast BUILD_MODE=platform BOARD_REV=$(BOARD_REV)" || exit 1; \
	fi; \
	echo "  Done."

# ============================================================================
#  Deploy internals — called by `make deploy`, not directly
# ============================================================================

ANF_CLI       := $(subst \,/,$(HOME))/bin/anandfactory
ANF_REPO      := claude@100.125.36.102:/home/claude/git/omi-test-station.git
ANF_REF       := main
ANF_VPS_BARE  := /home/claude/git/omi-test-station.git
ANF_DL_DIR    := $(BUILDDIR)/downloads
TARGET_OS     ?= darwin-arm64
ANF_STATION   := $(ANF_STATION_UUID)
ANF_ORG       ?= andf

# Pushes code + all local tags. Fails if a local tag conflicts with remote.
# Fix: git tag -d <stale-tag>  then re-run.
_deploy-push:
	@echo "=== Pushing to VPS ==="
	@git push origin main --tags 2>&1 | sed 's/^/  /'

# Creates a DRAFT release. Fails if VERSION already exists for this program.
# To redo: bump VERSION, or delete the draft: anandfactory releases delete <id>
_deploy-release:
	@test -n "$(VERSION)" || { echo "Usage: make _deploy-release PROGRAM=fct VERSION=v3.0.0"; exit 1; }
	@pid=$(call program_id,$(PROGRAM)); \
	test -n "$$pid" || { echo "Unknown PROGRAM=$(PROGRAM)"; exit 1; }; \
	echo "=== Releasing $(PROGRAM) $(VERSION) ==="; \
	REF=$$(ssh vps "cd $(ANF_VPS_BARE) && git rev-parse refs/heads/main" 2>/dev/null); \
	test -n "$$REF" || { echo "  ERROR: cannot resolve HEAD on VPS — push first"; exit 1; }; \
	echo "  Commit: $$REF"; \
	RID=$$($(ANF_CLI) releases create "$$pid" "$(VERSION)" build_ref="$$REF" $(if $(NOTES),notes="$(NOTES)",) --output-json \
		| python3 -Ic "import sys,json; print(json.load(sys.stdin)['id'])" 2>/dev/null); \
	test -n "$$RID" || { echo "  ERROR: Create failed (exists?)"; exit 1; }; \
	echo "  Release: $$RID (draft)"

# Triggers cross-compile on triassic-4. Clones from VPS bare repo.
_deploy-build:
	@pid=$(call program_id,$(PROGRAM)); \
	test -n "$$pid" || { echo "Unknown PROGRAM=$(PROGRAM)"; exit 1; }; \
	echo "=== Building $(PROGRAM) $(VERSION) on $(STATION) ($(TARGET_OS)) ==="; \
	$(ANF_CLI) --org $(ANF_ORG) stations build "$(ANF_STATION)" "$(TARGET_OS)" --program "$$pid" \
		$(if $(VERSION),--version "$(VERSION)",) \
		&& echo "  Done." || { echo "  FAILED"; exit 1; }

# Downloads the built binary zip from platform.
_deploy-download:
	@mkdir -p $(ANF_DL_DIR)
	@pid=$(call program_id,$(PROGRAM)); \
	test -n "$$pid" || { echo "Unknown PROGRAM=$(PROGRAM)"; exit 1; }; \
	echo "=== Downloading $(PROGRAM) ($(TARGET_OS)) ==="; \
	$(ANF_CLI) --org $(ANF_ORG) stations download "$(ANF_STATION)" "$(TARGET_OS)" --program "$$pid" 2>&1 | tail -1; \
	DL=$$(ls -t omi-*.zip station-*.zip 2>/dev/null | head -1); \
	test -n "$$DL" || { echo "  ERROR: no download — run platform-anf-build first"; exit 1; }; \
	mv -f "$$DL" $(ANF_DL_DIR)/$(PROGRAM)-$(TARGET_OS).zip \
		&& echo "  Saved: $(ANF_DL_DIR)/$(PROGRAM)-$(TARGET_OS).zip"

# Extracts binary to a fresh temp dir and runs standalone — same as a manufacturer.
# Binary is fully self-contained: ldflags for identity/tokens, auto-detect for instruments.
_deploy-run:
	@ORIG="$$(pwd)"; \
	ZIP="$$ORIG/$(ANF_DL_DIR)/$(PROGRAM)-$(TARGET_OS).zip"; \
	test -f "$$ZIP" || { echo "No build. Run: make platform-anf-download PROGRAM=$(PROGRAM)"; exit 1; }; \
	DIR=$$(mktemp -d /tmp/anf-deploy-run.XXXXXX); \
	echo "=== Manufacturer simulation ==="; \
	echo "  Temp dir: $$DIR (clean — no config.yaml)"; \
	unzip -qo "$$ZIP" -d "$$DIR"; \
	BIN=$$(ls "$$DIR"/*/omi-$(PROGRAM)* "$$DIR"/*/omi-mfg* 2>/dev/null | head -1); \
	test -n "$$BIN" || { echo "ERROR: binary not found in $$ZIP"; rm -rf "$$DIR"; exit 1; }; \
	chmod +x "$$BIN"; \
	echo "  Binary:  $$(basename $$BIN)"; \
	echo ""; \
	( cd "$$(dirname $$BIN)" && \
		"./$$(basename $$BIN)" run ); \
	_rc=$$?; \
	mkdir -p "$$ORIG/runs"; \
	cp -r "$$DIR"/*/runs/* "$$ORIG/runs/" 2>/dev/null || true; \
	rm -rf "$$DIR"; \
	exit $$_rc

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

# ─── Mirror ──────────────────────────────────────────────────────────

mirror: ## Push to GitHub mirror
	@git remote get-url github >/dev/null 2>&1 || git remote add github https://github.com/ANandFactory/omi-test-station.git
	git push github --all
	git push github --tags
	@echo "✓ Mirrored to github.com/ANandFactory/omi-test-station"

