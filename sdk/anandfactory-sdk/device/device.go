// Package device provides a consumer-device client for the AnandFactory platform.
//
// A Device represents a single consumer device (e.g. an Omi wearable) that has
// been activated on the platform. It wraps the platform SDK client with
// device-scoped authentication and provides access to all device services:
// media streaming, transcription, AI invoke, playback, sharing, and export.
//
// Typical usage:
//
//	// First boot: activate with the code from the box
//	dev, err := device.Activate(ctx, baseURL, "OMI-CV1-ABCD1234", "WXYZ5678")
//	// Store dev.Token persistently — it's the device's credential
//
//	// Subsequent boots: create from stored token
//	dev = device.New(baseURL, savedToken)
//
//	// Use services
//	sess, err := dev.Session(ctx, "media")
//	stream, err := dev.Stream(ctx, nil)
//	text, err := dev.Transcribe(ctx, "provider-id", audioPath)
package device

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Device is a consumer-device client scoped to a single activated device.
type Device struct {
	baseURL string
	token   string
	serial  string
	hc      *http.Client
}

// ActivateResult is returned by Activate.
type ActivateResult struct {
	Device      *Device
	Token       string
	RecoveryKey string
	Serial      string
	Info        DeviceInfo
}

// DeviceInfo contains the device metadata returned by activation.
type DeviceInfo struct {
	ID        string `json:"id"`
	Serial    string `json:"serial"`
	ProductID string `json:"product_id"`
	Status    string `json:"status"`
}

// Activate registers a device on the platform and returns a device token + recovery key.
// The activation code comes from the device packaging (printed QR/card).
// Store Token persistently — it's the device's credential for creating sessions.
// Store RecoveryKey securely — it's the ONLY way to get a new token if the original is lost.
// Once activated, calling Activate again will return 409 (activation lock).
func Activate(ctx context.Context, baseURL, serial, activationCode string) (*ActivateResult, error) {
	body, _ := json.Marshal(map[string]string{
		"serial":          serial,
		"activation_code": activationCode,
	})

	req, err := http.NewRequestWithContext(ctx, "POST", cleanURL(baseURL)+"/api/v1/devices/activate", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("activate: %w", err)
	}
	defer resp.Body.Close()

	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, parseError(resp.StatusCode, data)
	}

	var result struct {
		DeviceToken string     `json:"device_token"`
		RecoveryKey string     `json:"recovery_key"`
		Device      DeviceInfo `json:"device"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}

	dev := &Device{
		baseURL: cleanURL(baseURL),
		token:   result.DeviceToken,
		serial:  result.Device.Serial,
		hc:      &http.Client{Timeout: 30 * time.Second},
	}

	return &ActivateResult{
		Device:      dev,
		Token:       result.DeviceToken,
		RecoveryKey: result.RecoveryKey,
		Serial:      result.Device.Serial,
		Info:        result.Device,
	}, nil
}

// Recover gets a new device token using the recovery key (when the original token is lost).
// The recovery key was returned once at activation time.
// The old device token is invalidated; the recovery key remains the same.
func Recover(ctx context.Context, baseURL, serial, recoveryKey string) (*Device, string, error) {
	body, _ := json.Marshal(map[string]string{
		"serial":       serial,
		"recovery_key": recoveryKey,
	})

	req, err := http.NewRequestWithContext(ctx, "POST", cleanURL(baseURL)+"/api/v1/devices/recover", bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("recover: %w", err)
	}
	defer resp.Body.Close()

	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, "", parseError(resp.StatusCode, data)
	}

	var result struct {
		DeviceToken string     `json:"device_token"`
		Device      DeviceInfo `json:"device"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, "", fmt.Errorf("decode: %w", err)
	}

	dev := &Device{
		baseURL: cleanURL(baseURL),
		token:   result.DeviceToken,
		serial:  result.Device.Serial,
		hc:      &http.Client{Timeout: 30 * time.Second},
	}

	return dev, result.DeviceToken, nil
}

// New creates a device client from a previously stored device token.
func New(baseURL, token string) *Device {
	return &Device{
		baseURL: cleanURL(baseURL),
		token:   token,
		hc:      &http.Client{Timeout: 30 * time.Second},
	}
}

// Token returns the device token (for persistent storage).
func (d *Device) Token() string { return d.token }

// --- Sessions ---

// SessionResult is returned by Session.
type SessionResult struct {
	SessionToken string `json:"session_token"`
	Service      string `json:"service"`
	Endpoint     string `json:"endpoint"`
	ExpiresAt    string `json:"expires_at"`
}

// Session creates a short-lived service session for the given service.
// Services: "media", "transcribe", "invoke", "calibrate".
func (d *Device) Session(ctx context.Context, service string) (*SessionResult, error) {
	body, _ := json.Marshal(map[string]string{"service": service})
	data, err := d.post(ctx, "/api/v1/devices/sessions", body)
	if err != nil {
		return nil, err
	}
	var result SessionResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	return &result, nil
}

// --- Media Streaming ---

