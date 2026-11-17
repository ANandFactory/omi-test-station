#!/bin/bash
# Setup cross-compilation toolchains for building all 3 platform binaries.
# Run once on the builder (triassic-4). Idempotent — safe to re-run.
# Usage: scripts/builder/setup-cross-compile.sh [--linux] [--windows] [--darwin] [--all]
set -e

OPUS_VERSION="1.5.2"
ZIG_VERSION="0.17.1"
VPS_ASSETS="claude@100.125.36.102:/home/claude/builder-assets"

log() { echo "=== $1 ==="; }
ok()  { echo "  ✓ $1"; }
skip() { echo "  · $1 (already installed)"; }

setup_linux() {
  log "Linux native (libopus-dev)"
  if pkg-config --exists opus 2>/dev/null; then
    skip "libopus-dev"
  else
    apt-get install -y libopus-dev >/dev/null 2>&1
    ok "installed libopus-dev"
  fi
}

setup_windows() {
  log "Windows cross-compile (mingw-w64 + libopus)"

  # mingw compiler
  if which x86_64-w64-mingw32-gcc >/dev/null 2>&1; then
    skip "gcc-mingw-w64-x86-64-posix"
  else
    apt-get install -y gcc-mingw-w64-x86-64-posix >/dev/null 2>&1
    ok "installed gcc-mingw-w64-x86-64-posix"
  fi

  # cross-built libopus for Windows
  if [ -f /opt/opus-mingw64/lib/libopus.a ]; then
    skip "libopus for Windows (/opt/opus-mingw64)"
  else
    echo "  Building libopus $OPUS_VERSION for Windows..."
    _build=$(mktemp -d)
    cd "$_build"
    if [ -f /tmp/opus-$OPUS_VERSION.tar.gz ]; then
      cp /tmp/opus-$OPUS_VERSION.tar.gz .
    else
      curl -sL "https://downloads.xiph.org/releases/opus/opus-$OPUS_VERSION.tar.gz" -o opus.tar.gz 2>/dev/null \
        || scp "$VPS_ASSETS/opus-$OPUS_VERSION.tar.gz" opus.tar.gz 2>/dev/null \
        || { echo "  ERROR: cannot download opus source"; return 1; }
      mv opus.tar.gz /tmp/opus-$OPUS_VERSION.tar.gz
      cp /tmp/opus-$OPUS_VERSION.tar.gz opus.tar.gz
    fi
    tar xzf opus.tar.gz 2>/dev/null || tar xzf /tmp/opus-$OPUS_VERSION.tar.gz
    cd opus-*/
    CFLAGS="-O2 -U_FORTIFY_SOURCE -D_FORTIFY_SOURCE=0" \
      ./configure --host=x86_64-w64-mingw32 --prefix=/opt/opus-mingw64 \
      --enable-static --disable-shared --disable-doc --disable-extra-programs \
      >/dev/null 2>&1
    make -j"$(nproc)" >/dev/null 2>&1
    make install >/dev/null 2>&1
    rm -rf "$_build"
    ok "built libopus for Windows at /opt/opus-mingw64"
  fi
}

