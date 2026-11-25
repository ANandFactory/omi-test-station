# nRF5340 Flash & Erase Rules

Rules for APPROTECT handling and erase mode selection on nRF5340 dual-core SoC.
Canonical reference for all flash operations in omi-test-station.

## APPROTECT State Machine

```
                    ┌──────────────┐
     Power-on ───►  │ APPROTECT=ON │  (golden/production FW enables it on boot)
                    └──────┬───────┘
                           │
                    nrfjprog --recover
                    (or nrfutil device recover)
                           │
                    ┌──────▼───────┐
                    │ APPROTECT=OFF│  (debug port unlocked, flash+UICR wiped)
                    └──────┬───────┘
                           │
                    Flash FW + boot
                           │
                    ┌──────▼───────┐
                    │ APPROTECT=ON │  (if FW enables APPROTECT)
                    └──────────────┘
```

## Rules

### Rule 1: Always use ERASE_ALL for flash

ERASE_ALL is per-core erase. It erases the flash and UICR for one core only.

Never use ERASE_CTRL_AP. It triggers the CTRL-AP ERASEALL mechanism which erases
the entire chip (both APP and NET cores). Flashing APP then NET with ERASE_CTRL_AP
wipes the APP firmware when the NET core is erased.

### Rule 2: Recover before flash when APPROTECT is active

ERASE_ALL cannot work when APPROTECT is active (debug port blocked).
Call `nrfjprog --recover` or `nrfutil device recover` first.

Know the APPROTECT state at every point in the pipeline:
- After recover: OFF
- After Provision (no FW booted): OFF
- After any golden/production FW boots: ON

### Rule 3: UICR serial travels in RunContext, not in hardware

During a pipeline run, the serial number lives in `RunContext.PipelineSerial`.
UICR is restored exactly once at the end — the final step of Flash Golden.
No mid-pipeline UICR preservation needed.

### Rule 4: Flash Golden is the shipping gate

Flash Golden is the last pipeline phase. It must:
1. Recover (unlock APPROTECT from System test's golden FW)
2. Flash production APP+NET firmware (ERASE_ALL)
3. Restore UICR serial + board_rev
4. Verify UICR readback matches expected serial

A device that passes Flash Golden is ready to ship.

## Pipeline APPROTECT State

```
Phase              APPROTECT    Erase Mode     UICR
─────────────────────────────────────────────────────
Provision          OFF          (no flash)     Written
System test flash  OFF          ERASE_ALL      Wiped (OK — serial in RunContext)
  golden FW boots  ON           —              —
  tests run...     ON           —              —
Flash Golden       ON           —              —
  → recover        OFF          —              Wiped
  → flash APP+NET  OFF          ERASE_ALL      Wiped
  → restore UICR   OFF          —              Restored
  → verify serial  OFF          —              Verified ✓
```

## Erase Modes Reference (nrfutil)

| Mode | Scope | APPROTECT | Use When |
|------|-------|-----------|----------|
| ERASE_ALL | Per-core flash+UICR | Must be OFF | Default for all flash operations |
| ERASE_CTRL_AP | Entire chip (both cores) | Works when ON | NEVER — use recover + ERASE_ALL instead |
| ERASE_RANGES_TOUCHED_BY_FIRMWARE | Only hex ranges | Must be OFF | Standalone mode preserving UICR |
| ERASE_NONE | Nothing | Must be OFF | Verify-only operations |