// MediaStreamSession implements stream.SessionProvider so the device can be
// passed directly to stream.Dial:
//
//	conn, err := stream.Dial(ctx, dev, "OMI-SERIAL", nil)
func (d *Device) MediaStreamSession(ctx context.Context, rootID string) (wsURL, token string, err error) {
	sess, err := d.Session(ctx, "media")
	if err != nil {
		return "", "", err
	}
	wsBase := sess.Endpoint
	wsBase = strings.Replace(wsBase, "https://", "wss://", 1)
	wsBase = strings.Replace(wsBase, "http://", "ws://", 1)
	return wsBase + "/stream", sess.SessionToken, nil
}

// --- Transcribe ---

// TranscribeResult is returned by Transcribe.
type TranscribeResult struct {
	Text     string  `json:"text"`
	Language string  `json:"language,omitempty"`
	Duration float64 `json:"duration,omitempty"`
}

// Transcribe sends an audio file for speech-to-text transcription.
func (d *Device) Transcribe(ctx context.Context, providerID, audioPath string) (*TranscribeResult, error) {
	sess, err := d.Session(ctx, "transcribe")
	if err != nil {
		return nil, err
	}

	file, err := os.Open(audioPath)
	if err != nil {
		return nil, fmt.Errorf("open audio: %w", err)
	}
	defer file.Close()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	w.WriteField("provider_id", providerID)
	part, err := w.CreateFormFile("file", filepath.Base(audioPath))
	if err != nil {
		return nil, err
	}
	io.Copy(part, file)
	w.Close()

	req, err := http.NewRequestWithContext(ctx, "POST", sess.Endpoint+"/api/v1/services/transcribe", &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+sess.SessionToken)
	req.Header.Set("Content-Type", w.FormDataContentType())

	resp, err := d.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("transcribe: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, parseError(resp.StatusCode, data)
	}

	var result TranscribeResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	return &result, nil
}

// --- Invoke ---

