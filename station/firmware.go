package station

import (
	"io/fs"
	"os"
	"path/filepath"
)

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

func ExtractScriptsFS(phase PhaseConfig) (string, error) {
	h := phase.Hooks
	if h.ScriptsFS == nil {
		return "", nil
	}
	prefix := h.ScriptsPrefix
	if prefix == "" {
		prefix = "embed/scripts"
	}
	tmpDir, err := os.MkdirTemp("", "omi-"+phase.ID+"-scripts-*")
	if err != nil {
		return "", err
	}
	err = fs.WalkDir(*h.ScriptsFS, prefix, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(prefix, path)
		dest := filepath.Join(tmpDir, rel)
		if d.IsDir() {
			return os.MkdirAll(dest, 0755)
		}
		if d.Name() == ".gitkeep" {
			return nil
		}
		data, err := (*h.ScriptsFS).ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dest, data, 0644)
	})
	if err != nil {
		os.RemoveAll(tmpDir)
		return "", err
	}
	return tmpDir, nil
}
