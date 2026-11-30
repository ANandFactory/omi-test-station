package station

import (
	_ "anf-station-sdk/nrf"
	sdk "anf-station-sdk/station"
)

func init() {
	sdk.SetProduct(sdk.ProductConfig{
		Name:         "Omi CV1 Wearable",
		PartNumber:   "OMI-CV1-NRF5340",
		ShortName:    "Omi CV1",
		EnvPrefix:    "OMI",
		ConfigEnvVar: "OMI_CONFIG",
		ConfigDir:    "omi-test-station",
	})
}
