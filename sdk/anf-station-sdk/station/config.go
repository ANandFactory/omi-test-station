package station

import "fmt"

func ValidateStation() error {
	if StationID == "" {
		return fmt.Errorf("station identity is missing -- this binary was not built correctly")
	}
	if IsPlatformMode() && ANFProgramID == "" {
		return fmt.Errorf("platform mode requires a program ID\n\n" +
			"Build with: make build-fct ANF_PROGRAM_ID=8b2b4615-... ...")
	}
	return nil
}
