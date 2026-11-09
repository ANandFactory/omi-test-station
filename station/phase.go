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
}
