package anandfactory

import (
	"context"
	"encoding/json"
	"fmt"
)

func (c *Client) ListStations(ctx context.Context, opts *ListOptions) ([]Station, error) {
	data, err := c.get(ctx, appendListQuery("/stations", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[Station](data)
}

func (c *Client) GetStation(ctx context.Context, id string) (*StationDetail, error) {
	data, err := c.get(ctx, "/stations/"+id)
	if err != nil {
		return nil, err
	}
	return decode[StationDetail](data)
}

type StationCreateParams struct {
	ProductID  string `json:"product_id"`
	RevisionID string `json:"revision_id"`
	ProgramID  string `json:"program_id"`
	Location   string `json:"location"`
	Operator   string `json:"operator"`
	Purpose    string `json:"purpose,omitempty"`
	OrgID      string `json:"org_id,omitempty"`
}

func (c *Client) CreateStation(ctx context.Context, params StationCreateParams) (*Station, error) {
	data, err := c.post(ctx, "/stations", params)
	if err != nil {
		return nil, err
	}
	return decode[Station](data)
}

type StationUpdateParams struct {
	Location string `json:"location,omitempty"`
	Operator string `json:"operator,omitempty"`
	Purpose  string `json:"purpose,omitempty"`
}

func (c *Client) UpdateStation(ctx context.Context, id string, params StationUpdateParams) (*Station, error) {
	data, err := c.put(ctx, "/stations/"+id, params)
	if err != nil {
		return nil, err
	}
	return decode[Station](data)
}

func (c *Client) DeleteStation(ctx context.Context, id string) error {
	return c.del(ctx, "/stations/"+id)
}

type BuildOpts struct {
	ProgramID string
	ReleaseID string
	Version   string
}

// BuildStation triggers a firmware build for a station. The server processes
// builds asynchronously via the task queue. If the build completes within the
// server-side timeout (~120s), the result is returned directly. If it takes
// longer, the SDK auto-polls the task until completion. Callers always get
// a BuildResult — the async machinery is invisible.
func (c *Client) BuildStation(ctx context.Context, stationID, target string, opts *BuildOpts) (*BuildResult, error) {
	path := fmt.Sprintf("/stations/%s/build", stationID)
	if target != "" {
		path = fmt.Sprintf("/stations/%s/build/%s", stationID, target)
	}
	path += buildQuery(opts)
	data, err := c.doTaskAware(ctx, "POST", path, nil)
	if err != nil {
		return nil, err
	}
	return decode[BuildResult](data)
}

// BuildStationAll triggers builds for all targets. Some may complete
// synchronously, others may return as pending tasks (auto-polled).
func (c *Client) BuildStationAll(ctx context.Context, stationID string, opts *BuildOpts) (*BuildAllResult, error) {
	return c.BuildStation2(ctx, stationID, "all", opts)
}

func (c *Client) BuildStation2(ctx context.Context, stationID, target string, opts *BuildOpts) (*BuildAllResult, error) {
	path := fmt.Sprintf("/stations/%s/build/%s", stationID, target)
	path += buildQuery(opts)
	data, err := c.doTaskAware(ctx, "POST", path, nil)
	if err != nil {
		return nil, err
	}
	return decode[BuildAllResult](data)
}

// BuildStationRaw is the untyped version for callers that need raw JSON.
func (c *Client) BuildStationRaw(ctx context.Context, stationID, target string, opts *BuildOpts) (json.RawMessage, error) {
	path := fmt.Sprintf("/stations/%s/build", stationID)
	if target != "" {
		path = fmt.Sprintf("/stations/%s/build/%s", stationID, target)
	}
	path += buildQuery(opts)
	data, err := c.doTaskAware(ctx, "POST", path, nil)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}

func (c *Client) DownloadStationBinary(ctx context.Context, stationID, target, destPath string, opts *BuildOpts) error {
	path := fmt.Sprintf("/stations/%s/download", stationID)
	if target != "" {
		path = fmt.Sprintf("/stations/%s/download/%s", stationID, target)
	}
	path += buildQuery(opts)
	return c.downloadToFile(ctx, path, destPath)
}

func buildQuery(opts *BuildOpts) string {
	if opts == nil {
		return ""
	}
	sep := "?"
	q := ""
	if opts.ProgramID != "" {
		q += sep + "program_id=" + opts.ProgramID
		sep = "&"
	}
	if opts.ReleaseID != "" {
		q += sep + "release_id=" + opts.ReleaseID
		sep = "&"
	}
	if opts.Version != "" {
		q += sep + "version=" + opts.Version
	}
	return q
}

func (c *Client) GetBuildConfig(ctx context.Context, stationID string) (*BuildConfig, error) {
	data, err := c.get(ctx, "/stations/"+stationID+"/build-config")
	if err != nil {
		return nil, err
	}
	return decode[BuildConfig](data)
}

func (c *Client) GetDevEnv(ctx context.Context, stationID, program string) ([]byte, error) {
	path := "/stations/" + stationID + "/dev-env?program=" + program
	return c.get(ctx, path)
}

func (c *Client) UploadBuild(ctx context.Context, stationID, filePath, target string) (json.RawMessage, error) {
	fields := map[string]string{"target": target}
	data, err := c.uploadFile(ctx, "/stations/"+stationID+"/builds", "binary", filePath, fields)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}

// UploadRun uploads a test run manifest (+ optional results and report files).
func (c *Client) UploadRun(ctx context.Context, stationID, manifestPath string, opts *UploadRunOptions) (*TestRun, error) {
	files := map[string]string{"manifest": manifestPath}
	if opts != nil {
		if opts.ResultsPath != "" {
			files["results"] = opts.ResultsPath
		}
		if opts.ReportPath != "" {
			files["report"] = opts.ReportPath
		}
		if opts.LogPath != "" {
			files["log"] = opts.LogPath
		}
	}
	data, err := c.uploadMultipart(ctx, "/stations/"+stationID+"/runs", files, nil)
	if err != nil {
		return nil, err
	}
	return decode[TestRun](data)
}

type UploadRunOptions struct {
	ResultsPath string
	ReportPath  string
	LogPath     string
}

// Provision provisions a device at a station.
func (c *Client) StationProvision(ctx context.Context, stationID string, params ProvisionParams) (*ProvisionResult, error) {
	data, err := c.post(ctx, "/stations/"+stationID+"/provision", params)
	if err != nil {
		return nil, err
	}
	return decode[ProvisionResult](data)
}

type ProvisionParams struct {
	ProductID      string            `json:"product_id"`
	PersistentID   string            `json:"persistent_id"`
	RevisionID     string            `json:"revision_id,omitempty"`
	ProgramID      string            `json:"program_id,omitempty"`
	RunID          string            `json:"run_id,omitempty"`
	HardwareIDs    map[string]string `json:"hardware_ids,omitempty"`
}

func (c *Client) AssignStationProduct(ctx context.Context, stationID, productID string) error {
	_, err := c.post(ctx, fmt.Sprintf("/stations/%s/products/%s", stationID, productID), nil)
	return err
}

func (c *Client) UnassignStationProduct(ctx context.Context, stationID, productID string) error {
	return c.del(ctx, fmt.Sprintf("/stations/%s/products/%s", stationID, productID))
}

func (c *Client) AssignStationRevision(ctx context.Context, stationID, revisionID string) error {
	_, err := c.post(ctx, fmt.Sprintf("/stations/%s/revisions/%s", stationID, revisionID), nil)
	return err
}

func (c *Client) UnassignStationRevision(ctx context.Context, stationID, revisionID string) error {
	return c.del(ctx, fmt.Sprintf("/stations/%s/revisions/%s", stationID, revisionID))
}

func (c *Client) AssignStationProgram(ctx context.Context, stationID, programID string) error {
	_, err := c.post(ctx, fmt.Sprintf("/stations/%s/programs/%s", stationID, programID), nil)
	return err
}

func (c *Client) UnassignStationProgram(ctx context.Context, stationID, programID string) error {
	return c.del(ctx, fmt.Sprintf("/stations/%s/programs/%s", stationID, programID))
}

func (c *Client) ListStationAccess(ctx context.Context, stationID string, opts *ListOptions) ([]StationAccess, error) {
	data, err := c.get(ctx, appendListQuery("/stations/"+stationID+"/access", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[StationAccess](data)
}

func (c *Client) GrantStationAccess(ctx context.Context, stationID, orgID, role string) error {
	body := map[string]string{"org_id": orgID}
	if role != "" {
		body["role"] = role
	}
	_, err := c.post(ctx, "/stations/"+stationID+"/access", body)
	return err
}

func (c *Client) RevokeStationAccess(ctx context.Context, stationID, orgID string) error {
	return c.del(ctx, fmt.Sprintf("/stations/%s/access/%s", stationID, orgID))
}
