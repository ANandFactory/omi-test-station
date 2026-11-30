package anandfactory

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
)

func (c *Client) ListDevices(ctx context.Context, productID string, opts *ListOptions) ([]Device, error) {
	path := "/devices"
	if productID != "" {
		path += "?product=" + productID
	}
	data, err := c.get(ctx, appendListQuery(path, opts))
	if err != nil {
		return nil, err
	}
	return decodeList[Device](data)
}

func (c *Client) GetDevice(ctx context.Context, id string) (*Device, error) {
	data, err := c.get(ctx, "/devices/"+id)
	if err != nil {
		return nil, err
	}
	return decode[Device](data)
}

// LookupDevice finds a device by persistent ID + product, serial, or activation code.
// Exactly one of the lookup params should be set.
func (c *Client) LookupDevice(ctx context.Context, opts DeviceLookupParams) (*Device, error) {
	q := url.Values{}
	if opts.PersistentID != "" {
		q.Set("persistent_id", opts.PersistentID)
	}
	if opts.ProductID != "" {
		q.Set("product_id", opts.ProductID)
	}
	if opts.Serial != "" {
		q.Set("serial", opts.Serial)
	}
	if opts.ActivationCode != "" {
		q.Set("activation_code", opts.ActivationCode)
	}
	data, err := c.get(ctx, "/devices/lookup?"+q.Encode())
	if err != nil {
		return nil, err
	}
	return decode[Device](data)
}

type DeviceLookupParams struct {
	PersistentID   string
	ProductID      string
	Serial         string
	ActivationCode string
}

func (c *Client) UpdateDeviceStatus(ctx context.Context, id, status string) (*Device, error) {
	data, err := c.patch(ctx, "/devices/"+id, map[string]string{"status": status})
	if err != nil {
		return nil, err
	}
	return decode[Device](data)
}

// DeviceActivation is returned by ActivateDevice.
type DeviceActivation struct {
	Status string `json:"status"`
	Hint   string `json:"hint,omitempty"`
	Device Device `json:"device"`
}

// ActivateDevice verifies a device (serial + activation code). No token is minted.
// Use BindDevice after activation to get a device token.
func (c *Client) ActivateDevice(ctx context.Context, serial, activationCode string) (*DeviceActivation, error) {
	req := map[string]string{"serial": serial}
	if activationCode != "" {
		req["activation_code"] = activationCode
	}
	data, err := c.post(ctx, "/devices/activate", req)
	if err != nil {
		return nil, err
	}
	return decode[DeviceActivation](data)
}

// DeviceRecovery is returned by RecoverDevice.
type DeviceRecovery struct {
	DeviceToken string `json:"device_token"`
	Device      Device `json:"device"`
}

// RecoverDevice mints a new device token using the recovery key (invalidates the old token).
func (c *Client) RecoverDevice(ctx context.Context, serial, recoveryKey string) (*DeviceRecovery, error) {
	data, err := c.post(ctx, "/devices/recover", map[string]string{
		"serial":       serial,
		"recovery_key": recoveryKey,
	})
	if err != nil {
		return nil, err
	}
	return decode[DeviceRecovery](data)
}

// DeviceBind is returned by BindDevice.
type DeviceBind struct {
	Status      string `json:"status"`
	DeviceToken string `json:"device_token,omitempty"`
	RecoveryKey string `json:"recovery_key,omitempty"`
	BindID      string `json:"bind_id"`
	Device      Device `json:"device"`
}

// BindDevice binds a device to a user_id, minting a new device token (old token invalidated).
func (c *Client) BindDevice(ctx context.Context, serial, bindID string) (*DeviceBind, error) {
	data, err := c.post(ctx, "/devices/bind", map[string]string{
		"serial":  serial,
		"bind_id": bindID,
	})
	if err != nil {
		return nil, err
	}
	return decode[DeviceBind](data)
}

