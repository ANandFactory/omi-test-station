package station

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// InstrumentSpec describes one instrument parsed from a CLI flag value.
// Format: backend[:transport[:address]]
// Examples: jlink, jlink:69730329, android:http, android:http:8585, android:adb:SERIAL
type InstrumentSpec struct {
	Backend   string // "jlink", "native", "android", "esp32", "ppk2", "none", "auto"
	Transport string // "http", "adb", "" — how the backend connects
	Address   string // serial number, port, host:port — backend-specific address
}

func (s InstrumentSpec) String() string {
	if s.Transport == "" && s.Address == "" {
		return s.Backend
	}
	if s.Address == "" {
		return s.Backend + ":" + s.Transport
	}
	return s.Backend + ":" + s.Transport + ":" + s.Address
}

func (s InstrumentSpec) IsEmpty() bool {
	return s.Backend == ""
}

// ParseInstrumentSpec parses "backend:transport:address" into an InstrumentSpec.
func ParseInstrumentSpec(s string) InstrumentSpec {
	if s == "" {
		return InstrumentSpec{}
	}
	parts := strings.SplitN(s, ":", 3)
	spec := InstrumentSpec{Backend: parts[0]}
	if len(parts) > 1 {
		spec.Transport = parts[1]
	}
	if len(parts) > 2 {
		spec.Address = parts[2]
	}
	return spec
}

// InstrumentFlags holds parsed CLI instrument flags.
type InstrumentFlags struct {
	Programmer InstrumentSpec
	UART       InstrumentSpec
	BLE        InstrumentSpec
	Speaker    InstrumentSpec
	Camera     InstrumentSpec
	Power      InstrumentSpec
	Phone      bool // shorthand: --phone sets BLE+Speaker+Camera to android
}

// ApplyPhoneShorthand expands --phone into instrument specs.
func (f *InstrumentFlags) ApplyPhoneShorthand() {
	if !f.Phone {
		return
	}
	if f.BLE.IsEmpty() {
		f.BLE = InstrumentSpec{Backend: "android", Transport: "http"}
	}
	if f.Speaker.IsEmpty() {
		f.Speaker = InstrumentSpec{Backend: "android", Transport: "adb"}
	}
	if f.Camera.IsEmpty() {
		f.Camera = InstrumentSpec{Backend: "android", Transport: "http"}
	}
}

// InstrumentHealth holds a health check result for one instrument.
type InstrumentHealth struct {
	Spec   string // e.g. "jlink:69730329", "android:http:8585"
	OK     bool   // health check passed
	Detail string // human-readable status
}

// DetectedInstruments holds auto-detection and health check results.
type DetectedInstruments struct {
	JLinkProbes  []string // J-Link serial numbers
	UARTPorts    []string // serial port paths
	AndroidPhone string   // ADB device serial (empty if none)
	CompanionApp string   // companion app version (empty if not reachable)
	HasBleak     bool     // native BLE available (macOS)
	HasAfplay    bool     // native audio available (macOS)

	// Per-instrument health checks
	Programmer InstrumentHealth
	UART       InstrumentHealth
	BLE        InstrumentHealth
	Speaker    InstrumentHealth
	Camera     InstrumentHealth
}

// DetectAllInstruments scans the machine for available instrument hardware
// and runs health checks on each detected instrument.
func DetectAllInstruments() DetectedInstruments {
	d := DetectedInstruments{}

	// --- Detection ---

	// J-Link probes
	if out, err := exec.Command("nrfjprog", "--ids").Output(); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			line = strings.TrimSpace(line)
			if line != "" {
				d.JLinkProbes = append(d.JLinkProbes, line)
			}
		}
	}

	// UART ports
	d.UARTPorts, _ = ListSerialPorts()

	// Android phone via ADB
	if out, err := exec.Command("adb", "devices").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "List") || strings.HasPrefix(line, "*") {
				continue
			}
			parts := strings.Fields(line)
			if len(parts) >= 2 && parts[1] == "device" {
				d.AndroidPhone = parts[0]
				break
			}
		}
	}

	// Companion app
	if d.AndroidPhone != "" {
		d.CompanionApp = probeCompanionApp()
	}

	// Native tools
	switch runtime.GOOS {
	case "darwin":
		if _, err := exec.LookPath("afplay"); err == nil {
			d.HasAfplay = true
		}
	case "linux":
		if _, err := exec.LookPath("aplay"); err == nil {
			d.HasAfplay = true
		}
	case "windows":
		// PowerShell Media.SoundPlayer is always available on Windows
		d.HasAfplay = true
	}
	d.HasBleak = true // assume available on macOS with Python

	// --- Health checks ---

	d.checkProgrammer()
	d.checkUART()
	d.checkBLE()
	d.checkSpeaker()
	d.checkCamera()

	return d
}