// InvokeResult is returned by Invoke.
type InvokeResult struct {
	Content      string `json:"content"`
	Model        string `json:"model"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
}

// Invoke calls an LLM via the platform's AI proxy.
func (d *Device) Invoke(ctx context.Context, providerID, model string, messages any) (*InvokeResult, error) {
	sess, err := d.Session(ctx, "invoke")
	if err != nil {
		return nil, err
	}

	body, _ := json.Marshal(map[string]any{
		"provider_id": providerID,
		"model":       model,
		"messages":    messages,
	})

	req, err := http.NewRequestWithContext(ctx, "POST", sess.Endpoint+"/api/v1/services/invoke", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+sess.SessionToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := d.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("invoke: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, parseError(resp.StatusCode, data)
	}

	var result InvokeResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	return &result, nil
}

// --- Playback ---

// HLSPlaylistURL returns the HLS playlist URL for playback of recorded media.
func (d *Device) HLSPlaylistURL(ctx context.Context, rootID string, fromMs, toMs int64) (string, error) {
	sess, err := d.Session(ctx, "media")
	if err != nil {
		return "", err
	}
	url := fmt.Sprintf("%s/v2/media/%s/hls/playlist.m3u8?from=%d&to=%d&token=%s",
		sess.Endpoint, rootID, fromMs, toMs, sess.SessionToken)
	return url, nil
}

// Transcripts returns transcripts for the given device and time range.
func (d *Device) Transcripts(ctx context.Context, rootID string, fromMs, toMs int64) ([]json.RawMessage, error) {
	sess, err := d.Session(ctx, "media")
	if err != nil {
		return nil, err
	}
	url := fmt.Sprintf("%s/v2/media/%s/transcripts?from=%d&to=%d", sess.Endpoint, rootID, fromMs, toMs)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+sess.SessionToken)

	resp, err := d.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, parseError(resp.StatusCode, data)
	}

	var transcripts []json.RawMessage
	json.Unmarshal(data, &transcripts)
	return transcripts, nil
}

// --- Share ---

// ShareResult is returned by CreateShare.
type ShareResult struct {
	ID        string `json:"id"`
	ShareURL  string `json:"share_url,omitempty"`
	ExpiresAt string `json:"expires_at,omitempty"`
}

// CreateShare creates a share link for the given device's media.
func (d *Device) CreateShare(ctx context.Context, rootID string, opts ShareOptions) (*ShareResult, error) {
	sess, err := d.Session(ctx, "media")
	if err != nil {
		return nil, err
	}

	body, _ := json.Marshal(opts)
	req, err := http.NewRequestWithContext(ctx, "POST", sess.Endpoint+fmt.Sprintf("/v2/media/%s/shares", rootID), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+sess.SessionToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := d.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		return nil, parseError(resp.StatusCode, data)
	}

	var result ShareResult
	json.Unmarshal(data, &result)
	return &result, nil
}

// ShareOptions configures a share link.
type ShareOptions struct {
	Scope       string   `json:"scope,omitempty"`
	FromMs      int64    `json:"from_ms,omitempty"`
	ToMs        int64    `json:"to_ms,omitempty"`
	Permissions []string `json:"permissions,omitempty"`
	ExpiresIn   int      `json:"expires_in,omitempty"`
	MaxUses     int      `json:"max_uses,omitempty"`
}

// --- Export ---

// ExportTask tracks an async export job.
type ExportTask struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	DownloadURL string `json:"download_url,omitempty"`
	Error       string `json:"error,omitempty"`
}

// ExportCreate starts an async export job.
func (d *Device) ExportCreate(ctx context.Context, rootID string, fromMs, toMs int64, format string) (*ExportTask, error) {
	sess, err := d.Session(ctx, "media")
	if err != nil {
		return nil, err
	}

	body, _ := json.Marshal(map[string]any{
		"from_ms": fromMs, "to_ms": toMs, "format": format,
	})
	req, err := http.NewRequestWithContext(ctx, "POST", sess.Endpoint+fmt.Sprintf("/v2/media/%s/export", rootID), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+sess.SessionToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := d.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		return nil, parseError(resp.StatusCode, data)
	}

	var task ExportTask
	json.Unmarshal(data, &task)
	return &task, nil
}

// ExportStatus polls an export job's status.
func (d *Device) ExportStatus(ctx context.Context, rootID, taskID string) (*ExportTask, error) {
	sess, err := d.Session(ctx, "media")
	if err != nil {
		return nil, err
	}

	url := fmt.Sprintf("%s/v2/media/%s/export/%s", sess.Endpoint, rootID, taskID)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+sess.SessionToken)

	resp, err := d.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, parseError(resp.StatusCode, data)
	}

	var task ExportTask
	json.Unmarshal(data, &task)
	return &task, nil
}

// --- Firmware OTA ---

// FirmwareCheckResult is returned by CheckFirmware.
type FirmwareCheckResult struct {
	UpToDate       bool            `json:"up_to_date"`
	CurrentVersion string          `json:"current_version"`
	Available      *FirmwareInfo   `json:"available,omitempty"`
}

// FirmwareInfo describes an available firmware version.
type FirmwareInfo struct {
	ID           string `json:"id"`
	Version      string `json:"version"`
	Channel      string `json:"channel"`
	Hash         string `json:"hash"`
	Size         int64  `json:"size"`
	ReleaseNotes string `json:"release_notes"`
	DownloadURL  string `json:"download_url"`
}

// CheckFirmware checks for available firmware updates.
// If currentVersion is provided, the platform records it as the device's running firmware.
func (d *Device) CheckFirmware(ctx context.Context, currentVersion string) (*FirmwareCheckResult, error) {
	body, _ := json.Marshal(map[string]string{"firmware_version": currentVersion})
	data, err := d.post(ctx, "/api/v1/devices/firmware/check", body)
	if err != nil {
		return nil, err
	}
	var result FirmwareCheckResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	return &result, nil
}

// FirmwareListResult is returned by ListFirmware.
type FirmwareListResult struct {
	CurrentVersion string         `json:"current_version"`
	Firmware       []FirmwareInfo `json:"firmware"`
}

// ListFirmware returns all available firmware versions for manual download.
func (d *Device) ListFirmware(ctx context.Context) (*FirmwareListResult, error) {
	data, err := d.get(ctx, "/api/v1/devices/firmware")
	if err != nil {
		return nil, err
	}
	var result FirmwareListResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	return &result, nil
}

// DownloadFirmwareURL returns the download URL for a specific firmware version.
// The caller should append their authorization header when downloading.
func (d *Device) DownloadFirmwareURL(firmwareID string) string {
	return d.baseURL + "/api/v1/devices/firmware/" + firmwareID + "/download"
}

// ReportFirmwareUpdate reports the result of a firmware update to the platform.
// Status must be one of: downloaded, installed, failed, rolled_back.
func (d *Device) ReportFirmwareUpdate(ctx context.Context, firmwareVersionID, status, errorMsg string) error {
	body, _ := json.Marshal(map[string]string{
		"firmware_version_id": firmwareVersionID,
		"status":             status,
		"error_message":      errorMsg,
	})
	_, err := d.post(ctx, "/api/v1/devices/firmware/report", body)
	return err
}

// --- Helpers ---

func (d *Device) get(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", d.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+d.token)

	resp, err := d.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, parseError(resp.StatusCode, data)
	}
	return data, nil
}

func (d *Device) post(ctx context.Context, path string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", d.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+d.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := d.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, parseError(resp.StatusCode, data)
	}
	return data, nil
}

func cleanURL(baseURL string) string {
	return strings.TrimRight(baseURL, "/")
}

// Error represents an API error response.
type Error struct {
	StatusCode int
	Message    string
}

func (e *Error) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s (%d)", e.Message, e.StatusCode)
	}
	return fmt.Sprintf("HTTP %d", e.StatusCode)
}

func parseError(status int, body []byte) *Error {
	e := &Error{StatusCode: status}
	var resp struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &resp) == nil && resp.Error != "" {
		e.Message = resp.Error
	}
	return e
}
