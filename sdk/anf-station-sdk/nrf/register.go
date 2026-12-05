package nrf

import (
	"fmt"

	"anf-station-sdk/station"
)

func init() {
	for _, backend := range []string{"jlink", "nrfjprog", "nrfutil"} {
		station.RegisterPlatformSetup(backend, nrfSetup)
	}
}

func nrfSetup(flags *station.InstrumentFlags, baud int, set *station.InstrumentSet) error {
	jlinkSerial := flags.Programmer.Address
	if jlinkSerial == "" {
		jlinkSerial = flags.Programmer.Transport
	}

	switch flags.Programmer.Backend {
	case "nrfjprog":
		set.Programmer = NewJLinkProgrammer(jlinkSerial)
	case "jlink", "nrfutil":
		set.Programmer = NewNrfutilProgrammer(jlinkSerial)
	default:
		return fmt.Errorf("unknown programmer backend %q — use nrfutil:<serial> or nrfjprog:<serial>", flags.Programmer.Backend)
	}
	set.DUTIdentifier = NewJLinkDUTIdentifier(jlinkSerial)

	uart := NewJLinkUART(jlinkSerial, baud)
	if flags.UART.Backend != "" && flags.UART.Backend != "auto" {
		port := flags.UART.Backend
		if flags.UART.Transport != "" {
			port = flags.UART.Backend + ":" + flags.UART.Transport
		}
		uart.SetPort(port)
	}
	set.UART = uart

	return nil
}
