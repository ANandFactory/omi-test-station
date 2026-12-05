# omi-test-station — Agent Guide

1. **Makefile.** `make help` for all targets. `make dev PROGRAM=x` to build+run. `make deploy PROGRAM=x` to ship.
2. **Config.** `config.yaml` is the only file you edit — versions, instruments, station identity.
3. **Git.** Branch → merge → push. No PRs. Delete branch after.
4. **Test.** `make test` before every commit. `make fmt` to format. `make lint` to check.
5. **Hardware.** Real board with J-Link required. `make doctor` to verify setup.

Budget: 5 lines. Need more? Read `docs/` or ask Thinh.