setup_darwin() {
  log "macOS cross-compile (zig + libopus + SDK stubs)"

  # zig compiler
  if zig version 2>/dev/null | grep -qE "^0\.(1[7-9]|[2-9])"; then
    skip "zig $(zig version)"
  else
    echo "  Installing zig $ZIG_VERSION..."
    cd /tmp
    curl -sL "https://ziglang.org/download/$ZIG_VERSION/zig-x86_64-linux-$ZIG_VERSION.tar.xz" -o zig.tar.xz 2>/dev/null \
      || scp "$VPS_ASSETS/zig-x86_64-linux-$ZIG_VERSION.tar.xz" zig.tar.xz
    rm -rf "/opt/zig-x86_64-linux-$ZIG_VERSION"
    cd /opt && tar xJf /tmp/zig.tar.xz
    ln -sf "/opt/zig-x86_64-linux-$ZIG_VERSION/zig" /usr/local/bin/zig
    rm -f /tmp/zig.tar.xz
    ok "installed zig $ZIG_VERSION"
  fi

  # zig wrapper script
  WRAPPER_SRC="$(cd "$(dirname "$0")" && pwd)/zig-cc-darwin-arm64"
  if [ -f /usr/local/bin/zig-cc-darwin-arm64 ] && diff -q "$WRAPPER_SRC" /usr/local/bin/zig-cc-darwin-arm64 >/dev/null 2>&1; then
    skip "zig-cc-darwin-arm64 wrapper"
  else
    cp "$WRAPPER_SRC" /usr/local/bin/zig-cc-darwin-arm64
    chmod +x /usr/local/bin/zig-cc-darwin-arm64
    ok "installed zig-cc-darwin-arm64 wrapper"
  fi

  # cross-built libopus for macOS/arm64
  if [ -f /opt/opus-darwin-arm64/lib/libopus.a ]; then
    skip "libopus for macOS (/opt/opus-darwin-arm64)"
  else
    echo "  Building libopus $OPUS_VERSION for macOS/arm64 via zig..."
    _build=$(mktemp -d)
    cd "$_build"
    if [ -f /tmp/opus-$OPUS_VERSION.tar.gz ]; then
      cp /tmp/opus-$OPUS_VERSION.tar.gz opus.tar.gz
    else
      curl -sL "https://downloads.xiph.org/releases/opus/opus-$OPUS_VERSION.tar.gz" -o opus.tar.gz 2>/dev/null \
        || scp "$VPS_ASSETS/opus-$OPUS_VERSION.tar.gz" opus.tar.gz
      cp opus.tar.gz /tmp/opus-$OPUS_VERSION.tar.gz
    fi
    tar xzf opus.tar.gz
    cd opus-*/
    CC="zig cc -target aarch64-macos" AR="zig ar" RANLIB="zig ranlib" CFLAGS="-O2" \
      ./configure --host=aarch64-apple-darwin --prefix=/opt/opus-darwin-arm64 \
      --enable-static --disable-shared --disable-doc --disable-extra-programs \
      >/dev/null 2>&1
    make -j"$(nproc)" >/dev/null 2>&1
    make install >/dev/null 2>&1
    rm -rf "$_build"
    ok "built libopus for macOS at /opt/opus-darwin-arm64"
  fi

  # macOS SDK TBD stubs
  if [ -d /opt/macos-sdk/System/Library/Frameworks/CoreFoundation.framework ]; then
    skip "macOS SDK stubs (/opt/macos-sdk)"
  else
    echo "  Installing macOS SDK stubs..."
    mkdir -p /opt/macos-sdk
    scp "$VPS_ASSETS/macos-sdk-stubs.tar.gz" /tmp/macos-sdk-stubs.tar.gz 2>/dev/null \
      || { echo "  ERROR: cannot fetch macOS SDK stubs from VPS"; return 1; }
    cd /opt/macos-sdk && tar xzf /tmp/macos-sdk-stubs.tar.gz
    rm -f /tmp/macos-sdk-stubs.tar.gz
    ok "installed macOS SDK stubs at /opt/macos-sdk"
  fi
}

# Parse args
targets=()
for arg in "$@"; do
  case "$arg" in
    --linux)   targets+=(linux) ;;
    --windows) targets+=(windows) ;;
    --darwin)  targets+=(darwin) ;;
    --all)     targets=(linux windows darwin) ;;
    --help|-h) echo "Usage: $0 [--linux] [--windows] [--darwin] [--all]"; exit 0 ;;
    *) echo "Unknown arg: $arg"; exit 1 ;;
  esac
done
[ ${#targets[@]} -eq 0 ] && targets=(linux windows darwin)

for t in "${targets[@]}"; do
  setup_"$t"
done

echo ""
echo "Done. Cross-compile deps ready for: ${targets[*]}"
