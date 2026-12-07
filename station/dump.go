package station

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/pflag"
)

type EmbeddedAsset struct {
	Path string // relative path in dump output (e.g. "firmware/merged.hex")
	Data []byte
}

func collectEmbeddedAssets() []EmbeddedAsset {
	var assets []EmbeddedAsset
	multiPhase := len(GetRegisteredPhases()) > 1

	// Phase-level embedded files — read directly from PhaseInfo.EmbeddedFiles
	for _, p := range GetRegisteredPhases() {
		info := p.Info()
		for path, data := range info.EmbeddedFiles {
			if len(data) == 0 {
				continue
			}
			outPath := path
			if multiPhase {
				outPath = info.ID + "/" + path
			}
			assets = append(assets, EmbeddedAsset{Path: outPath, Data: data})
		}
	}

	// Station-level embedded files — shared across all binaries
	if wav := GetEmbeddedSpeechWAV(); len(wav) > 0 {
		assets = append(assets, EmbeddedAsset{Path: "audio/conv_speech_10s.wav", Data: wav})
	}
	if wake := GetEmbeddedAADWakeTone(); len(wake) > 0 {
		assets = append(assets, EmbeddedAsset{Path: "audio/aad_wake_tone.wav", Data: wake})
	}
	if apk := GetCompanionAPK(); len(apk) > 0 {
		assets = append(assets, EmbeddedAsset{Path: "companion/anf-instrument.apk", Data: apk})
	}
	if cfg := GetConfigExample(); cfg != "" {
		assets = append(assets, EmbeddedAsset{Path: "config.yaml.example", Data: []byte(cfg)})
	}

	sort.Slice(assets, func(i, j int) bool { return assets[i].Path < assets[j].Path })
	return assets
}

func dumpEmbedded(outputDir string) error {
	prog := ActiveProgram()
	dirName := prog.BinaryName + "-dump"
	if dirName == "-dump" {
		dirName = "omi-dump"
	}
	dumpDir := filepath.Join(outputDir, dirName)

	if err := os.MkdirAll(dumpDir, 0755); err != nil {
		return fmt.Errorf("create dump dir: %w", err)
	}

	assets := collectEmbeddedAssets()
	if len(assets) == 0 {
		fmt.Println("No embedded files found in this binary.")
		return nil
	}

	fmt.Printf("Extracting embedded files to %s/\n\n", dumpDir)

	var checksumLines []string
	for _, a := range assets {
		destPath := filepath.Join(dumpDir, a.Path)
		if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
			return fmt.Errorf("create dir for %s: %w", a.Path, err)
		}
		if err := os.WriteFile(destPath, a.Data, 0644); err != nil {
			return fmt.Errorf("write %s: %w", a.Path, err)
		}
		hash := fmt.Sprintf("%x", sha256.Sum256(a.Data))
		fmt.Printf("  %-45s %8d bytes  sha256:%s\n", a.Path, len(a.Data), hash[:16]+"...")
		checksumLines = append(checksumLines, fmt.Sprintf("%s  %s", hash, a.Path))
	}

	checksumPath := filepath.Join(dumpDir, "checksums.txt")
	checksumContent := strings.Join(checksumLines, "\n") + "\n"
	if err := os.WriteFile(checksumPath, []byte(checksumContent), 0644); err != nil {
		return fmt.Errorf("write checksums.txt: %w", err)
	}

	fmt.Printf("\nWrote checksums.txt (%d files)\n", len(assets))
	fmt.Printf("Verify with: cd %s && sha256sum -c checksums.txt\n", dumpDir)
	return nil
}

func CmdDump(args []string) error {
	fs := pflag.NewFlagSet("dump", pflag.ExitOnError)
	source := fs.Bool("source", false, "Download source archive from platform")
	server := fs.String("server", "", "Override server URL")
	token := fs.String("token", "", "Override auth token")
	output := fs.String("output", ".", "Output directory")
	version := fs.String("version", "", "Release version (default: latest)")
	fs.Parse(args)

	if !*source {
		return dumpEmbedded(*output)
	}

	// Use SDK if available
	if c := Platform(); c != nil && ANFProgramID != "" && *server == "" {
		fmt.Printf("Downloading source via SDK...\n")
		destPath := filepath.Join(*output, ANFProgramID+"-source.zip")
		if err := c.DownloadReleaseSource(context.Background(), ANFProgramID, destPath); err != nil {
			return fmt.Errorf("SDK download failed: %w", err)
		}
		sourceDir := filepath.Join(*output, "source")
		fmt.Printf("Extracting to %s/\n", sourceDir)
		if err := extractZip(destPath, sourceDir); err != nil {
			return fmt.Errorf("extract source: %w", err)
		}
		os.Remove(destPath)
		fmt.Println("Source ready. Edit in source/, then run: ./<binary> patch")
		return nil
	}

	url := *server
	if url == "" {
		url = ANFBaseURL
	}
	if url == "" {
		return fmt.Errorf("no server URL — use --server or build with ANF_BASE_URL=...")
	}

	tok := *token
	if tok == "" {
		tok = ANFToken
	}

	tpID := ANFProgramID
	return dumpSource(url, tok, tpID, *version, *output)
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
	fmt.Println("Source ready. Edit in source/, then run: ./<binary> patch")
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

func downloadArtifact(url, token, outputDir, filename string) (string, error) {
	headers := map[string]string{}
	if token != "" {
		headers["Authorization"] = "Bearer " + token
	}

	resp, err := HttpDoWithRetry("GET", url, nil, headers, 300*time.Second)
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

type ReleaseInfo struct {
	ID          string `json:"id"`
	Version     string `json:"version"`
	ProgramName string `json:"program_name"`
	HasSrc      bool   `json:"has_source"`
	HasBin      bool   `json:"has_binary"`
}

func CmdReleases(args []string) error {
	fs := pflag.NewFlagSet("releases", pflag.ExitOnError)
	server := fs.String("server", "", "Override server URL")
	token := fs.String("token", "", "Override auth token")
	fs.Parse(args)

	// Use SDK if available
	if c := Platform(); c != nil && ANFProgramID != "" && *server == "" {
		releases, err := c.ListReleases(context.Background(), ANFProgramID, nil)
		if err != nil {
			return fmt.Errorf("SDK list releases: %w", err)
		}
		prog := ActiveProgram()
		fmt.Printf("%s releases:\n", prog.Name)
		for _, r := range releases {
			flags := ""
			if r.BinaryPath != "" {
				flags += " [bin]"
			}
			if r.SourcePath != "" {
				flags += " [src]"
			}
			fmt.Printf("  %s%s\n", r.Version, flags)
		}
		return nil
	}

	url := *server
	if url == "" {
		url = ANFBaseURL
	}
	if url == "" {
		return fmt.Errorf("no server URL")
	}

	tok := *token
	if tok == "" {
		tok = ANFToken
	}

	tpID := ANFProgramID
	endpoint := fmt.Sprintf("%s/api/v1/programs/%s/releases", url, tpID)

	headers := map[string]string{}
	if tok != "" {
		headers["Authorization"] = "Bearer " + tok
	}

	resp, err := HttpDoWithRetry("GET", endpoint, nil, headers, 30*time.Second)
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

	prog := ActiveProgram()
	fmt.Printf("%s releases:\n", prog.Name)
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
