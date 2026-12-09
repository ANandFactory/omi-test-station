package anandfactory

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"strconv"
)

func (c *Client) Calibrate(ctx context.Context, providerID, programID, imagePath string, opts *CalibrateOptions) (*CalibrationResult, error) {
	extra := map[string]string{
		"provider_id": providerID,
		"program_id":  programID,
	}
	if opts != nil {
		if opts.StationID != "" {
			extra["station_id"] = opts.StationID
		}
		if opts.DeviceID != "" {
			extra["device_id"] = opts.DeviceID
		}
	}

	deviceSerial := ""
	if opts != nil {
		deviceSerial = opts.DeviceSerial
	}

	var data []byte
	var err error
	if programID != "" || deviceSerial != "" {
		data, err = c.sessionDo(ctx, "calibrate", programID, deviceSerial, func(sess *cachedSession) ([]byte, error) {
			return c.uploadViaEndpoint(ctx, sess, "/api/v1/services/calibrate", "file", imagePath, extra)
		})
		if err != nil {
			data, err = c.uploadFile(ctx, "/services/calibrate", "file", imagePath, extra)
		}
	} else {
		data, err = c.uploadFile(ctx, "/services/calibrate", "file", imagePath, extra)
	}
	if err != nil {
		return nil, err
	}
	return decode[CalibrationResult](data)
}

type CalibrateOptions struct {
	StationID    string
	DeviceID     string
	DeviceSerial string
}

type CreateSessionRequest struct {
	Service      string `json:"service"`
	DeviceSerial string `json:"device_serial,omitempty"`
	ProgramID    string `json:"program_id,omitempty"`
	StationID    string `json:"station_id,omitempty"`
}

func (c *Client) ListServiceSessions(ctx context.Context) ([]ServiceSessionDetail, error) {
	data, err := c.get(ctx, "/services/sessions")
	if err != nil {
		return nil, err
	}
	return decodeList[ServiceSessionDetail](data)
}

func (c *Client) GetServiceSession(ctx context.Context, id string) (*ServiceSessionDetail, error) {
	data, err := c.get(ctx, fmt.Sprintf("/services/sessions/%s", id))
	if err != nil {
		return nil, err
	}
	return decode[ServiceSessionDetail](data)
}

func (c *Client) RevokeServiceSession(ctx context.Context, id string) error {
	return c.del(ctx, fmt.Sprintf("/services/sessions/%s", id))
}

func (c *Client) CreateServiceSession(ctx context.Context, req CreateSessionRequest) (*ServiceSession, error) {
	body := map[string]any{"service": req.Service}
	if req.DeviceSerial != "" {
		body["device_serial"] = req.DeviceSerial
	}
	if req.ProgramID != "" {
		body["program_id"] = req.ProgramID
	}
	if req.StationID != "" {
		body["station_id"] = req.StationID
	}
	data, err := c.post(ctx, "/services/sessions", body)
	if err != nil {
		return nil, err
	}
	return decode[ServiceSession](data)
}

func (c *Client) CreateLimitBundle(ctx context.Context, req map[string]any) (*ServiceLimitBundle, error) {
	data, err := c.post(ctx, "/services/bundles", req)
	if err != nil {
		return nil, err
	}
	return decode[ServiceLimitBundle](data)
}

func (c *Client) ListLimitBundles(ctx context.Context) ([]ServiceLimitBundle, error) {
	data, err := c.get(ctx, "/services/bundles")
	if err != nil {
		return nil, err
	}
	return decodeList[ServiceLimitBundle](data)
}

func (c *Client) GetLimitBundle(ctx context.Context, id string) (*ServiceLimitBundle, error) {
	data, err := c.get(ctx, fmt.Sprintf("/services/bundles/%s", id))
	if err != nil {
		return nil, err
	}
	return decode[ServiceLimitBundle](data)
}

func (c *Client) UpdateLimitBundle(ctx context.Context, id string, updates map[string]any) (*ServiceLimitBundle, error) {
	data, err := c.patch(ctx, fmt.Sprintf("/services/bundles/%s", id), updates)
	if err != nil {
		return nil, err
	}
	return decode[ServiceLimitBundle](data)
}

func (c *Client) DeleteLimitBundle(ctx context.Context, id string) error {
	return c.del(ctx, fmt.Sprintf("/services/bundles/%s", id))
}

func (c *Client) AddLimitRule(ctx context.Context, bundleID string, req map[string]any) (*ServiceLimitRule, error) {
	data, err := c.post(ctx, fmt.Sprintf("/services/bundles/%s/rules", bundleID), req)
	if err != nil {
		return nil, err
	}
	return decode[ServiceLimitRule](data)
}

func (c *Client) RemoveLimitRule(ctx context.Context, bundleID, ruleID string) error {
	return c.del(ctx, fmt.Sprintf("/services/bundles/%s/rules/%s", bundleID, ruleID))
}

func (c *Client) AssignDeviceBundle(ctx context.Context, deviceID, bundleID string) error {
	_, err := c.post(ctx, fmt.Sprintf("/services/devices/%s/bundle", deviceID), map[string]any{
		"bundle_id": bundleID,
	})
	return err
}

