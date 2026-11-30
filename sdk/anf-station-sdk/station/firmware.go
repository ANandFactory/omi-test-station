package station

var (
	appHex       []byte
	netHex       []byte
	currentPhase PhaseConfig
)

func Init(phase PhaseConfig, app, net []byte) {
	currentPhase = phase
	appHex = app
	netHex = net
}

func SetFirmware(app, net []byte) {
	appHex = app
	netHex = net
}

func ActivePhase() PhaseConfig {
	return currentPhase
}

func AppHex() []byte { return appHex }
func NetHex() []byte { return netHex }
