package anandfactory

import "time"

type Product struct {
	ID                 string            `json:"id"`
	OrgID              string            `json:"org_id"`
	Name               string            `json:"name"`
	LogoPath           string            `json:"logo_path,omitempty"`
	PersistentIDSource string            `json:"persistent_id_source"`
	SerialPrefix       string            `json:"serial_prefix"`
	ActivationMode     string            `json:"activation_mode"`
	HardwareIDSchema   []HardwareIDField `json:"hardware_id_schema"`
	CreatedAt          time.Time         `json:"created_at"`
	UpdatedAt          time.Time         `json:"updated_at"`
}

type HardwareIDField struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Required bool   `json:"required"`
	Type     string `json:"type"`
}

type ProductDetail struct {
	Product       *Product `json:"product"`
	RevisionCount int      `json:"revision_count"`
	StationCount  int      `json:"station_count"`
}

type Revision struct {
	ID        string    `json:"id"`
	ProductID string    `json:"product_id"`
	Name      string    `json:"name"`
	Stage     string    `json:"stage"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Program struct {
	ID            string    `json:"id"`
	ProductID     string    `json:"product_id"`
	RevisionID    string    `json:"revision_id,omitempty"`
	Name          string    `json:"name"`
	BuildCmd      string    `json:"build_cmd"`
	RepoURL       string    `json:"repo_url,omitempty"`
	RepoRef       string    `json:"repo_ref,omitempty"`
	ConfigVersion int       `json:"config_version"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type Release struct {
	ID         string    `json:"id"`
	ProgramID  string    `json:"program_id"`
	Version    string    `json:"version"`
	Notes      string    `json:"notes,omitempty"`
	BuildRef   string    `json:"build_ref,omitempty"`
	GitCommit  string    `json:"git_commit,omitempty"`
	AppHash    string    `json:"app_hash,omitempty"`
	NetHash    string    `json:"net_hash,omitempty"`
	Status     string    `json:"status"`
	SourcePath string    `json:"source_path,omitempty"`
	BinaryPath string    `json:"binary_path,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type Station struct {
	ID        string    `json:"id"`
	OrgID     string    `json:"org_id"`
	Location  string    `json:"location"`
	Operator  string    `json:"operator"`
	Purpose   string    `json:"purpose"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type StationDetail struct {
	Station          *Station     `json:"station"`
	Products         []StationRef `json:"products"`
	Revisions        []StationRef `json:"revisions"`
	Programs         []StationRef `json:"programs"`
	Token            string       `json:"token,omitempty"`
	UploadTokenPlain string       `json:"upload_token,omitempty"`
}

type StationRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type TestRun struct {
	RunID            string    `json:"run_id"`
	StationID        string    `json:"station_id"`
	ProductID        string    `json:"product_id"`
	RevisionID       string    `json:"revision_id"`
	ProgramID        string    `json:"program_id"`
	ProgramReleaseID string    `json:"program_release_id"`
	DeviceID         string    `json:"device_id"`
	Serial           string    `json:"serial,omitempty"`
	Stage            string    `json:"stage,omitempty"`
	Verdict          string    `json:"verdict"`
	Passed           int       `json:"passed"`
	Failed           int       `json:"failed"`
	Skipped          int       `json:"skipped"`
	Total            int       `json:"total"`
	ElapsedS         float64   `json:"elapsed_s"`
	HasReport        bool      `json:"has_report"`
	HasLog           bool      `json:"has_log"`
	ReportURL        string    `json:"report_url,omitempty"`
	LogURL           string    `json:"log_url,omitempty"`
	ErrorDetail      string    `json:"error_detail,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
}

type Device struct {
	ID               string            `json:"id"`
	PersistentID     string            `json:"persistent_id"`
	PersistentIDType string            `json:"persistent_id_type"`
	Serial           string            `json:"serial,omitempty"`
	ActivationCode   string            `json:"activation_code,omitempty"`
	BindID           string            `json:"bind_id,omitempty"`
	ProductID        string            `json:"product_id"`
	RevisionID       string            `json:"revision_id"`
	Status           string            `json:"status"`
	HardwareIDs      map[string]string `json:"hardware_ids"`
	ProvisionedBy    string            `json:"provisioned_by"`
	CreatedAt        time.Time         `json:"created_at"`
	UpdatedAt        time.Time         `json:"updated_at"`
}

type Org struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	LogoPath  string    `json:"logo_path,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Role struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Capabilities []string  `json:"capabilities"`
	IsSystem     bool      `json:"is_system"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type RevisionFile struct {
	ID          uint      `json:"id"`
	RevisionID  string    `json:"revision_id"`
	Category    string    `json:"category"`
	FileName    string    `json:"file_name"`
	FilePath    string    `json:"file_path"`
	FileSize    int64     `json:"file_size"`
	Part        string    `json:"part,omitempty"`
	Phase       string    `json:"phase,omitempty"`
	Description string    `json:"description,omitempty"`
	ContentHash string    `json:"content_hash,omitempty"`
	Version     int       `json:"version"`
	CreatedAt   time.Time `json:"created_at"`
}

type FileDownloadLog struct {
	ID       uint      `json:"id"`
	FileID   uint      `json:"file_id"`
	FileName string    `json:"file_name"`
	ActorID  string    `json:"actor_id"`
	At       time.Time `json:"downloaded_at"`
}

type RevisionPatch struct {
	ID         string    `json:"id"`
	RevisionID string    `json:"revision_id"`
	Version    int       `json:"version"`
	ParentID   string    `json:"parent_id,omitempty"`
	Subject    string    `json:"subject"`
	Body       string    `json:"body,omitempty"`
	AuthorID   string    `json:"author_id"`
	AuthorName string    `json:"author_name,omitempty"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type PatchFile struct {
	ID             uint      `json:"id"`
	PatchID        string    `json:"patch_id"`
	FileName       string    `json:"file_name"`
	Category       string    `json:"category"`
	FileSize       int64     `json:"file_size"`
	ReplacesFileID *uint     `json:"replaces_file_id,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

type PatchComment struct {
	ID         uint      `json:"id"`
	PatchID    string    `json:"patch_id"`
	AuthorID   string    `json:"author_id"`
	AuthorName string    `json:"author_name,omitempty"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"created_at"`
}

type Stats struct {
	Stations        int    `json:"stations"`
	ProgramReleases int    `json:"program_releases"`
	TestRuns        int    `json:"test_runs"`
	Passed          int    `json:"passed"`
	Failed          int    `json:"failed"`
	Products        int    `json:"products"`
	Orgs            int    `json:"orgs,omitempty"`
	OrgID           string `json:"org_id,omitempty"`
	IsAdmin         bool   `json:"is_admin,omitempty"`
}

type ProductAccess struct {
	ProductID string    `json:"product_id"`
	OrgID     string    `json:"org_id"`
	RoleID    string    `json:"role_id"`
	Role      *Role     `json:"role,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type StationAccess struct {
	StationID string    `json:"station_id"`
	OrgID     string    `json:"org_id"`
	RoleID    string    `json:"role_id"`
	Role      *Role     `json:"role,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type PatchSet struct {
	ID        string    `json:"id"`
	ProgramID string    `json:"program_id"`
	StationID string    `json:"station_id,omitempty"`
	Author    string    `json:"author,omitempty"`
	Message   string    `json:"message,omitempty"`
	Count     int       `json:"count"`
	CreatedAt time.Time `json:"created_at"`
}

type Identity struct {
	TokenType     string `json:"token_type"`
	TokenPrefix   string `json:"token_prefix"`
	OrgID         string `json:"org_id,omitempty"`
	OrgName       string `json:"org_name,omitempty"`
	AdminID       string `json:"admin_id,omitempty"`
	AdminName     string `json:"admin_name,omitempty"`
	Email         string `json:"email,omitempty"`
	EmailVerified bool   `json:"email_verified,omitempty"`
}

type BuildConfig struct {
	Station  map[string]any   `json:"station"`
	Programs []map[string]any `json:"programs"`
}

type BuildResult struct {
	Status           string    `json:"status"`
	Target           string    `json:"target"`
	Size             int64     `json:"size"`
	BuiltAt          time.Time `json:"built_at"`
	AppHash          string    `json:"app_hash"`
	ProgramReleaseID string    `json:"program_release_id"`
	Version          string    `json:"version"`
	GitCommit        string    `json:"git_commit"`
	Release          string    `json:"release,omitempty"`
	ProgramID        string    `json:"program_id,omitempty"`
	ProgramName      string    `json:"program_name,omitempty"`
	Download         string    `json:"download"`
}

type BuildAllResult struct {
	Status  string        `json:"status"`
	Targets []BuildResult `json:"targets"`
}

type ProvisionResult struct {
	Device         *Device  `json:"device"`
	Created        bool     `json:"created"`
	Serial         string   `json:"serial,omitempty"`
	ActivationCode string   `json:"activation_code,omitempty"`
	Warnings       []string `json:"warnings,omitempty"`
}

type CalibrationCircle struct {
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Radius     float64 `json:"radius"`
	Confidence float64 `json:"confidence"`
}

type CalibrationParams struct {
	CenterX        float64 `json:"center_x"`
	CenterY        float64 `json:"center_y"`
	BoardRadiusPx  float64 `json:"board_radius_px"`
	DiameterMM     float64 `json:"board_diameter_mm"`
	ScaleMMPerPx   float64 `json:"scale_mm_per_px"`
	CannyThreshold int     `json:"canny_threshold"`
	AccumThreshold int     `json:"accum_threshold"`
	ImageW         int     `json:"image_w"`
	ImageH         int     `json:"image_h"`
}

type CalibrationResult struct {
	Circles     []CalibrationCircle `json:"circles"`
	Calibration CalibrationParams   `json:"calibration"`
	LatencyMs   int                 `json:"latency_ms"`
}

type ServiceSession struct {
	SessionToken string `json:"session_token"`
	Service      string `json:"service"`
	Endpoint     string `json:"endpoint"`
	ExpiresAt    string `json:"expires_at"`
	Device       struct {
		ID     string `json:"id"`
		Serial string `json:"serial"`
	} `json:"device"`
	Station *struct {
		ID       string `json:"id"`
		Location string `json:"location"`
	} `json:"station,omitempty"`
	Usage map[string]any `json:"usage,omitempty"`
}

type ServiceSessionDetail struct {
	ID        string `json:"id"`
	OrgID     string `json:"org_id"`
	DeviceID  string `json:"device_id"`
	StationID string `json:"station_id"`
	ProgramID string `json:"program_id"`
	Service   string `json:"service"`
	Endpoint  string `json:"endpoint"`
	ExpiresAt string `json:"expires_at"`
	CreatedAt string `json:"created_at"`
}

type ServiceProvider struct {
	ID           string `json:"id"`
	OrgID        string `json:"org_id"`
	Name         string `json:"name"`
	Provider     string `json:"provider"`
	ProviderType string `json:"provider_type"`
	BaseURL      string `json:"base_url"`
	Models       string `json:"models"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

type ServiceBudget struct {
	ID                string `json:"id"`
	OrgID             string `json:"org_id"`
	MonthlyLimitCents int    `json:"monthly_limit_cents"`
	CurrentUsageCents int    `json:"current_usage_cents"`
	PeriodStart       string `json:"period_start"`
}

type InvokeResponse struct {
	Content      string `json:"content"`
	Model        string `json:"model"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
	TotalTokens  int    `json:"total_tokens"`
}

type TranscribeResponse struct {
	Text     string  `json:"text"`
	Language string  `json:"language,omitempty"`
	Duration float64 `json:"duration,omitempty"`
}

type ServiceUsageEntry struct {
	ID           string  `json:"id"`
	OrgID        string  `json:"org_id"`
	DeviceID     string  `json:"device_id"`
	ProviderID   string  `json:"provider_id"`
	Service      string  `json:"service"`
	Model        string  `json:"model"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	TotalTokens  int     `json:"total_tokens"`
	CostCents    int     `json:"cost_cents"`
	AudioSeconds float64 `json:"audio_seconds"`
	CreatedAt    string  `json:"created_at"`
}

type ServiceUsageSummary struct {
	TotalRequests    int `json:"total_requests"`
	TotalTokens      int `json:"total_tokens"`
	TotalCostCents   int `json:"total_cost_cents"`
	BudgetLimitCents int `json:"budget_limit_cents,omitempty"`
	BudgetUsedCents  int `json:"budget_used_cents,omitempty"`
}

type ServiceLimitBundle struct {
	ID        string             `json:"id"`
	OrgID     string             `json:"org_id"`
	Name      string             `json:"name"`
	Rules     []ServiceLimitRule `json:"rules,omitempty"`
	CreatedAt string             `json:"created_at"`
	UpdatedAt string             `json:"updated_at"`
}

type ServiceLimitRule struct {
	ID         string `json:"id"`
	BundleID   string `json:"bundle_id"`
	ProviderID string `json:"provider_id"`
	Metric     string `json:"metric"`
	LimitValue int64  `json:"limit_value"`
	TimeWindow string `json:"time_window,omitempty"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

type DeviceUsage struct {
	DeviceID string               `json:"device_id"`
	Bundle   string               `json:"bundle,omitempty"`
	BundleID string               `json:"bundle_id,omitempty"`
	Services []DeviceServiceUsage `json:"services"`
}

type DeviceServiceUsage struct {
	Service                string `json:"service"`
	TodayRequests          int    `json:"today_requests"`
	TodayTokens            int    `json:"today_tokens"`
	MonthTokens            int    `json:"month_tokens"`
	LimitRequestsPerDay    int    `json:"limit_requests_per_day,omitempty"`
	LimitTokensPerMonth    int    `json:"limit_tokens_per_month,omitempty"`
	RequestsRemainingToday int    `json:"requests_remaining_today,omitempty"`
	TokensRemainingMonth   int    `json:"tokens_remaining_month,omitempty"`
}

type MediaDevice struct {
	RootID    string `json:"root_id"`
	Watermark uint64 `json:"watermark"`
}

type MediaSegment struct {
	Path     string `json:"path"`
	LSNStart uint64 `json:"lsn_start"`
	LSNEnd   uint64 `json:"lsn_end"`
	Entries  int    `json:"entries"`
	Bytes    int64  `json:"bytes"`
	Created  string `json:"created"`
}

type MediaEntry struct {
	LSN        uint64 `json:"lsn"`
	ChunkSeq   uint64 `json:"chunk_seq"`
	RootAt     int64  `json:"root_at"`
	MediaType  uint8  `json:"media_type"`
	Codec      uint8  `json:"codec"`
	DurationMs uint16 `json:"duration_ms"`
	BodySize   int    `json:"body_size"`
}

type MediaStatus struct {
	UID       string            `json:"uid"`
	RootID    string            `json:"root_id"`
	Watermark uint64            `json:"watermark"`
	Hooks     []MediaHookStatus `json:"hooks"`
}

type MediaHookStatus struct {
	Hook        string `json:"hook"`
	LSN         uint64 `json:"lsn"`
	Status      string `json:"status"`
	ErrorDetail string `json:"error_detail,omitempty"`
	Lag         uint64 `json:"lag"`
}

type MediaHook struct {
	Name            string            `json:"name"`
	URL             string            `json:"url,omitempty"`
	Events          []string          `json:"events,omitempty"`
	Lanes           []int             `json:"lanes,omitempty"`
	Emits           []MediaEmitRule   `json:"emits,omitempty"`
	BatchIntervalMs int               `json:"batch_interval_ms,omitempty"`
	Enabled         bool              `json:"enabled"`
	CreatedAt       time.Time         `json:"created_at"`
	Metrics         *MediaHookMetrics `json:"metrics,omitempty"`
}

type MediaEmitCondition struct {
	Field      string `json:"field,omitempty"`
	Equals     string `json:"equals,omitempty"`
	HTTPStatus string `json:"http_status,omitempty"`
}

type MediaEmitRule struct {
	Event   string             `json:"event"`
	When    MediaEmitCondition `json:"when"`
	Extract map[string]string  `json:"extract,omitempty"`
}

type MediaHookSubscriber struct {
	HookName string `json:"hook_name"`
	URL      string `json:"url"`
	Event    string `json:"event"`
}

type MediaHookMetrics struct {
	TotalRequests      int64   `json:"total_requests"`
	TotalErrors        int64   `json:"total_errors"`
	TotalRetries       int64   `json:"total_retries"`
	CircuitOpenRejects int64   `json:"circuit_open_rejects"`
	RateLimited        int64   `json:"rate_limited"`
	BytesSent          int64   `json:"bytes_sent"`
	BytesReceived      int64   `json:"bytes_received"`
	AvgLatencyMs       float64 `json:"avg_latency_ms"`
	P99LatencyMs       float64 `json:"p99_latency_ms"`
	CircuitState       string  `json:"circuit_state,omitempty"`
	ConsecFailures     int     `json:"consec_failures,omitempty"`
	LastRequestAt      int64   `json:"last_request_at,omitempty"`
	LastErrorAt        int64   `json:"last_error_at,omitempty"`
	LastError          string  `json:"last_error,omitempty"`
}

type MediaShare struct {
	ID          string             `json:"id"`
	RootID      string             `json:"root_id"`
	Scope       string             `json:"scope"`
	FromMs      int64              `json:"from_ms,omitempty"`
	ToMs        int64              `json:"to_ms,omitempty"`
	Permissions []string           `json:"permissions"`
	ExpiresAt   *string            `json:"expires_at,omitempty"`
	MaxUses     int                `json:"max_uses"`
	CreatedBy   string             `json:"created_by,omitempty"`
	CreatedAt   string             `json:"created_at"`
	Revoked     bool               `json:"revoked"`
	Active      bool               `json:"active"`
	Metrics     *MediaShareMetrics `json:"metrics,omitempty"`
}

type MediaShareMetrics struct {
	Views         int     `json:"views"`
	ListenCount   int     `json:"listen_count"`
	ViewCount     int     `json:"view_count"`
	DownloadCount int     `json:"download_count"`
	BytesServed   int64   `json:"bytes_served"`
	UniqueIPs     int     `json:"unique_ips"`
	FirstAccessed *string `json:"first_accessed_at,omitempty"`
	LastAccessed  *string `json:"last_accessed_at,omitempty"`
}

type MediaTranscodeEndpoint struct {
	Name            string   `json:"name"`
	OutputFormat    string   `json:"output_format"`
	OutputCodec     string   `json:"output_codec,omitempty"`
	SampleRate      int      `json:"sample_rate,omitempty"`
	Channels        int      `json:"channels,omitempty"`
	Bitrate         string   `json:"bitrate,omitempty"`
	ChunkDurationMs int      `json:"chunk_duration_ms,omitempty"`
	Devices         []string `json:"devices,omitempty"`
	Lanes           []int    `json:"lanes,omitempty"`
	DownstreamURL   string   `json:"downstream_url,omitempty"`
	Enabled         bool     `json:"enabled"`
	CreatedAt       string   `json:"created_at"`
	TotalDelivered  int64    `json:"total_delivered"`
	TotalErrors     int64    `json:"total_errors"`
	LastDeliveryAt  string   `json:"last_delivery_at,omitempty"`
}

type MediaTranscodeEndpointCreateRequest struct {
	Name            string   `json:"name"`
	OutputFormat    string   `json:"output_format"`
	OutputCodec     string   `json:"output_codec,omitempty"`
	SampleRate      int      `json:"sample_rate,omitempty"`
	Channels        int      `json:"channels,omitempty"`
	Bitrate         string   `json:"bitrate,omitempty"`
	ChunkDurationMs int      `json:"chunk_duration_ms,omitempty"`
	Devices         []string `json:"devices,omitempty"`
	Lanes           []int    `json:"lanes,omitempty"`
	DownstreamURL   string   `json:"downstream_url,omitempty"`
}

type MediaRecording struct {
	RecordingID string `json:"recording_id"`
	DeviceID    string `json:"device_id"`
	Status      string `json:"status"`
	StartMs     int64  `json:"start_ms"`
	EndMs       int64  `json:"end_ms"`
	DurationMs  int64  `json:"duration_ms"`
	EntryCount  int    `json:"entry_count"`
	LSNStart    uint64 `json:"lsn_start"`
	LSNEnd      uint64 `json:"lsn_end"`
	Lanes       []int  `json:"lanes"`
	PlayURL     string `json:"play_url"`
}

type MediaRecordingEvent struct {
	Event string         `json:"event"`
	Data  MediaRecording `json:"data"`
}

type MediaTranscript struct {
	LSN        uint64 `json:"lsn"`
	UID        string `json:"uid"`
	RootID     string `json:"root_id"`
	ChunkSeq   uint64 `json:"chunk_seq"`
	RootAt     int64  `json:"root_at"`
	Text       string `json:"text"`
	Language   string `json:"language,omitempty"`
	DurationMs uint16 `json:"duration_ms"`
}
