package station

import "fmt"

// PlatformSetup creates hardware-platform-specific instruments (programmer, DUT identifier, UART)
// and assigns them to the InstrumentSet. Called by BuildInstrumentSet.
// Registered by chip family packages (nrf/, esp32/) at init() time.
type PlatformSetup func(flags *InstrumentFlags, baud int, set *InstrumentSet) error

var platformSetups = map[string]PlatformSetup{}

func RegisterPlatformSetup(backend string, setup PlatformSetup) {
	platformSetups[backend] = setup
}

func registeredBackends() []string {
	var out []string
	for k := range platformSetups {
		out = append(out, k)
	}
	return out
}

func resolvePlatformSetup(backend string) (PlatformSetup, error) {
	if backend == "" || backend == "auto" {
		for _, try := range []string{"jlink", "esptool"} {
			if s, ok := platformSetups[try]; ok {
				return s, nil
			}
		}
		if len(platformSetups) == 1 {
			for _, s := range platformSetups {
				return s, nil
			}
		}
		return nil, fmt.Errorf("no platform setup registered (import _ \"anf-station-sdk/nrf\" or _ \"anf-station-sdk/esp32\")")
	}
	if s, ok := platformSetups[backend]; ok {
		return s, nil
	}
	return nil, fmt.Errorf("unknown programmer backend: %q (registered: %v)", backend, registeredBackends())
}
