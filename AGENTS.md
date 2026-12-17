# omi-test-station — Agent Guide

1. **Makefile.** `make help` for all targets. `make dev PROGRAM=x` to build+run locally. `make test` before every commit.
2. **Config.** `config.yaml` is the only file you edit — versions, instruments, station identity. HW5.1 uses 3.1.x versioning.
3. **Deploy.** Three commands, always in order:
   - `make deploy PROGRAM=x` — push, build, download, run on hardware. Release stays DRAFT. The platform-built binary auto-uploads results to ANF.
   - Verify the ANF report: `anandfactory program-releases runs <release_id> --json` → get `run_id`, then `anandfactory runs get <station_id> <run_id> --json` → `report_url`. Never skip this.
   - `make promote PROGRAM=x` — publish to manufacturers. Only after a passing report from `make deploy`.
4. **Git.** Branch → merge → push. No PRs. Delete branch after. `make fmt` to format. `make lint` to check.
5. **Hardware.** Real board with J-Link required. `make doctor` to verify setup.
6. **SDK submodules.** `sdk/anf-station-sdk` and `sdk/anandfactory-sdk` are git submodules with local `replace` directives — edit SDK files and `make dev` picks them up instantly. Submodule refs only matter at commit time. For cross-repo features: create matching branch names, commit+push SDK first, then parent. See Makefile header for the full flow.

Budget: 6 lines. Need more? Read `docs/` or ask Thinh.