func (c *Client) GetDeviceBundle(ctx context.Context, deviceID string) (*ServiceLimitBundle, error) {
	data, err := c.get(ctx, fmt.Sprintf("/services/devices/%s/bundle", deviceID))
	if err != nil {
		return nil, err
	}
	return decode[ServiceLimitBundle](data)
}

func (c *Client) RemoveDeviceBundle(ctx context.Context, deviceID string) error {
	return c.del(ctx, fmt.Sprintf("/services/devices/%s/bundle", deviceID))
}

func (c *Client) GetDeviceUsage(ctx context.Context, deviceID string) (*DeviceUsage, error) {
	data, err := c.get(ctx, fmt.Sprintf("/services/devices/%s/usage", deviceID))
	if err != nil {
		return nil, err
	}
	return decode[DeviceUsage](data)
}

// --- Providers ---

func (c *Client) ListServiceProviders(ctx context.Context) ([]ServiceProvider, error) {
	data, err := c.get(ctx, "/services/providers")
	if err != nil {
		return nil, err
	}
	return decodeList[ServiceProvider](data)
}

func (c *Client) GetServiceProvider(ctx context.Context, id string) (*ServiceProvider, error) {
	data, err := c.get(ctx, fmt.Sprintf("/services/providers/%s", id))
	if err != nil {
		return nil, err
	}
	return decode[ServiceProvider](data)
}

func (c *Client) CreateServiceProvider(ctx context.Context, req map[string]any) (*ServiceProvider, error) {
	data, err := c.post(ctx, "/services/providers", req)
	if err != nil {
		return nil, err
	}
	return decode[ServiceProvider](data)
}

func (c *Client) UpdateServiceProvider(ctx context.Context, id string, updates map[string]any) (*ServiceProvider, error) {
	data, err := c.patch(ctx, fmt.Sprintf("/services/providers/%s", id), updates)
	if err != nil {
		return nil, err
	}
	return decode[ServiceProvider](data)
}

func (c *Client) DeleteServiceProvider(ctx context.Context, id string) error {
	return c.del(ctx, fmt.Sprintf("/services/providers/%s", id))
}

func (c *Client) GetProviderInstructions(ctx context.Context, id string, showCreds bool) (string, error) {
	path := fmt.Sprintf("/services/providers/%s/instructions", id)
	if showCreds {
		path += "?creds=true"
	}
	data, err := c.get(ctx, path)
	if err != nil {
		return "", err
	}
	result, err := decode[struct {
		Instructions string `json:"instructions"`
	}](data)
	if err != nil {
		return "", err
	}
	return result.Instructions, nil
}

// --- Invoke ---

type InvokeRequest struct {
	ProviderID   string `json:"provider_id"`
	Model        string `json:"model"`
	Messages     any    `json:"messages"`
	MaxTokens    int    `json:"max_tokens,omitempty"`
	StationID    string `json:"station_id,omitempty"`
	ProgramID    string `json:"program_id,omitempty"`
	DeviceID     string `json:"device_id,omitempty"`
	DeviceSerial string `json:"device_serial,omitempty"`
}

func (c *Client) Invoke(ctx context.Context, req InvokeRequest) (*InvokeResponse, error) {
	body := map[string]any{
		"provider_id": req.ProviderID,
		"model":       req.Model,
		"messages":    req.Messages,
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}
	if req.StationID != "" {
		body["station_id"] = req.StationID
	}
	if req.ProgramID != "" {
		body["program_id"] = req.ProgramID
	}
	if req.DeviceID != "" {
		body["device_id"] = req.DeviceID
	}

	var data []byte
	var err error
	if req.ProgramID != "" || req.DeviceSerial != "" {
		data, err = c.sessionDo(ctx, "invoke", req.ProgramID, req.DeviceSerial, func(sess *cachedSession) ([]byte, error) {
			return c.postViaEndpoint(ctx, sess, "/api/v1/services/invoke", body)
		})
		if err != nil {
			data, err = c.post(ctx, "/services/invoke", body)
		}
	} else {
		data, err = c.post(ctx, "/services/invoke", body)
	}
	if err != nil {
		return nil, err
	}
	return decode[InvokeResponse](data)
}

func isAuthError(err error) bool {
	if e, ok := err.(*APIError); ok {
		return e.StatusCode == 401 || e.StatusCode == 403
	}
	return false
}

// --- Transcribe ---

