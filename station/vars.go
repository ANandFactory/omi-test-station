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
	BoardRev        string // hardware revision (e.g. "v0.5"), baked at build time
	GitSHA          string
	AppHash         string // sha256 of embedded APP hex
	NetHash         string // sha256 of embedded NET hex
	Version         string // program + station version (e.g. "2.1.0")

	// Platform — injected by AnandFactory builder via env vars
	BuildMode           string // "platform" enables ANF_ features; empty or "local" = dev mode
	ANFBaseURL          string // platform base URL
	ANFUploadURL        string // upload endpoint URL
	ANFToken            string // station auth token (st_ prefix)
	ANFPublicKey        string // age X25519 public key for result encryption
	ANFBuildTime        string // build timestamp (RFC3339)
	ANFProductID        string // product UUID
	ANFProductName      string // product name (e.g. "Omi CV1")
	ANFRevisionID       string // revision UUID
	ANFRevisionName     string // revision name (e.g. "CV1 Rev A")
	ANFProgramID        string // program UUID
	ANFProgramName      string // program name (e.g. "MFG")
	ANFProgramVersion   string // release version from platform (e.g. "v3.0.9")
	ANFProgramReleaseID string // release UUID
	ANFStationUUID      string // platform station UUID (for provision API)
	ANFSTTProvider      string // AI STT provider UUID for transcription
	ANFVisionProvider   string // AI vision provider UUID for board detection
)
