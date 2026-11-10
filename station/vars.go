package station

import "strings"

// Build-time variables — injected via -ldflags -X at compile time.
// Example: -X omi-test-station/internal/station.StationID=FCT-SZ-01
var (
	StationID       string
	StationLocation string
	StationOperator string
	ProductName     string
	BuildTime       string
	AuthToken       string
	FwVersion       string
	GitSHA          string
	UploadURL       string
	AgePublicKey    string
	HashAppHex      string
	HashNetHex      string
	NcsVersion      string
	ProgramID       string // AnandFactory program UUID — used by dump/patch/releases
	AFProductID     string // AnandFactory product UUID (for provisioning)
	AFRevisionID    string // AnandFactory revision UUID (for provisioning)
	StationOnlyFlag string // "true" = hide dump/patch/releases; set via -ldflags
	StationVersion  string // omi-test-station repo version (e.g. "2.1.0")
	ProgramVersion  string // per-phase test program version (e.g. "2.1.0")
	ReleaseID       string // AnandFactory release UUID — preferred over release_version for manifest linkage
)

// BaseURL derives the platform origin from UploadURL.
// UploadURL is e.g. "https://host/api/v1/upload" — strip the path to get "https://host".
func BaseURL() string {
	u := UploadURL
	if i := strings.Index(u, "/api/"); i > 0 {
		return u[:i]
	}
	return u
}
