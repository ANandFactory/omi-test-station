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

func patchBase() (string, error) {
	if Version != "" {
		tag := Version
		if !strings.HasPrefix(tag, "v") {
			tag = "v" + tag
		}
		if err := exec.Command("git", "rev-parse", "--verify", tag+"^{commit}").Run(); err == nil {
			return tag, nil
		}
		if err := exec.Command("git", "rev-parse", "--verify", Version+"^{commit}").Run(); err == nil {
			return Version, nil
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
		return "", fmt.Errorf("cannot determine base commit — no tags, no Version, no root commit")
	}
	return strings.TrimSpace(string(out)), nil
}

func patchUpload(patches []string) error {
	url := ANFBaseURL
	if url == "" {
		return fmt.Errorf("no server URL — binary not built with ANF_BASE_URL")
	}

	tpID := ANFProgramID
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

	if Version != "" {
		writer.WriteField("base_version", Version)
	}

	writer.Close()

	phase := ActivePhase()
	fmt.Printf("Uploading %d patch(es) for %s...\n", len(patches), phase.Name)

	headers := map[string]string{
		"Content-Type": writer.FormDataContentType(),
	}
	if ANFToken != "" {
		headers["Authorization"] = "Bearer " + ANFToken
	}

	resp, err := httpDoWithRetry("POST", endpoint, body.Bytes(), headers, 120*time.Second)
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