// UnbindDevice clears the binding and invalidates the device token.
func (c *Client) UnbindDevice(ctx context.Context, serial string) (*json.RawMessage, error) {
	data, err := c.post(ctx, "/devices/unbind", map[string]string{"serial": serial})
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

// ResetDevice clears activation so the device can be re-activated (org admin only).
func (c *Client) ResetDevice(ctx context.Context, deviceID string) (*json.RawMessage, error) {
	data, err := c.post(ctx, "/devices/"+deviceID+"/reset", nil)
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

// DeviceSessionResult is returned by CreateDeviceSession.
type DeviceSessionResult struct {
	SessionToken string `json:"session_token"`
	Service      string `json:"service"`
	Endpoint     string `json:"endpoint"`
	ExpiresAt    string `json:"expires_at"`
}

// CreateDeviceSession creates a service session using a device token.
// Requires the client to be configured with an anf_dev_ token.
func (c *Client) CreateDeviceSession(ctx context.Context, service string) (*DeviceSessionResult, error) {
	data, err := c.post(ctx, "/devices/sessions", map[string]string{"service": service})
	if err != nil {
		return nil, err
	}
	return decode[DeviceSessionResult](data)
}

// ProvisionDevice provisions via the deprecated top-level endpoint.
// Prefer StationProvision for station-scoped provisioning.
func (c *Client) ProvisionDevice(ctx context.Context, params ProvisionParams) (*ProvisionResult, error) {
	data, err := c.post(ctx, "/devices/provision", params)
	if err != nil {
		return nil, err
	}
	return decode[ProvisionResult](data)
}

func (c *Client) GetHardwareIDTemplates(ctx context.Context) ([]json.RawMessage, error) {
	data, err := c.get(ctx, "/hardware-id-templates")
	if err != nil {
		return nil, err
	}
	var templates []json.RawMessage
	if err := json.Unmarshal(data, &templates); err != nil {
		return nil, err
	}
	return templates, nil
}

// --- Device Groups ---

type DeviceGroup struct {
	ID          string `json:"id"`
	OrgID       string `json:"org_id"`
	ProductID   string `json:"product_id"`
	Name        string `json:"name"`
	MemberCount int64  `json:"member_count,omitempty"`
	CreatedAt   string `json:"created_at"`
}

func (c *Client) ListDeviceGroups(ctx context.Context, productID string) ([]DeviceGroup, error) {
	data, err := c.get(ctx, "/products/"+productID+"/device-groups")
	if err != nil {
		return nil, err
	}
	return decodeList[DeviceGroup](data)
}

func (c *Client) CreateDeviceGroup(ctx context.Context, productID, name string) (*DeviceGroup, error) {
	data, err := c.post(ctx, "/products/"+productID+"/device-groups", map[string]string{"name": name})
	if err != nil {
		return nil, err
	}
	return decode[DeviceGroup](data)
}

func (c *Client) GetDeviceGroup(ctx context.Context, groupID string) (*json.RawMessage, error) {
	data, err := c.get(ctx, "/device-groups/"+groupID)
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

func (c *Client) DeleteDeviceGroup(ctx context.Context, groupID string) error {
	return c.del(ctx, "/device-groups/"+groupID)
}

func (c *Client) AddDeviceToGroup(ctx context.Context, groupID, deviceID string) error {
	_, err := c.post(ctx, "/device-groups/"+groupID+"/members", map[string]string{"device_id": deviceID})
	return err
}

func (c *Client) RemoveDeviceFromGroup(ctx context.Context, groupID, deviceID string) error {
	return c.del(ctx, "/device-groups/"+groupID+"/members/"+deviceID)
}

// --- Firmware Versions ---

type FirmwareVersionInfo struct {
	ID                   string         `json:"id"`
	ProductID            string         `json:"product_id"`
	Version              string         `json:"version"`
	Channel              string         `json:"channel"`
	ArtifactHash         string         `json:"artifact_hash"`
	ArtifactSize         int64          `json:"artifact_size"`
	ReleaseNotes         string         `json:"release_notes"`
	TestGroupID          string         `json:"test_group_id"`
	TestPassThreshold    int            `json:"test_pass_threshold"`
	FailureHaltThreshold int            `json:"failure_halt_threshold"`
	RolloutPercent       int            `json:"rollout_percent"`
	RolloutStage         string         `json:"rollout_stage"`
	InstalledCount       int64          `json:"installed_count,omitempty"`
	FailedCount          int64          `json:"failed_count,omitempty"`
	TotalUpdates         int64          `json:"total_updates,omitempty"`
	CreatedAt            string         `json:"created_at"`
}

type FirmwareCreateParams struct {
	Version              string         `json:"version"`
	Channel              string         `json:"channel,omitempty"`
	ReleaseNotes         string         `json:"release_notes,omitempty"`
	TestGroupID          string         `json:"test_group_id,omitempty"`
	Compatibility        map[string]any `json:"compatibility,omitempty"`
	TestPassThreshold    int            `json:"test_pass_threshold,omitempty"`
	FailureHaltThreshold int            `json:"failure_halt_threshold,omitempty"`
}

func (c *Client) ListFirmwareVersions(ctx context.Context, productID string) ([]FirmwareVersionInfo, error) {
	data, err := c.get(ctx, "/products/"+productID+"/firmware")
	if err != nil {
		return nil, err
	}
	return decodeList[FirmwareVersionInfo](data)
}

func (c *Client) CreateFirmwareVersion(ctx context.Context, productID string, params FirmwareCreateParams) (*FirmwareVersionInfo, error) {
	data, err := c.post(ctx, "/products/"+productID+"/firmware", params)
	if err != nil {
		return nil, err
	}
	return decode[FirmwareVersionInfo](data)
}

func (c *Client) GetFirmwareVersion(ctx context.Context, firmwareID string) (*json.RawMessage, error) {
	data, err := c.get(ctx, "/firmware/"+firmwareID)
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

func (c *Client) UpdateFirmwareVersion(ctx context.Context, firmwareID string, updates map[string]any) (*FirmwareVersionInfo, error) {
	data, err := c.patch(ctx, "/firmware/"+firmwareID, updates)
	if err != nil {
		return nil, err
	}
	return decode[FirmwareVersionInfo](data)
}

func (c *Client) DeleteFirmwareVersion(ctx context.Context, firmwareID string) error {
	return c.del(ctx, "/firmware/"+firmwareID)
}

func (c *Client) StartFirmwareTest(ctx context.Context, firmwareID string) (*json.RawMessage, error) {
	data, err := c.post(ctx, "/firmware/"+firmwareID+"/test", nil)
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

func (c *Client) PromoteFirmware(ctx context.Context, firmwareID string, rolloutPercent int) (*json.RawMessage, error) {
	data, err := c.post(ctx, "/firmware/"+firmwareID+"/promote", map[string]int{"rollout_percent": rolloutPercent})
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

func (c *Client) PauseFirmware(ctx context.Context, firmwareID, reason string) (*json.RawMessage, error) {
	data, err := c.post(ctx, "/firmware/"+firmwareID+"/pause", map[string]string{"reason": reason})
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

func (c *Client) ResumeFirmware(ctx context.Context, firmwareID string) (*json.RawMessage, error) {
	data, err := c.post(ctx, "/firmware/"+firmwareID+"/resume", nil)
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

func (c *Client) RollbackFirmware(ctx context.Context, firmwareID string) (*json.RawMessage, error) {
	data, err := c.post(ctx, "/firmware/"+firmwareID+"/rollback", nil)
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

// --- Firmware Compatibility ---

func (c *Client) SetFirmwareCompat(ctx context.Context, firmwareID, key, value, valueType string) (*json.RawMessage, error) {
	data, err := c.post(ctx, "/firmware/"+firmwareID+"/compat", map[string]string{
		"key": key, "value": value, "type": valueType,
	})
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

func (c *Client) DeleteFirmwareCompat(ctx context.Context, firmwareID, key string) error {
	return c.del(ctx, "/firmware/"+firmwareID+"/compat/"+key)
}

func (c *Client) AddFirmwareRule(ctx context.Context, firmwareID, field, op string, value any) (*json.RawMessage, error) {
	data, err := c.post(ctx, "/firmware/"+firmwareID+"/rules", map[string]any{
		"field": field, "op": op, "value": value,
	})
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

func (c *Client) DeleteFirmwareRule(ctx context.Context, firmwareID string, index int) error {
	return c.del(ctx, "/firmware/"+firmwareID+"/rules/"+strconv.Itoa(index))
}

func (c *Client) UploadFirmwareBinary(ctx context.Context, firmwareID, filePath string) (*json.RawMessage, error) {
	data, err := c.uploadFile(ctx, "/firmware/"+firmwareID+"/binary", "binary", filePath, nil)
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

// --- Firmware Device Operations ---

func (c *Client) CheckFirmwareForDevice(ctx context.Context, fields map[string]any) (*json.RawMessage, error) {
	data, err := c.post(ctx, "/devices/firmware/check", fields)
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

func (c *Client) ListAvailableFirmware(ctx context.Context) (*json.RawMessage, error) {
	data, err := c.get(ctx, "/devices/firmware")
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

func (c *Client) ReportFirmwareUpdate(ctx context.Context, report map[string]any) (*json.RawMessage, error) {
	data, err := c.post(ctx, "/devices/firmware/report", report)
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

// --- Firmware Files ---

type FirmwareFile struct {
	ID          int64  `json:"id"`
	FirmwareID  string `json:"firmware_id"`
	Category    string `json:"category"`
	FileName    string `json:"file_name"`
	FilePath    string `json:"file_path"`
	FileSize    int64  `json:"file_size"`
	ContentHash string `json:"content_hash"`
	Description string `json:"description"`
	DownloadURL string `json:"download_url"`
	CreatedAt   string `json:"created_at"`
}

func (c *Client) ListFirmwareFiles(ctx context.Context, firmwareID string) ([]FirmwareFile, error) {
	data, err := c.get(ctx, "/firmware/"+firmwareID+"/files")
	if err != nil {
		return nil, err
	}
	return decodeList[FirmwareFile](data)
}

func (c *Client) UploadFirmwareFile(ctx context.Context, firmwareID, filePath, category, description string) (*json.RawMessage, error) {
	extra := map[string]string{}
	if category != "" {
		extra["category"] = category
	}
	if description != "" {
		extra["description"] = description
	}
	data, err := c.uploadFile(ctx, "/firmware/"+firmwareID+"/files", "file", filePath, extra)
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(data)
	return &raw, nil
}

func (c *Client) DownloadFirmwareFile(ctx context.Context, fileID string, destPath string) error {
	return c.downloadToFile(ctx, "/firmware-files/"+fileID+"/download", destPath)
}

func (c *Client) DeleteFirmwareFile(ctx context.Context, fileID string) error {
	return c.del(ctx, "/firmware-files/"+fileID)
}

// --- Firmware Download ---

func (c *Client) DownloadFirmware(ctx context.Context, firmwareID, destPath string) error {
	return c.downloadToFile(ctx, "/firmware/"+firmwareID+"/download", destPath)
}

func (c *Client) DownloadDeviceFirmware(ctx context.Context, firmwareID, destPath string) error {
	return c.downloadToFile(ctx, "/devices/firmware/"+firmwareID+"/download", destPath)
}
