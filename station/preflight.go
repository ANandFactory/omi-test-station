package station

import (
	"fmt"
	"time"
)

func PreflightProvisioningFor(jlinkSerial string) error {
	if jlinkSerial == "" {
		detected, err := DetectJLink()
		if err != nil || detected == "" {
			return fmt.Errorf("cannot verify provisioning — no J-Link probe found\n\n" +
				"Connect J-Link to the device, or run with --jlink <serial>")
		}
		jlinkSerial = detected
	}

	fmt.Println("=== Preflight ===")
	fmt.Printf("  [OK]   J-Link probe — %s\n", jlinkSerial)

	serial := ReadUICRSerial(jlinkSerial)
	RunNrfjprog("--reset", "-f", "NRF53", "--snr", jlinkSerial)
	KillJLink()
	time.Sleep(1 * time.Second)

	if serial != "" {
		fmt.Printf("  [OK]   Device provisioned — %s\n", serial)
		fmt.Println()
		return nil
	}

	chipUID := ReadChipUID(jlinkSerial)
	uidInfo := ""
	if chipUID != "" {
		uidInfo = fmt.Sprintf(" (chip_uid: %s)", chipUID)
	}

	fmt.Printf("  [FAIL] Device provisioned — UICR serial not found%s\n", uidInfo)
	fmt.Println()
	return fmt.Errorf("device must be provisioned before running this phase\n\n"+
		"  The device has no serial number in UICR. Without provisioning,\n"+
		"  test results cannot be linked to a device identity on the platform.\n\n"+
		"  Run:  ./omi-provision run\n"+
		"  Then re-run this phase.")
}

func PreflightProvisioning(jlinkSerial string) error {
	phase := ActivePhase()
	if phase.ID == "provision" {
		return nil
	}

	if jlinkSerial == "" {
		detected, err := DetectJLink()
		if err != nil || detected == "" {
			return fmt.Errorf("cannot verify provisioning — no J-Link probe found\n\n" +
				"Connect J-Link to the device, or run with --jlink <serial>")
		}
		jlinkSerial = detected
	}

	fmt.Println("=== Preflight ===")

	fmt.Printf("  [OK]   J-Link probe — %s\n", jlinkSerial)

	serial := ReadUICRSerial(jlinkSerial)
	RunNrfjprog("--reset", "-f", "NRF53", "--snr", jlinkSerial)
	KillJLink()
	time.Sleep(1 * time.Second)

	if serial != "" {
		fmt.Printf("  [OK]   Device provisioned — %s\n", serial)
		fmt.Println()
		return nil
	}

	chipUID := ReadChipUID(jlinkSerial)
	uidInfo := ""
	if chipUID != "" {
		uidInfo = fmt.Sprintf(" (chip_uid: %s)", chipUID)
	}

	fmt.Printf("  [FAIL] Device provisioned — UICR serial not found%s\n", uidInfo)
	fmt.Println()
	return fmt.Errorf("device must be provisioned before running %s\n\n"+
		"  The device has no serial number in UICR. Without provisioning,\n"+
		"  test results cannot be linked to a device identity on the platform.\n\n"+
		"  Run:  ./omi-provision all\n"+
		"  Then re-run this phase.", phase.Name)
}
