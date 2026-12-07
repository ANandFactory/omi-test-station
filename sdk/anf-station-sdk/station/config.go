package station

import "fmt"

func ValidateStation() error {
	if StationID == "" {
		return fmt.Errorf("station identity is missing -- this binary was not built correctly")
	}
	if HasCredentials() && ANFProgramID == "" {
		return fmt.Errorf("platform credentials found but program ID is missing\n\n" +
			"Build with: make build PROGRAM=<phase> ANF_PROGRAM_ID=8b2b4615-... ...")
	}
	return nil
}