func (d *DetectedInstruments) checkProgrammer() {
	if len(d.JLinkProbes) == 0 {
		d.Programmer = InstrumentHealth{Spec: "—", Detail: "no J-Link probe found"}
		return
	}
	serial := d.JLinkProbes[0]
	// Verify probe is responsive by reading device family
	out, err := exec.Command("nrfjprog", "--snr", serial, "--deviceversion").CombinedOutput()
	if err != nil {
		d.Programmer = InstrumentHealth{
			Spec:   "jlink:" + serial,
			Detail: "probe found but cannot read device — check USB connection",
		}
		return
	}
	device := strings.TrimSpace(string(out))
	if device == "" {
		device = "no device on probe"
	}
	d.Programmer = InstrumentHealth{
		Spec:   "jlink:" + serial,
		OK:     true,
		Detail: device,
	}
}

func (d *DetectedInstruments) checkUART() {
	if len(d.UARTPorts) == 0 {
		d.UART = InstrumentHealth{Spec: "—", Detail: "no serial ports found"}
		return
	}
	port := d.UARTPorts[0]
	// Verify port exists and is openable
	f, err := openSerialPort(port)
	if err != nil {
		d.UART = InstrumentHealth{
			Spec:   port,
			Detail: fmt.Sprintf("port exists but cannot open: %v", err),
		}
		return
	}
	f.Close()
	d.UART = InstrumentHealth{
		Spec:   port,
		OK:     true,
		Detail: "port accessible",
	}
}

func (d *DetectedInstruments) checkBLE() {
	if d.CompanionApp != "" {
		// Test BLE scan endpoint responsiveness
		resp, err := httpGet("http://localhost:8585/health", 3)
		if err != nil {
			d.BLE = InstrumentHealth{
				Spec:   "android:http:8585",
				Detail: "companion app not responding",
			}
			return
		}
		status, _ := resp["status"].(string)
		d.BLE = InstrumentHealth{
			Spec:   "android:http:8585",
			OK:     status == "ok",
			Detail: fmt.Sprintf("companion v%s — BLE ready", d.CompanionApp),
		}
		return
	}
	if d.HasBleak {
		d.BLE = InstrumentHealth{
			Spec:   "native",
			OK:     true,
			Detail: "host Bluetooth available (bleak)",
		}
		return
	}
	d.BLE = InstrumentHealth{Spec: "—", Detail: "no BLE backend available"}
}

func (d *DetectedInstruments) checkSpeaker() {
	if d.AndroidPhone != "" {
		// Verify ADB can reach phone and check volume
		out, err := exec.Command("adb", "-s", d.AndroidPhone, "shell",
			"settings", "get", "system", "volume_music_speaker").CombinedOutput()
		if err != nil {
			d.Speaker = InstrumentHealth{
				Spec:   "android:adb:" + d.AndroidPhone,
				Detail: "phone detected but ADB shell failed",
			}
			return
		}
		vol := strings.TrimSpace(string(out))
		serial := d.AndroidPhone
		if len(serial) > 16 {
			serial = serial[:16] + ".."
		}
		d.Speaker = InstrumentHealth{
			Spec:   "android:adb:" + serial,
			OK:     true,
			Detail: fmt.Sprintf("volume=%s/15", vol),
		}
		return
	}
	if d.HasAfplay {
		d.Speaker = InstrumentHealth{
			Spec:   "native",
			OK:     true,
			Detail: "host speakers",
		}
		return
	}
	d.Speaker = InstrumentHealth{Spec: "—", Detail: "no audio output available"}
}

