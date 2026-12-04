package anandfactory

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"filippo.io/age"
)

type EncryptUploadResult struct {
	Status    string `json:"status"`
	RunID     string `json:"run_id"`
	StationID string `json:"station_id"`
	ReportURL string `json:"report_url,omitempty"`
}

// EncryptAndUpload tar.gz-es the run directory, encrypts it with the age
// public key, and uploads the .age blob to POST /upload.
func (c *Client) EncryptAndUpload(ctx context.Context, runDir, publicKey string) (*EncryptUploadResult, error) {
	runID := filepath.Base(runDir)
	tmpFile, err := os.CreateTemp("", runID+"-*.age")
	if err != nil {
		return nil, fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()
	defer os.Remove(tmpPath)

	if err := EncryptRunDir(runDir, publicKey, tmpPath); err != nil {
		return nil, err
	}
	return c.UploadAgeFile(ctx, tmpPath)
}

// UploadAgeFile uploads a pre-encrypted .age file to the platform.
func (c *Client) UploadAgeFile(ctx context.Context, agePath string) (*EncryptUploadResult, error) {
	data, err := c.uploadFile(ctx, "/upload", "run", agePath, nil)
	if err != nil {
		return nil, err
	}
	return decode[EncryptUploadResult](data)
}

// EncryptRunDir encrypts a run directory to an .age file on disk.
func EncryptRunDir(runDir, publicKey, outputPath string) error {
	recipient, err := age.ParseX25519Recipient(publicKey)
	if err != nil {
		return fmt.Errorf("parse public key: %w", err)
	}

	out, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("create output: %w", err)
	}
	defer out.Close()

	ageWriter, err := age.Encrypt(out, recipient)
	if err != nil {
		return fmt.Errorf("age encrypt init: %w", err)
	}

	gzWriter := gzip.NewWriter(ageWriter)
	tarWriter := tar.NewWriter(gzWriter)

	prefix := filepath.Base(runDir)
	err = filepath.Walk(runDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(runDir, path)
		if err != nil {
			return err
		}
		if err := tarWriter.WriteHeader(&tar.Header{
			Name: prefix + "/" + rel,
			Size: info.Size(),
			Mode: int64(info.Mode()),
		}); err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tarWriter, f)
		return err
	})
	if err != nil {
		return fmt.Errorf("tar run dir: %w", err)
	}

	if err := tarWriter.Close(); err != nil {
		return fmt.Errorf("close tar: %w", err)
	}
	if err := gzWriter.Close(); err != nil {
		return fmt.Errorf("close gzip: %w", err)
	}
	if err := ageWriter.Close(); err != nil {
		return fmt.Errorf("close age: %w", err)
	}
	return nil
}
