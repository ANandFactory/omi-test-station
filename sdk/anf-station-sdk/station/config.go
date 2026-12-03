package station

import "fmt"

func ValidateStation() error {
	if StationID == "" {
		return fmt.Errorf("this binary was not built with a station ID\n\n" +
			"This binary must be rebuilt with the station identity baked in.\n" +
			"Build with: make deploy PHASE=mfg  (sets STATION_ID via platform build)")
	}
	if IsPlatformMode() && ANFProgramID == "" {
		return fmt.Errorf("platform mode requires a program ID\n\n" +
			"Build with: make build-fct ANF_PROGRAM_ID=8b2b4615-... ...")
	}
	return nil
}
