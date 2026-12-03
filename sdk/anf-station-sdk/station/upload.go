package station

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/spf13/pflag"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

func CmdUpload(args []string) error {
	fs := pflag.NewFlagSet("upload", pflag.ExitOnError)
	agePath := fs.String("file", "", "Encrypted .age file to upload")
	server := fs.String("server", "", "Override server URL")
	token := fs.String("token", "", "Override auth token")
	fs.Parse(args)

	if err := ValidateStation(); err != nil {
		return err
	}

	// Product-specific preflight check (provisioning verification) runs at phase level, not upload.

	file := *agePath
	if file == "" {
		file = FindLatestAge("runs")
		if file == "" {
			return fmt.Errorf("no .age file specified and none found in runs/")
		}
		fmt.Printf("Auto-detected: %s\n", file)
	}

	url := *server
	if url == "" {
		url = EffectiveBaseURL() + "/api/v1/upload"
	}

	tok := *token
	if tok == "" {
		tok = ANFToken
	}

	return UploadFile(file, url, tok)
}

func UploadFile(agePath, serverURL, token string) error {
	f, err := os.Open(agePath)
	if err != nil {
		return fmt.Errorf("open %s: %w", agePath, err)
	}
	defer f.Close()

	info, _ := f.Stat()
	fmt.Printf("Uploading %s (%.1f KB) to %s\n", filepath.Base(agePath), float64(info.Size())/1024, serverURL)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile("run", filepath.Base(agePath))
	if err != nil {
		return fmt.Errorf("create form: %w", err)
	}
	if _, err := io.Copy(part, f); err != nil {
		return fmt.Errorf("copy file: %w", err)
	}

	writer.WriteField("station_id", StationID)
	writer.WriteField("station_location", StationLocation)
	writer.WriteField("program_id", ANFProgramID)
	writer.WriteField("release_version", ReleaseVersionString())

	if err := writer.Close(); err != nil {
		return fmt.Errorf("close multipart: %w", err)
	}

	headers := map[string]string{
		"Content-Type": writer.FormDataContentType(),
		"X-Station-ID": StationID,
	}
	if token != "" {
		headers["Authorization"] = "Bearer " + token
	}

	resp, err := HttpDoWithRetry("POST", serverURL, body.Bytes(), headers, 120*time.Second)
	if err != nil {
		return fmt.Errorf("upload failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("server returned %d: %s", resp.StatusCode, string(respBody))
	}

	var result struct {
		RunID     string `json:"run_id"`
		Status    string `json:"status"`
		Message   string `json:"message"`
		ReportURL string `json:"report_url"`
	}
	if err := json.Unmarshal(respBody, &result); err == nil && result.Status != "" {
		fmt.Printf("Server: %s -- %s\n", result.Status, result.Message)
		if result.ReportURL != "" {
			fmt.Printf("Report: %s\n", result.ReportURL)
		}
	} else {
		fmt.Println("Upload OK")
	}

	return nil
}

func FindLatestAge(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var latest string
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".age" {
			latest = filepath.Join(dir, e.Name())
		}
	}
	return latest
}
