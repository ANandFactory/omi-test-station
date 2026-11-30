package esp32

import (
	"context"

	"anf-station-sdk/station"
)

func init() {
	station.RegisterPlatformSetup("esptool", esp32Setup)
	station.RegisterPlatformSetup("esp32", esp32Setup)
}

func esp32Setup(flags *station.InstrumentFlags, baud int, set *station.InstrumentSet) error {
	port := flags.Programmer.Address
	if port == "" {
		p, err := station.AutoDetectUART()
		if err != nil {
			return err
		}
		port = p
	}

	switch flags.Programmer.Backend {
	case "esptool":
		set.Programmer = NewEsptoolProgrammer(port)
		set.DUTIdentifier = NewEsptoolIdentifier(port)
	default:
		set.DUTIdentifier = &identityStub{}
	}

	// Use a lightweight stub so CheckCapabilities sees UART as present,
	// but phases open their own serial connection directly.
	set.UART = &uartStub{port: port}
	return nil
}

type identityStub struct{}

func (i *identityStub) Name() string                       { return "esp32-identity-stub" }
func (i *identityStub) Open(_ context.Context) error        { return nil }
func (i *identityStub) Close() error                        { return nil }
func (i *identityStub) IsOpen() bool                        { return true }
func (i *identityStub) ReadSerial() string                  { return "" }
func (i *identityStub) ReadChipUID() string                 { return "" }
func (i *identityStub) ReadBoardRev() string                { return "" }
func (i *identityStub) HasCachedIdentity() bool             { return false }
func (i *identityStub) ReadHardwareIDs() station.HardwareIDs {
	return station.HardwareIDs{ChipFamily: "ESP32-S3"}
}

type uartStub struct{ port string }

func (u *uartStub) Name() string                  { return "esp32-uart-stub" }
func (u *uartStub) Open(_ context.Context) error    { return nil }
func (u *uartStub) Close() error                   { return nil }
func (u *uartStub) IsOpen() bool                   { return true }
func (u *uartStub) Port() string                   { return u.port }
func (u *uartStub) Send(cmd string) error          { return nil }
func (u *uartStub) ReadLine() (string, error)      { return "", nil }
func (u *uartStub) Flush() error                   { return nil }
func (u *uartStub) SetTimeout(ms int)              {}