func (c *Client) Transcribe(ctx context.Context, providerID, programID, audioPath string, opts *TranscribeOptions) (*TranscribeResponse, error) {
	extra := map[string]string{
		"provider_id": providerID,
		"program_id":  programID,
	}
	if opts != nil {
		if opts.StationID != "" {
			extra["station_id"] = opts.StationID
		}
		if opts.DeviceID != "" {
			extra["device_id"] = opts.DeviceID
		}
	}

	deviceSerial := ""
	if opts != nil {
		deviceSerial = opts.DeviceSerial
	}

	var data []byte
	var err error
	if programID != "" || deviceSerial != "" {
		data, err = c.sessionDo(ctx, "transcribe", programID, deviceSerial, func(sess *cachedSession) ([]byte, error) {
			return c.uploadViaEndpoint(ctx, sess, "/api/v1/services/transcribe", "file", audioPath, extra)
		})
		if err != nil {
			data, err = c.uploadFile(ctx, "/services/transcribe", "file", audioPath, extra)
		}
	} else {
		data, err = c.uploadFile(ctx, "/services/transcribe", "file", audioPath, extra)
	}
	if err != nil {
		return nil, err
	}
	return decode[TranscribeResponse](data)
}

type TranscribeOptions struct {
	StationID    string
	DeviceID     string
	DeviceSerial string
}

func (c *Client) TranscribeRaw(ctx context.Context, providerID, programID string, frames [][]byte, opts *TranscribeOptions) (*TranscribeResponse, error) {
	var buf bytes.Buffer
	for _, frame := range frames {
		if err := binary.Write(&buf, binary.LittleEndian, uint32(len(frame))); err != nil {
			return nil, fmt.Errorf("encode frame length: %w", err)
		}
		buf.Write(frame)
	}

	headers := map[string]string{
		"X-Codec":       "opus",
		"X-Sample-Rate": "16000",
		"X-Channels":    "1",
		"X-Frame-Count": strconv.Itoa(len(frames)),
		"X-Provider-ID": providerID,
		"X-Program-ID":  programID,
	}
	if opts != nil {
		if opts.StationID != "" {
			headers["X-Station-ID"] = opts.StationID
		}
		if opts.DeviceID != "" {
			headers["X-Device-ID"] = opts.DeviceID
		}
	}

	data, err := c.doWithHeaders(ctx, "POST", "/services/transcribe-raw", &buf, "application/octet-stream", headers)
	if err != nil {
		return nil, err
	}
	return decode[TranscribeResponse](data)
}

// --- Usage & Budget ---

func (c *Client) ListServiceUsage(ctx context.Context) ([]ServiceUsageEntry, error) {
	data, err := c.get(ctx, "/services/usage")
	if err != nil {
		return nil, err
	}
	return decodeList[ServiceUsageEntry](data)
}

func (c *Client) GetServiceUsageSummary(ctx context.Context) (*ServiceUsageSummary, error) {
	data, err := c.get(ctx, "/services/usage/summary")
	if err != nil {
		return nil, err
	}
	return decode[ServiceUsageSummary](data)
}

func (c *Client) GetBillingSummaries(ctx context.Context) ([]map[string]any, error) {
	data, err := c.get(ctx, "/services/billing/summaries")
	if err != nil {
		return nil, err
	}
	return decodeList[map[string]any](data)
}

func (c *Client) GetServiceBudget(ctx context.Context) (*ServiceBudget, error) {
	data, err := c.get(ctx, "/services/budgets")
	if err != nil {
		return nil, err
	}
	return decode[ServiceBudget](data)
}

func (c *Client) SetServiceBudget(ctx context.Context, orgID string, monthlyLimitCents int) error {
	_, err := c.post(ctx, "/services/budgets", map[string]any{
		"org_id":              orgID,
		"monthly_limit_cents": monthlyLimitCents,
	})
	return err
}

// --- Product/Org bundle assignment ---

func (c *Client) AssignProductBundle(ctx context.Context, productID, bundleID string) error {
	_, err := c.post(ctx, fmt.Sprintf("/services/products/%s/bundle", productID), map[string]any{
		"bundle_id": bundleID,
	})
	return err
}

func (c *Client) GetProductBundle(ctx context.Context, productID string) (*ServiceLimitBundle, error) {
	data, err := c.get(ctx, fmt.Sprintf("/services/products/%s/bundle", productID))
	if err != nil {
		return nil, err
	}
	return decode[ServiceLimitBundle](data)
}

func (c *Client) RemoveProductBundle(ctx context.Context, productID string) error {
	return c.del(ctx, fmt.Sprintf("/services/products/%s/bundle", productID))
}

func (c *Client) AssignOrgBundle(ctx context.Context, orgID, bundleID string) error {
	_, err := c.post(ctx, fmt.Sprintf("/services/orgs/%s/bundle", orgID), map[string]any{
		"bundle_id": bundleID,
	})
	return err
}

func (c *Client) GetOrgBundle(ctx context.Context, orgID string) (*ServiceLimitBundle, error) {
	data, err := c.get(ctx, fmt.Sprintf("/services/orgs/%s/bundle", orgID))
	if err != nil {
		return nil, err
	}
	return decode[ServiceLimitBundle](data)
}

func (c *Client) RemoveOrgBundle(ctx context.Context, orgID string) error {
	return c.del(ctx, fmt.Sprintf("/services/orgs/%s/bundle", orgID))
}

func IsLimitExceeded(err error) bool {
	if e, ok := err.(*APIError); ok {
		return e.Message == "limit_exceeded"
	}
	return false
}
