package station

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

//go:embed embed/station_guide.html
var stationGuideHTML string

func CmdGuide() {
	phase := ActivePhase()
	bin := phase.BinaryName
	if bin == "" {
		bin = "omi-fct"
	}
	ver := VersionString()

	html := strings.ReplaceAll(stationGuideHTML, "{{BINARY}}", bin)
	html = strings.ReplaceAll(html, "{{VERSION}}", ver)

	tmp := filepath.Join(os.TempDir(), bin+"-guide.html")
	if err := os.WriteFile(tmp, []byte(html), 0644); err != nil {
		fmt.Fprintf(os.Stderr, "guide: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Station guide: %s\n", tmp)
	if err := openBrowser(tmp); err != nil {
		fmt.Printf("Open the file above in a browser to view the guide.\n")
	}
}

func openBrowser(path string) error {
	url := "file://" + path
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", url).Start()
	case "linux":
		return exec.Command("xdg-open", url).Start()
	case "windows":
		return exec.Command("cmd", "/c", "start", url).Start()
	}
	return fmt.Errorf("unsupported OS: %s", runtime.GOOS)
}

func PrintInfo() {
	phase := ActivePhase()
	bm := GetBuildManifest()
	fmt.Printf("%s — %s\n", ProgramVersionString(), phase.FullName)
	fmt.Printf("Station: %s\n\n", StationVersionString())

	if StationID != "" {
		fmt.Println("Station (burned at build time):")
		fmt.Printf("  ID:       %s\n", bm.StationID)
		fmt.Printf("  Location: %s\n", bm.Location)
		fmt.Printf("  Operator: %s\n", bm.Operator)
		fmt.Printf("  Phase:    %s\n", bm.Phase)
	} else {
		fmt.Println("Station: (NOT SET — binary built without station identity)")
	}

	fmt.Println()
	fmt.Println("Firmware (embedded):")
	if gv := GoldenFirmwareVersion(); gv != "" {
		fmt.Printf("  Golden:  v%s (from %s)\n", gv, goldenManifest.Source)
	}
	if bm.FWAppSHA256 != "" {
		fmt.Printf("  APP hex: sha256:%s\n", bm.FWAppSHA256[:16]+"...")
		fmt.Printf("  NET hex: sha256:%s\n", bm.FWNetSHA256[:16]+"...")
	} else {
		fmt.Println("  (hashes not set — dev build)")
	}

	fmt.Println()
	fmt.Println("Security:")
	if bm.PublicKey != "" {
		fmt.Printf("  Encryption: age (X25519)\n")
		pk := bm.PublicKey
		if len(pk) > 20 {
			pk = pk[:20] + "..."
		}
		fmt.Printf("  Public key: %s\n", pk)
	} else {
		fmt.Println("  Encryption: (no age key — results will NOT be encrypted)")
	}
	if IsPlatformMode() {
		fmt.Printf("  Platform:   %s\n", EffectiveBaseURL())
		fmt.Printf("  Auth token: %s...%s\n", ANFToken[:8], ANFToken[len(ANFToken)-4:])
	}

	fmt.Println()
	fmt.Println("JSON:")
	j, _ := json.MarshalIndent(bm, "  ", "  ")
	fmt.Printf("  %s\n", string(j))
}

func VersionString() string {
	if Version != "" {
		return "v" + strings.TrimPrefix(Version, "v")
	}
	return "dev"
}
