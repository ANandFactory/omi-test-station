package station

// Build-time variables — injected via -ldflags -X at compile time.
//
// LOCAL — station identity + firmware hashes (always present)
// PLATFORM (ANF_) — set only in platform builds via BuildMode=platform
var (
	// Local
	StationID       string
	StationLocation string
	StationOperator string
	GitSHA          string
	AppHash         string // sha256 of embedded APP hex
	NetHash         string // sha256 of embedded NET hex
	Version         string // program + station version (e.g. "2.1.0")

	// Platform
	BuildMode      string // "platform" enables ANF_ features; empty or "local" = dev mode
	ANFBaseURL     string // platform base URL (e.g. "https://platform.anandfactory.com")
	ANFProgramID   string // AnandFactory program UUID
	ANFToken       string // platform auth token
	ANFPublicKey   string // age X25519 public key for result encryption
	ANFProductID   string // product UUID (provisioning)
	ANFRevisionID  string // revision UUID (provisioning)
	ANFStationUUID string // platform station UUID (for provision API)
	ANFSTTProvider    string // AI STT provider UUID for transcription
	ANFVisionProvider string // AI vision provider UUID for board detection
)
