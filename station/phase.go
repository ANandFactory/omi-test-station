package station

type PhaseConfig struct {
	ID         string
	Name       string
	FullName   string
	Stage      string
	Commands   []string
	StartMark  string
	EndPrefix  string
	MetaPrefix string
	Purpose    string
	BinaryName string
	StationOnly bool // hide dump/patch/releases — station operators don't need them
}
