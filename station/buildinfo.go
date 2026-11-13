package station

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
)

type BuildManifest struct {
	Version     string `json:"version"`
	FWVersion   string `json:"fw_version,omitempty"`
	GitSHA      string `json:"git_sha,omitempty"`
	Phase       string `json:"phase"`
	StationID   string `json:"station_id"`
	Location    string `json:"station_location"`
	Operator    string `json:"station_operator"`
	BuildTime   string `json:"build_time"`
	NCSVersion  string `json:"ncs_version"`
	FWAppSHA256 string `json:"fw_app_sha256"`
	FWNetSHA256 string `json:"fw_net_sha256"`
	PublicKey   string `json:"age_public_key"`
}

func GetBuildManifest() BuildManifest {
	phase := ActivePhase()
	return BuildManifest{
		Version:     Version,
		FWVersion:   FwVersion,
		GitSHA:      GitSHA,
		Phase:       phase.ID,
		StationID:   StationID,
		Location:    StationLocation,
		Operator:    StationOperator,
		BuildTime:   BuildTime,
		NCSVersion:  NcsVersion,
		FWAppSHA256: HashAppHex,
		FWNetSHA256: HashNetHex,
		PublicKey:    AgePublicKey,
	}
}

type GoldenManifest struct {
	FirmwareVersion string         `json:"firmware_version"`
	Source          string         `json:"source"`
	AppHex          GoldenHexEntry `json:"app_hex"`
	NetHex          GoldenHexEntry `json:"net_hex"`
	Notes           string         `json:"notes,omitempty"`
	UpdatedAt       string         `json:"updated_at,omitempty"`
}

type GoldenHexEntry struct {
	File       string `json:"file"`
	SourceName string `json:"source_name"`
	SHA256     string `json:"sha256"`
}

var goldenManifest *GoldenManifest

func GoldenFirmwareVersion() string {
	if goldenManifest != nil {
		return goldenManifest.FirmwareVersion
	}
	return ""
}

func VerifyGoldenManifest(manifestJSON, appData, netData []byte) error {
	if len(manifestJSON) == 0 {
		return nil
	}
	var m GoldenManifest
	if err := json.Unmarshal(manifestJSON, &m); err != nil {
		return fmt.Errorf("golden.json parse error: %w", err)
	}
	goldenManifest = &m

	appHash := fmt.Sprintf("%x", sha256.Sum256(appData))
	if appHash != m.AppHex.SHA256 {
		return fmt.Errorf("golden firmware mismatch for %s (v%s):\n  golden.json: %s\n  actual:      %s\n  source: %s/%s",
			m.AppHex.File, m.FirmwareVersion, m.AppHex.SHA256, appHash, m.Source, m.AppHex.SourceName)
	}

	netHash := fmt.Sprintf("%x", sha256.Sum256(netData))
	if netHash != m.NetHex.SHA256 {
		return fmt.Errorf("golden firmware mismatch for %s (v%s):\n  golden.json: %s\n  actual:      %s\n  source: %s/%s",
			m.NetHex.File, m.FirmwareVersion, m.NetHex.SHA256, netHash, m.Source, m.NetHex.SourceName)
	}

	return nil
}

func VerifyEmbeddedAssets() error {
	if HashAppHex == "" {
		return nil
	}
	checks := []struct {
		name, expected string
		data           []byte
	}{
		{"merged.hex", HashAppHex, AppHex()},
		{"merged_CPUNET.hex", HashNetHex, NetHex()},
	}
	for _, c := range checks {
		if c.expected == "" || len(c.data) == 0 {
			continue
		}
		actual := fmt.Sprintf("%x", sha256.Sum256(c.data))
		if actual != c.expected {
			return fmt.Errorf("integrity check failed for %s:\n  expected: %s\n  actual:   %s", c.name, c.expected, actual)
		}
	}
	return nil
}
