package nrf

import (
	"fmt"
	"time"

	station "anf-station-sdk/station"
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

	id := NewJLinkDUTIdentifier(jlinkSerial)
	identity, err := station.ResolveIdentity(id, "", "")
	RunNrfutil("device", "reset", "--serial-number", jlinkSerial, "--family", "nrf53")
	KillJLink()
	time.Sleep(1 * time.Second)

	if err != nil {
		chipUID := ReadChipUID(jlinkSerial)
		uidInfo := ""
		if chipUID != "" {
			uidInfo = fmt.Sprintf(" (chip_uid: %s)", chipUID)
		}
		fmt.Printf("  [FAIL] Device provisioned — not found%s\n", uidInfo)
		fmt.Println()
		return fmt.Errorf("device must be provisioned before running this phase\n\n"+
			"  The device has no serial in UICR, local cache, or platform.\n\n"+
			"  Run:  ./omi-provision run\n"+
			"  Then re-run this phase.")
	}

	fmt.Printf("  [OK]   Device provisioned — %s (via %s)\n", identity.Serial, identity.Source)
	fmt.Println()
	return nil
}

func PreflightProvisioning(jlinkSerial string) error {
	prog := station.ActiveProgram()
	if prog.ID == "provision" {
		return nil
	}
	return PreflightProvisioningFor(jlinkSerial)
}
