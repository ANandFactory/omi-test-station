package station

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type DeviceIdentity struct {
	ChipUID string // FICR.DEVICEID hex string (immutable, survives ERASEALL)
	Serial  string // OMI-XXXX from provision phase
	Source  string // "pipeline", "uicr_cache", "local_cache"
}

type CachedDevice struct {
	ChipUID    string `json:"chip_uid"`
	Serial     string `json:"serial"`
	DeviceUUID string `json:"device_uuid,omitempty"`
	CachedAt   string `json:"cached_at"`
}

func deviceCacheDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	dir := filepath.Join(home, ".omi-station", "devices")
	os.MkdirAll(dir, 0755)
	return dir
}

func LoadCachedDevice(chipUID string) *CachedDevice {
	dir := deviceCacheDir()
	if dir == "" || chipUID == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(dir, chipUID+".json"))
	if err != nil {
		return nil
	}
	var dev CachedDevice
	if json.Unmarshal(data, &dev) != nil {
		return nil
	}
	return &dev
}

func SaveCachedDevice(dev CachedDevice) {
	dir := deviceCacheDir()
	if dir == "" || dev.ChipUID == "" {
		return
	}
	if dev.CachedAt == "" {
		dev.CachedAt = time.Now().UTC().Format(time.RFC3339)
	}
	data, err := json.MarshalIndent(dev, "", "  ")
	if err != nil {
		return
	}
	os.WriteFile(filepath.Join(dir, dev.ChipUID+".json"), data, 0644)
}

// ResolveIdentity determines device identity using the FICR-first chain:
//  1. Pipeline context (chip_uid + serial passed from prior provision phase)
//  2. FICR chip_uid → UICR serial cache (fast path, may be empty after ERASEALL)
//  3. Local file cache (~/.omi-station/devices/, written by provision phase)
//  4. FAIL — device must be re-provisioned
//
// Only the provision phase calls the platform API and writes caches.
// All other phases are read-only: FICR → UICR → local cache → fail.
func ResolveIdentity(id DUTIdentifier, pipelineChipUID, pipelineSerial string) (*DeviceIdentity, error) {
	// Pipeline mode: identity already known from provision phase
	if pipelineChipUID != "" && pipelineSerial != "" {
		return &DeviceIdentity{
			ChipUID: pipelineChipUID,
			Serial:  pipelineSerial,
			Source:  "pipeline",
		}, nil
	}

	// Read FICR chip_uid — the immutable device identity
	chipUID := id.ReadChipUID()
	if chipUID == "" {
		return nil, fmt.Errorf("cannot read FICR chip_uid — check J-Link connection and APPROTECT state")
	}

	// UICR cache (survives sectorerase, lost on ERASEALL)
	serial := id.ReadSerial()
	if serial != "" {
		return &DeviceIdentity{
			ChipUID: chipUID,
			Serial:  serial,
			Source:  "uicr_cache",
		}, nil
	}

	// Local file cache (written by provision phase on this station)
	if cached := LoadCachedDevice(chipUID); cached != nil && cached.Serial != "" {
		return &DeviceIdentity{
			ChipUID: chipUID,
			Serial:  cached.Serial,
			Source:  "local_cache",
		}, nil
	}

	return nil, fmt.Errorf("device not provisioned (chip_uid: %s)\n\n"+
		"  No serial found in UICR cache or local cache.\n"+
		"  Run provisioning first:  ./omi-provision run", chipUID)
}
