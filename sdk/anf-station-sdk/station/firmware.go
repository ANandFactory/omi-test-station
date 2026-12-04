package station

var (
	appHex         []byte
	netHex         []byte
	currentProgram ProgramConfig
)

func Init(prog ProgramConfig, app, net []byte) {
	currentProgram = prog
	appHex = app
	netHex = net
}

func SetFirmware(app, net []byte) {
	appHex = app
	netHex = net
}

// ActiveProgram returns the program identity set by RunSingle at startup.
func ActiveProgram() ProgramConfig {
	return currentProgram
}

// ActivePhase is a backward-compatible alias for ActiveProgram.
func ActivePhase() ProgramConfig {
	return currentProgram
}

func AppHex() []byte { return appHex }
func NetHex() []byte { return netHex }
