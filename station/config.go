package station

import "fmt"

func ValidateStation() error {
	if StationID == "" {
		return fmt.Errorf("this binary was not built with a station ID\n\n" +
			"Build with: make build-fct STATION_ID=FCT-SZ-01 PROGRAM_ID=<uuid> ...")
	}
	if ProgramID == "" {
		return fmt.Errorf("this binary was not built with a program ID\n\n" +
			"Build with: make build-fct PROGRAM_ID=8b2b4615-... STATION_ID=... ...")
	}
	return nil
}