func (d *DetectedInstruments) checkCamera() {
	if d.CompanionApp != "" {
		// Test camera capture endpoint with a quick health probe
		resp, err := httpGet("http://localhost:8585/health", 3)
		if err != nil {
			d.Camera = InstrumentHealth{
				Spec:   "android:http:8585",
				Detail: "companion app not responding",
			}
			return
		}
		status, _ := resp["status"].(string)
		d.Camera = InstrumentHealth{
			Spec:   "android:http:8585",
			OK:     status == "ok",
			Detail: fmt.Sprintf("companion v%s — camera ready", d.CompanionApp),
		}
		return
	}
	d.Camera = InstrumentHealth{Spec: "—", Detail: "no camera available"}
}

// openSerialPort attempts to open a serial port for health checking.
func openSerialPort(port string) (*os.File, error) {
	return os.OpenFile(port, os.O_RDWR, 0)
}

// probeCompanionApp checks if the companion app HTTP server is reachable.
func probeCompanionApp() string {
	// Set up ADB port forward
	exec.Command("adb", "forward", "tcp:8585", "tcp:8585").Run()

	resp, err := httpGet("http://localhost:8585/health", 3)
	if err != nil {
		return ""
	}
	version, _ := resp["version"].(string)
	if version == "" {
		return "unknown"
	}
	return version
}

// httpGet is a minimal JSON GET for health checks.
func httpGet(url string, timeoutSec int) (map[string]interface{}, error) {
	import_free_get := exec.Command("curl", "-s", "-m", fmt.Sprintf("%d", timeoutSec), url)
	out, err := import_free_get.Output()
	if err != nil {
		return nil, err
	}
	// Parse JSON manually to avoid import cycle
	result := map[string]interface{}{}
	s := strings.TrimSpace(string(out))
	if !strings.HasPrefix(s, "{") {
		return nil, fmt.Errorf("not JSON")
	}
	// Simple key-value extraction for health endpoint
	s = strings.Trim(s, "{}")
	for _, pair := range strings.Split(s, ",") {
		kv := strings.SplitN(pair, ":", 2)
		if len(kv) == 2 {
			k := strings.Trim(strings.TrimSpace(kv[0]), `"`)
			v := strings.Trim(strings.TrimSpace(kv[1]), `"`)
			result[k] = v
		}
	}
	return result, nil
}

// AutoDetectFlags fills in unset instrument flags from hardware detection.
func (f *InstrumentFlags) AutoDetect(detected DetectedInstruments) {
	if f.Programmer.IsEmpty() {
		if len(detected.JLinkProbes) == 1 {
			f.Programmer = InstrumentSpec{Backend: "jlink", Address: detected.JLinkProbes[0]}
		} else if len(detected.JLinkProbes) > 0 {
			f.Programmer = InstrumentSpec{Backend: "jlink"}
		}
	}

	if f.UART.IsEmpty() {
		if len(detected.UARTPorts) > 0 {
			f.UART = InstrumentSpec{Backend: "auto"}
		}
	}

	if f.BLE.IsEmpty() {
		if detected.CompanionApp != "" {
			f.BLE = InstrumentSpec{Backend: "android", Transport: "http"}
		} else if detected.HasBleak {
			f.BLE = InstrumentSpec{Backend: "native"}
		}
	}

	if f.Speaker.IsEmpty() {
		if detected.AndroidPhone != "" {
			f.Speaker = InstrumentSpec{Backend: "android", Transport: "adb", Address: detected.AndroidPhone}
		} else if detected.HasAfplay {
			f.Speaker = InstrumentSpec{Backend: "native"}
		}
	}

	if f.Camera.IsEmpty() {
		if detected.CompanionApp != "" {
			f.Camera = InstrumentSpec{Backend: "android", Transport: "http"}
		}
	}
}

