package station

import (
	"crypto/sha256"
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
		if c.expected == "" {
			continue
		}
		actual := fmt.Sprintf("%x", sha256.Sum256(c.data))
		if actual != c.expected {
			return fmt.Errorf("integrity check failed for %s:\n  expected: %s\n  actual:   %s", c.name, c.expected, actual)
		}
	}
	return nil
}
