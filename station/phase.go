package station

type PhaseConfig struct {
	ID          string
	Name        string
	FullName    string
	Stage       string
	Commands    []string
	StartMark   string
	EndPrefix   string
	MetaPrefix  string
	Purpose     string
	BinaryName  string
	StationOnly bool
	AudioMap    map[string]AudioPlayback // command prefix → WAV to play during that command
	Hooks       PhaseHooks
}
