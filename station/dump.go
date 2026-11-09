package station

import (
	"archive/zip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func CmdDump(args []string) error {
	fs := flag.NewFlagSet("dump", flag.ExitOnError)
	source := fs.Bool("source", false, "Download source archive instead of binary")
	server := fs.String("server", "", "Override server URL")
	token := fs.String("token", "", "Override auth token")
	output := fs.String("output", ".", "Output directory")
	version := fs.String("version", "", "Release version (default: latest)")
	fs.Parse(args)

	url := *server
	if url == "" {
		url = BaseURL()
	}
	if url == "" {
		return fmt.Errorf("no server URL — use --server or build with UPLOAD_URL=...")
	}

	tok := *token
	if tok == "" {
		tok = AuthToken
	}

	phase := ActivePhase()
	tpID := resolveProgramID(phase)

	if !*source {
		fmt.Println("Usage: dump --source    Download source code for this firmware")
		fmt.Println("       dump --source --version v1.0.4")
		fmt.Println()
		fmt.Println("The binary you are running IS the firmware tool — use dump --source")
		fmt.Println("to get the source code for inspection or patching.")
		return nil
	}
	return dumpSource(url, tok, tpID, *version, *output)
}

func resolveProgramID(phase PhaseConfig) string {
	if ProgramID != "" {
		return ProgramID
	}
	return phase.ID
}

func dumpSource(baseURL, token, phaseID, version, outputDir string) error {
	endpoint := fmt.Sprintf("%s/api/v1/programs/%s/source", baseURL, phaseID)
	if version != "" {
		endpoint += "?version=" + version
	}

	fmt.Printf("Downloading %s source archive...\n", phaseID)
	zipPath, err := downloadArtifact(endpoint, token, outputDir, phaseID+"-source.zip")
	if err != nil {
		return err
	}

	sourceDir := filepath.Join(outputDir, "source")
	fmt.Printf("Extracting to %s/\n", sourceDir)
	if err := extractZip(zipPath, sourceDir); err != nil {
		return fmt.Errorf("extract source: %w", err)
	}
	os.Remove(zipPath)
	fmt.Println("Source ready. Edit in source/, then run: ../omi-fct patch")
	return nil
}

func extractZip(zipPath, destDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	for _, f := range r.File {
		name := f.Name
		// Strip the top-level directory (e.g. "omi-fct-firmware-source/")
		if i := strings.IndexByte(name, '/'); i >= 0 {
			name = name[i+1:]
		}
		if name == "" {
			continue
		}

		target := filepath.Join(destDir, name)
		if !strings.HasPrefix(target, filepath.Clean(destDir)+string(os.PathSeparator)) {
			continue
		}

		if f.FileInfo().IsDir() {
			os.MkdirAll(target, 0o755)
			continue
		}

		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}

		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, f.Mode())
		if err != nil {
			rc.Close()
			return err
		}
		io.Copy(out, rc)
		out.Close()
		rc.Close()
	}
	return nil
}

func dumpBinary(baseURL, token, phaseID, version, outputDir string) error {
	endpoint := fmt.Sprintf("%s/api/v1/programs/%s/binary", baseURL, phaseID)
	if version != "" {
		endpoint += "?version=" + version
	}

	fmt.Printf("Downloading %s binary...\n", phaseID)
	_, err := downloadArtifact(endpoint, token, outputDir, phaseID+"-release.zip")
	return err
}

// downloadArtifact downloads a file and returns the saved path.
func downloadArtifact(url, token, outputDir, filename string) (string, error) {
	client := &http.Client{Timeout: 300 * time.Second}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("server returned %d: %s", resp.StatusCode, string(body))
	}

	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if fn := parseFilename(cd); fn != "" {
			filename = fn
		}
	}

	outPath := filepath.Join(outputDir, filename)
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return "", fmt.Errorf("create output dir: %w", err)
	}

	f, err := os.Create(outPath)
	if err != nil {
		return "", fmt.Errorf("create file: %w", err)
	}
	defer f.Close()

	n, err := io.Copy(f, resp.Body)
	if err != nil {
		return "", fmt.Errorf("write file: %w", err)
	}

	fmt.Printf("Saved: %s (%.1f KB)\n", outPath, float64(n)/1024)
	return outPath, nil
}

func parseFilename(cd string) string {
	for _, part := range splitHeader(cd) {
		if len(part) > 10 && part[:9] == "filename=" {
			fn := part[9:]
			if len(fn) >= 2 && fn[0] == '"' && fn[len(fn)-1] == '"' {
				fn = fn[1 : len(fn)-1]
			}
			return fn
		}
	}
	return ""
}

func splitHeader(s string) []string {
	var parts []string
	for _, p := range split(s, ';') {
		parts = append(parts, trim(p))
	}
	return parts
}

func split(s string, sep byte) []string {
	var result []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == sep {
			result = append(result, s[start:i])
			start = i + 1
		}
	}
	result = append(result, s[start:])
	return result
}

func trim(s string) string {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	j := len(s)
	for j > i && (s[j-1] == ' ' || s[j-1] == '\t') {
		j--
	}
	return s[i:j]
}

// ReleaseInfo returned by the platform API
type ReleaseInfo struct {
	ID              string `json:"id"`
	Version         string `json:"version"`
	ProgramName string `json:"program_name"`
	HasSrc          bool   `json:"has_source"`
	HasBin          bool   `json:"has_binary"`
}

func CmdReleases(args []string) error {
	fs := flag.NewFlagSet("releases", flag.ExitOnError)
	server := fs.String("server", "", "Override server URL")
	token := fs.String("token", "", "Override auth token")
	fs.Parse(args)

	url := *server
	if url == "" {
		url = BaseURL()
	}
	if url == "" {
		return fmt.Errorf("no server URL")
	}

	tok := *token
	if tok == "" {
		tok = AuthToken
	}

	phase := ActivePhase()
	tpID := resolveProgramID(phase)
	endpoint := fmt.Sprintf("%s/api/v1/programs/%s/releases", url, tpID)

	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest("GET", endpoint, nil)
	if err != nil {
		return err
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("server returned %d: %s", resp.StatusCode, string(body))
	}

	var releases []ReleaseInfo
	if err := json.Unmarshal(body, &releases); err != nil {
		return fmt.Errorf("parse response: %w", err)
	}

	fmt.Printf("%s releases:\n", phase.Name)
	for _, r := range releases {
		flags := ""
		if r.HasBin {
			flags += " [bin]"
		}
		if r.HasSrc {
			flags += " [src]"
		}
		fmt.Printf("  %s%s\n", r.Version, flags)
	}
	return nil
}