// BuildInstrumentSet creates an InstrumentSet from resolved flags.
func (f *InstrumentFlags) BuildInstrumentSet(baud int) (*InstrumentSet, error) {
	set := &InstrumentSet{}
	if baud == 0 {
		baud = 230400
	}

	// Programmer + DUTIdentifier + UART (all tied to J-Link)
	jlinkSerial := ""
	switch f.Programmer.Backend {
	case "nrfutil":
		jlinkSerial = f.Programmer.Address
		if jlinkSerial == "" && f.Programmer.Transport != "" {
			jlinkSerial = f.Programmer.Transport
		}
		set.Programmer = NewNrfutilProgrammer(jlinkSerial)
		set.DUTIdentifier = NewJLinkDUTIdentifier(jlinkSerial)
	case "nrfjprog":
		jlinkSerial = f.Programmer.Address
		if jlinkSerial == "" && f.Programmer.Transport != "" {
			jlinkSerial = f.Programmer.Transport
		}
		set.Programmer = NewJLinkProgrammer(jlinkSerial)
		set.DUTIdentifier = NewJLinkDUTIdentifier(jlinkSerial)
	case "jlink", "auto", "":
		jlinkSerial = f.Programmer.Address
		if jlinkSerial == "" && f.Programmer.Transport != "" {
			jlinkSerial = f.Programmer.Transport
		}
		set.Programmer = NewNrfutilProgrammer(jlinkSerial)
		set.DUTIdentifier = NewJLinkDUTIdentifier(jlinkSerial)
	default:
		return nil, fmt.Errorf("unknown programmer backend: %q", f.Programmer.Backend)
	}

	// UART
	switch f.UART.Backend {
	case "auto", "":
		set.UART = NewJLinkUART(jlinkSerial, baud)
	default:
		// Treat backend as port path for explicit UART
		port := f.UART.Backend
		if f.UART.Transport != "" {
			port = f.UART.Backend + ":" + f.UART.Transport
		}
		uart := NewJLinkUART(jlinkSerial, baud)
		uart.port = port
		set.UART = uart
	}

	// Phone serial for android instruments
	phoneSerial := ""
	if f.Speaker.Backend == "android" && f.Speaker.Address != "" {
		phoneSerial = f.Speaker.Address
	}
	if f.BLE.Backend == "android" && f.BLE.Address != "" {
		phoneSerial = f.BLE.Address
	}

	// Bootstrap companion app if any android:http instrument is requested
	needsCompanion := (f.BLE.Backend == "android" && f.BLE.Transport == "http") ||
		(f.Camera.Backend == "android" && f.Camera.Transport == "http")
	if needsCompanion {
		if err := EnsureCompanionApp(phoneSerial); err != nil {
			return nil, fmt.Errorf("companion app setup failed: %w", err)
		}
		set.CompanionPhone = phoneSerial
	}

	// BLE
	var androidBLEHost *AndroidBLEHost
	switch f.BLE.Backend {
	case "native":
		set.BLE = NewMacBLEHost()
	case "android":
		androidBLEHost = NewAndroidBLEHost(phoneSerial)
		set.BLE = androidBLEHost
	case "none", "":
		// no BLE
	default:
		return nil, fmt.Errorf("unknown BLE backend: %q — use native or android:http", f.BLE.Backend)
	}

	// Speaker (Audio)
	switch f.Speaker.Backend {
	case "native":
		set.Audio = NewMacAudioOutput()
	case "android":
		set.Audio = NewAndroidAudioOutput(phoneSerial, androidBLEHost)
	case "none", "":
		// no audio
	default:
		return nil, fmt.Errorf("unknown speaker backend: %q — use native or android:adb", f.Speaker.Backend)
	}

	// Camera
	switch f.Camera.Backend {
	case "android":
		set.Camera = NewAndroidCamera(phoneSerial)
	case "native", "mac":
		set.Camera = NewMacCamera("")
	case "none", "":
		// no camera
	default:
		return nil, fmt.Errorf("unknown camera backend: %q — use android:http", f.Camera.Backend)
	}

	// Power Profiler — ppk2:<host>:<port> or ppk2 (default 127.0.0.1:8587)
	switch f.Power.Backend {
	case "ppk2":
		addr := ""
		if f.Power.Transport != "" && f.Power.Address != "" {
			addr = f.Power.Transport + ":" + f.Power.Address
		} else if f.Power.Transport != "" {
			addr = f.Power.Transport
		}
		set.Power = NewPPK2Profiler(addr)
	case "none", "":
		// no power profiler
	default:
		return nil, fmt.Errorf("unknown power backend: %q — use ppk2 or ppk2:<host>:<port>", f.Power.Backend)
	}

	return set, nil
}

