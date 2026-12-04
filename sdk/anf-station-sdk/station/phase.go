package station

// ProgramConfig identifies the binary/program — set once by RunSingle at startup.
// Not the phase: a program like Manufacturing composes multiple phases.
type ProgramConfig struct {
	ID         string
	Name       string
	FullName   string
	Stage      string
	Purpose    string
	BinaryName string
}

// PhaseConfig is an alias kept for backward compatibility during migration.
type PhaseConfig = ProgramConfig
