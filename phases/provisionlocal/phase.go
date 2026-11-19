package provisionlocal

import (
	"fmt"
	"time"

	"omi-test-station/station"
)

type localProvisionPhase struct{}

func New() station.Phase { return &localProvisionPhase{} }

func (p *localProvisionPhase) Info() station.PhaseInfo {
	return station.PhaseInfo{
		ID:         "provision",
		Name:       "Provision (Local)",
		FullName:   "Local Device Provisioning",
		Stage:      "provision",
		Purpose:    "Provision — Local Identity from FICR (no platform API)",
		BinaryName: "omi-provision-local",
		Capabilities: station.Capabilities{
			Programmer:    station.Required,
			DUTIdentifier: station.Required,
		},
		RequiresEraseAll: true,
	}
}

func (p *localProvisionPhase) Run(ctx *station.RunContext) (*station.PhaseResult, error) {
	info := p.Info()
	result := &station.PhaseResult{
		Meta:       map[string]string{},
		GroupOrder: []string{"Setup", "Tests"},
	}

	ctx.DetectJLinkIfNeeded()

	if err := ctx.CreateRunDir(info.ID); err != nil {
		return result, fmt.Errorf("create run dir: %w", err)
	}
	ctx.PrintHeader(info.Name, info.FullName)

	jlink := ctx.JLink
	if jlink == "" {
		return result, fmt.Errorf("no J-Link probe detected")
	}

	t0 := time.Now()

	// Step 1: Recover APP core — ERASEALL covers both cores on nRF5340
	fmt.Println("Recovering device...")
	out, err := station.RunNrfjprog("--recover", "-f", "NRF53", "--coprocessor", "CP_APPLICATION", "--snr", jlink)
	if err != nil {
		result.Results = append(result.Results, station.TestResult{
			TestID: "recover", Verdict: "FAIL", Detail: fmt.Sprintf("recover APP: %s", out),
		})
		return result, fmt.Errorf("recover APP: %w", err)
	}
	station.KillJLink()
	recoverMs := int(time.Since(t0).Milliseconds())
	result.Results = append(result.Results, station.SetupMeasured("recover", "PASS",
		recoverMs, 0, 30000, "ms", "APP core recovered — ERASEALL unlocks both cores", recoverMs))

	// Step 2: Read FICR chip_uid
	chipUID := station.ReadChipUID(jlink)
	if chipUID == "" {
		result.Results = append(result.Results, station.TestResult{
			TestID: "ficr_read", Verdict: "FAIL", Detail: "Cannot read FICR chip_uid after recovery",
		})
		return result, fmt.Errorf("cannot read FICR chip_uid")
	}
	result.Results = append(result.Results, station.TestResult{
		TestID: "ficr_read", Verdict: "PASS", Measured: chipUID, Units: "hex",
		Detail: fmt.Sprintf("FICR.DEVICEID: %s", chipUID),
	})

	// Step 3: Generate local serial
	serial := "LOCAL-" + chipUID
	fmt.Printf("  Chip UID:  %s\n", chipUID)
	fmt.Printf("  Serial:    %s (local mode)\n", serial)

	// Step 4: Write serial to UICR cache
	fmt.Println("Writing UICR serial cache...")
	if err := station.WriteUICRSerial(jlink, serial); err != nil {
		result.Results = append(result.Results, station.TestResult{
			TestID: "write_serial", Verdict: "FAIL", Group: "Tests", Detail: err.Error(),
		})
		return result, fmt.Errorf("write UICR serial: %w", err)
	}
	result.Results = append(result.Results, station.TestResult{
		TestID: "write_serial", Verdict: "PASS", Group: "Tests", Measured: serial, Units: "serial",
		Detail: fmt.Sprintf("%s -> UICR.CUSTOMER", serial),
	})

	// Step 5: Verify UICR readback
	readback := station.ReadUICRSerial(jlink)
	if readback != serial {
		result.Results = append(result.Results, station.TestResult{
			TestID: "verify_serial", Verdict: "FAIL", Group: "Tests",
			Measured: readback, LowerLimit: serial, UpperLimit: serial,
			Comparator: "EQ", Units: "serial",
			Detail: fmt.Sprintf("readback mismatch: got %q, expected %q", readback, serial),
		})
		return result, fmt.Errorf("UICR verify failed: got %q, expected %q", readback, serial)
	}
	result.Results = append(result.Results, station.TestResult{
		TestID: "verify_serial", Verdict: "PASS", Group: "Tests",
		Measured: readback, LowerLimit: serial, UpperLimit: serial,
		Comparator: "EQ", Units: "serial",
		Detail: fmt.Sprintf("readback=%s, expected=%s", readback, serial),
	})

	totalMs := int(time.Since(t0).Milliseconds())
	result.Results = append(result.Results, station.SetupMeasured("provision_total", "PASS",
		totalMs, 0, 60000, "ms",
		fmt.Sprintf("Local provision complete: %s → %s (%dms)", chipUID, serial, totalMs),
		totalMs))

	result.Meta["chip_uid"] = chipUID
	result.Meta["provision_serial"] = serial
	result.Meta["provision_mode"] = "local"

	station.KillJLink()

	fmt.Printf("\n  ✓ Device provisioned locally: %s\n\n", serial)
	return result, nil
}

func (p *localProvisionPhase) Doctor() {
	fmt.Println("  Local provision — no external dependencies")
	fmt.Println("  Requires: nrfjprog, J-Link probe")
}