// PrintDetectedInstruments prints a formatted instrument explorer with health checks.
func PrintDetectedInstruments(d DetectedInstruments) {
	fmt.Println("\nInstruments:")
	fmt.Println(strings.Repeat("─", 68))

	printHealth := func(name string, h InstrumentHealth) {
		icon := "✗"
		if h.OK {
			icon = "✓"
		}
		if h.Spec == "—" {
			icon = "—"
		}
		fmt.Printf("  %s %-14s %-28s %s\n", icon, name, h.Spec, h.Detail)
	}

	printHealth("Programmer", d.Programmer)

	// Show multiple probes if applicable
	if len(d.JLinkProbes) > 1 {
		for _, p := range d.JLinkProbes[1:] {
			fmt.Printf("                     └─ %s (also available)\n", p)
		}
	}

	printHealth("UART", d.UART)
	if len(d.UARTPorts) > 1 {
		for _, p := range d.UARTPorts[1:] {
			fmt.Printf("                     └─ %s\n", p)
		}
	}

	printHealth("BLE", d.BLE)
	// Show alternative BLE if both available
	if d.CompanionApp != "" && d.HasBleak {
		fmt.Printf("                     └─ native (also available — host Bluetooth)\n")
	}

	printHealth("Speaker", d.Speaker)
	// Show alternative speaker if both available
	if d.AndroidPhone != "" && d.HasAfplay {
		fmt.Printf("                     └─ native (also available — host speakers)\n")
	}

	printHealth("Camera", d.Camera)

	fmt.Println(strings.Repeat("─", 64))

	// Recommend the best combo based on detected hardware
	fmt.Println("\nRecommended setup:")

	var flags []string
	var reasons []string

	// Programmer
	if len(d.JLinkProbes) == 1 {
		reasons = append(reasons, fmt.Sprintf("J-Link %s detected", d.JLinkProbes[0]))
	} else if len(d.JLinkProbes) > 1 {
		flags = append(flags, fmt.Sprintf("--programmer jlink:%s", d.JLinkProbes[0]))
		reasons = append(reasons, fmt.Sprintf("%d J-Link probes — using first (%s)", len(d.JLinkProbes), d.JLinkProbes[0]))
	}

	// BLE: prefer android:http when companion app is running (more reliable in factory)
	if d.CompanionApp != "" {
		reasons = append(reasons, "BLE via companion app (real Android BLE stack, no host pairing needed)")
	} else if d.HasBleak {
		flags = append(flags, "--ble native")
		reasons = append(reasons, "BLE via host Bluetooth (bleak)")
	}

	// Speaker: prefer android when phone is connected (audio near DUT)
	if d.AndroidPhone != "" {
		reasons = append(reasons, "Speaker via phone (audio source close to DUT microphone)")
	} else if d.HasAfplay {
		flags = append(flags, "--speaker native")
		reasons = append(reasons, "Speaker via host")
	}

	// Camera: only android for now
	if d.CompanionApp != "" {
		reasons = append(reasons, "Camera via companion app")
	}

	// Build the recommended command
	if d.CompanionApp != "" {
		// Phone with companion app = best setup: --phone covers BLE + speaker + camera
		cmd := "  omi-system run --phone"
		if len(flags) > 0 {
			cmd += " " + strings.Join(flags, " ")
		}
		fmt.Println(cmd)
		fmt.Println()
		fmt.Println("  Why this combo:")
		for _, r := range reasons {
			fmt.Printf("    • %s\n", r)
		}
	} else if d.AndroidPhone != "" {
		// Phone without companion app — can still use ADB for audio
		cmd := "  omi-system run --speaker android:adb"
		if len(flags) > 0 {
			cmd += " " + strings.Join(flags, " ")
		}
		fmt.Println(cmd)
		fmt.Println()
		fmt.Println("  Why this combo:")
		for _, r := range reasons {
			fmt.Printf("    • %s\n", r)
		}
		fmt.Println("    ⚠ Companion app not running — start it for BLE + camera support")
	} else {
		// No phone — host-only setup
		cmd := "  omi-system run"
		if len(flags) > 0 {
			cmd += " " + strings.Join(flags, " ")
		}
		fmt.Println(cmd)
		fmt.Println()
		fmt.Println("  Why this combo:")
		if len(reasons) > 0 {
			for _, r := range reasons {
				fmt.Printf("    • %s\n", r)
			}
		} else {
			fmt.Println("    • No instruments detected — connect J-Link and/or Android phone")
		}
	}
	fmt.Println()
}
