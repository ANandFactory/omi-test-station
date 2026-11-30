package station

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
)

func EncryptRunDir(runDir string) (string, error) {
	if ANFPublicKey == "" {
		return runDir, nil
	}

	recipient, err := age.ParseX25519Recipient(ANFPublicKey)
	if err != nil {
		return "", fmt.Errorf("invalid age public key: %w", err)
	}

	archive, err := tarRunDir(runDir)
	if err != nil {
		return "", fmt.Errorf("archive run: %w", err)
	}

	agePath := runDir + ".age"
	outFile, err := os.Create(agePath)
	if err != nil {
		return "", fmt.Errorf("create %s: %w", agePath, err)
	}
	defer outFile.Close()

	w, err := age.Encrypt(outFile, recipient)
	if err != nil {
		os.Remove(agePath)
		return "", fmt.Errorf("age encrypt: %w", err)
	}

	if _, err := io.Copy(w, bytes.NewReader(archive)); err != nil {
		os.Remove(agePath)
		return "", fmt.Errorf("write encrypted data: %w", err)
	}

	if err := w.Close(); err != nil {
		os.Remove(agePath)
		return "", fmt.Errorf("finalize encryption: %w", err)
	}

	return agePath, nil
}

func tarRunDir(runDir string) ([]byte, error) {
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)

	base := filepath.Base(runDir)

	bm := GetBuildManifest()
	bmJSON, _ := json.MarshalIndent(bm, "", "  ")
	hdr := &tar.Header{
		Name: base + "/build_manifest.json",
		Mode: 0644,
		Size: int64(len(bmJSON)),
	}
	tw.WriteHeader(hdr)
	tw.Write(bmJSON)

	err := filepath.Walk(runDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}

		relPath := base + "/" + strings.TrimPrefix(path, runDir+string(os.PathSeparator))
		relPath = filepath.ToSlash(relPath)

		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return tw.WriteHeader(&tar.Header{
				Typeflag: tar.TypeSymlink,
				Name:     relPath,
				Linkname: target,
				Mode:     0644,
			})
		}

		realInfo, err := os.Stat(path)
		if err != nil {
			return err
		}

		header := &tar.Header{
			Name: relPath,
			Mode: 0644,
			Size: realInfo.Size(),
		}
		if err := tw.WriteHeader(header); err != nil {
			return err
		}

		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
	if err != nil {
		return nil, err
	}

	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gw.Close(); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}
