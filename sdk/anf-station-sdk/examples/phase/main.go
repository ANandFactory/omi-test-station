// Example entry point — copy to your product repo as cmd/fct/main.go
package main

import (
	"my-test-station/phases/fct"

	"anf-station-sdk/station"
	_ "anf-station-sdk/nrf" // registers J-Link/nrfutil instrument factories
	// _ "anf-station-sdk/esp32" // uncomment for ESP32 products
)

func init() {
	station.SetProduct(station.ProductConfig{
		Name:         "My Product",
		PartNumber:   "MY-PROD-NRF5340",
		ShortName:    "MyProd",
		EnvPrefix:    "MY",
		ConfigEnvVar: "MY_CONFIG",
		ConfigDir:    "my-test-station",
	})
}

func main() { station.RunSingle(fct.New()) }

// For a multi-phase manufacturing pipeline (Provision → FCT → System → Flash Golden):
//
//   func main() {
//       station.RunMultiV2("my-mfg", []station.Phase{
//           provision.New(), fct.New(), system.New(), flashgolden.New(),
//       })
//   }

