package station

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// CmdPatch creates git format-patch files and uploads them to the platform.
// No flags — the base revision comes from the burned-in firmware version,
// and commit messages come from git itself.
func CmdPatch(args []string) error {
	base, err := patchBase()
	if err != nil {
		return err
	}

	tmpDir, err := os.MkdirTemp("", "omi-patches-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	fmt.Printf("Creating patches since %s...\n", base)
	cmd := exec.Command("git", "format-patch", "-o", tmpDir, base+"..HEAD")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git format-patch failed: %w", err)
	}

	entries, _ := os.ReadDir(tmpDir)
	var patches []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".patch") {
			patches = append(patches, filepath.Join(tmpDir, e.Name()))
		}
	}
	if len(patches) == 0 {
		fmt.Println("No commits since release — nothing to submit.")
		return nil
	}

	fmt.Printf("%d patch(es) found. Uploading...\n", len(patches))
	return patchUpload(patches)
}

// patchBase determines the base commit for format-patch.
// Priority: FwVersion tag → GitSHA → latest tag → first commit.
func patchBase() (string, error) {
	if FwVersion != "" {
		tag := FwVersion
		if !strings.HasPrefix(tag, "v") {
			tag = "v" + tag
		}
		if err := exec.Command("git", "rev-parse", "--verify", tag+"^{commit}").Run(); err == nil {
			return tag, nil
		}
		if err := exec.Command("git", "rev-parse", "--verify", FwVersion+"^{commit}").Run(); err == nil {
			return FwVersion, nil
		}
	}

	if GitSHA != "" {
		if err := exec.Command("git", "rev-parse", "--verify", GitSHA+"^{commit}").Run(); err == nil {
			return GitSHA, nil
		}
	}

	out, err := exec.Command("git", "describe", "--tags", "--abbrev=0").Output()
	if err == nil {
		return strings.TrimSpace(string(out)), nil
	}

	out, err = exec.Command("git", "rev-list", "--max-parents=0", "HEAD").Output()
	if err != nil {
		return "", fmt.Errorf("cannot determine base commit — no tags, no FwVersion, no root commit")
	}
	return strings.TrimSpace(string(out)), nil
}

func patchUpload(patches []string) error {
	url := BaseURL()
	if url == "" {
		return fmt.Errorf("no server URL — binary not built with UPLOAD_URL")
	}

	phase := ActivePhase()
	tpID := resolveProgramID(phase)
	endpoint := fmt.Sprintf("%s/api/v1/programs/%s/patches", url, tpID)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	for _, p := range patches {
		f, err := os.Open(p)
		if err != nil {
			return fmt.Errorf("open %s: %w", p, err)
		}
		part, err := writer.CreateFormFile("patches", filepath.Base(p))
		if err != nil {
			f.Close()
			return err
		}
		io.Copy(part, f)
		f.Close()
	}

	writer.WriteField("phase", tpID)
	writer.WriteField("station_id", StationID)

	gitUser, _ := exec.Command("git", "config", "user.name").Output()
	if len(gitUser) > 0 {
		writer.WriteField("author", strings.TrimSpace(string(gitUser)))
	}

	if FwVersion != "" {
		writer.WriteField("base_version", FwVersion)
	}

	writer.Close()

	fmt.Printf("Uploading %d patch(es) for %s...\n", len(patches), phase.Name)

	client := &http.Client{Timeout: 120 * time.Second}
	req, err := http.NewRequest("POST", endpoint, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+AuthToken)
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("upload failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("server returned %d: %s", resp.StatusCode, string(respBody))
	}

	var result struct {
		PatchSetID string `json:"patch_set_id"`
		Count      int    `json:"count"`
	}
	if err := json.Unmarshal(respBody, &result); err == nil && result.PatchSetID != "" {
		fmt.Printf("Submitted: %s (%d patches)\n", result.PatchSetID, result.Count)
	} else {
		fmt.Println("Submitted OK")
	}

	return nil
}
