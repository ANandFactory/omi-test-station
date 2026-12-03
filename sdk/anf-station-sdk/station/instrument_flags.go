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
type InstrumentSpec struct {
	Backend   string // "jlink", "native", "android", "esp32", "ppk2", "none", "auto"
	Transport string // "http", "adb", "" -- how the backend connects
	Address   string // serial number, port, host:port -- backend-specific address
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

type InstrumentFlags struct {
	Programmer InstrumentSpec
	UART       InstrumentSpec
	BLE        InstrumentSpec
	Speaker    InstrumentSpec
	Camera     InstrumentSpec
	Power      InstrumentSpec
	Phone      bool
}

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

type InstrumentHealth struct {
	Spec   string
	OK     bool
	Detail string
}

type DetectedInstruments struct {
	JLinkProbes  []string
	UARTPorts    []string
	AndroidPhone string
	CompanionApp string
	HasBleak     bool
	HasAfplay    bool

	Programmer InstrumentHealth
	UART       InstrumentHealth
	BLE        InstrumentHealth
	Speaker    InstrumentHealth
	Camera     InstrumentHealth
}

func DetectAllInstruments() DetectedInstruments {
	d := DetectedInstruments{}

	if out, err := exec.Command("nrfjprog", "--ids").Output(); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			line = strings.TrimSpace(line)
			if line != "" {
				d.JLinkProbes = append(d.JLinkProbes, line)
			}
		}
	}

	d.UARTPorts, _ = ListSerialPorts()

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

	if d.AndroidPhone != "" {
		d.CompanionApp = probeCompanionApp()
	}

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
		if _, err := exec.LookPath("powershell"); err == nil {
			d.HasAfplay = true
		}
	}
	d.HasBleak = true

	d.checkProgrammer()
	d.checkUART()
	d.checkBLE()
	d.checkSpeaker()
	d.checkCamera()

	return d
}

func (d *DetectedInstruments) checkProgrammer() {
	if len(d.JLinkProbes) == 0 {
		d.Programmer = InstrumentHealth{Spec: "--", Detail: "no J-Link probe found"}
		return
	}
	serial := d.JLinkProbes[0]
	out, err := exec.Command("nrfjprog", "--snr", serial, "--deviceversion").CombinedOutput()
	if err != nil {
		d.Programmer = InstrumentHealth{
			Spec:   "jlink:" + serial,
			Detail: "probe found but cannot read device -- check USB connection",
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
		d.UART = InstrumentHealth{Spec: "--", Detail: "no serial ports found"}
		return
	}
	port := d.UARTPorts[0]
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
			Detail: fmt.Sprintf("companion v%s -- BLE ready", d.CompanionApp),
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
	d.BLE = InstrumentHealth{Spec: "--", Detail: "no BLE backend available"}
}

func (d *DetectedInstruments) checkSpeaker() {
	if d.AndroidPhone != "" {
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
	d.Speaker = InstrumentHealth{Spec: "--", Detail: "no audio output available"}
}

func (d *DetectedInstruments) checkCamera() {
	if d.CompanionApp != "" {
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
			Detail: fmt.Sprintf("companion v%s -- camera ready", d.CompanionApp),
		}
		return
	}
	d.Camera = InstrumentHealth{Spec: "--", Detail: "no camera available"}
}

func openSerialPort(port string) (*os.File, error) {
	return os.OpenFile(port, os.O_RDWR, 0)
}

func probeCompanionApp() string {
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

func (f *InstrumentFlags) BuildInstrumentSet(baud int) (*InstrumentSet, error) {
	set := &InstrumentSet{}
	if baud == 0 {
		baud = 230400
	}

	// Hardware-specific: programmer, DUT ID, UART — via registered factory
	if !f.Programmer.IsEmpty() && f.Programmer.Backend != "none" {
		setup, err := resolvePlatformSetup(f.Programmer.Backend)
		if err != nil {
			return nil, err
		}
		if err := setup(f, baud, set); err != nil {
			return nil, err
		}
	}

	// Phone serial for android instruments
	phoneSerial := ""
	if f.Speaker.Backend == "android" && f.Speaker.Address != "" {
		phoneSerial = f.Speaker.Address
	}
	if f.BLE.Backend == "android" && f.BLE.Address != "" {
		phoneSerial = f.BLE.Address
	}

	needsCompanion := (f.BLE.Backend == "android" && f.BLE.Transport == "http") ||
		(f.Camera.Backend == "android" && f.Camera.Transport == "http")
	if needsCompanion {
		if err := EnsureCompanionApp(phoneSerial); err != nil {
			return nil, fmt.Errorf("companion app setup failed: %w", err)
		}
		set.CompanionPhone = phoneSerial
	}

	// BLE
	switch f.BLE.Backend {
	case "native":
		set.BLE = NewMacBLEHost()
	case "android":
		set.BLE = NewAndroidBLEHost(phoneSerial)
	case "none", "":
		// no BLE
	default:
		return nil, fmt.Errorf("unknown BLE backend: %q -- use native or android:http", f.BLE.Backend)
	}

	// Speaker (Audio)
	switch f.Speaker.Backend {
	case "native":
		set.Audio = NewMacAudioOutput()
	case "android":
		set.Audio = NewAndroidAudioOutput(phoneSerial)
	case "none", "":
		// no audio
	default:
		return nil, fmt.Errorf("unknown speaker backend: %q -- use native or android:adb", f.Speaker.Backend)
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
		return nil, fmt.Errorf("unknown camera backend: %q -- use android:http", f.Camera.Backend)
	}

	// Power Profiler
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
		return nil, fmt.Errorf("unknown power backend: %q -- use ppk2 or ppk2:<host>:<port>", f.Power.Backend)
	}

	return set, nil
}

func PrintDetectedInstruments(d DetectedInstruments) {
	fmt.Println("\nInstruments:")
	fmt.Println(strings.Repeat("─", 68))

	printHealth := func(name string, h InstrumentHealth) {
		icon := "✗"
		if h.OK {
			icon = "✓"
		}
		if h.Spec == "--" {
			icon = "--"
		}
		fmt.Printf("  %s %-14s %-28s %s\n", icon, name, h.Spec, h.Detail)
	}

	printHealth("Programmer", d.Programmer)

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
	if d.CompanionApp != "" && d.HasBleak {
		fmt.Printf("                     └─ native (also available -- host Bluetooth)\n")
	}

	printHealth("Speaker", d.Speaker)
	if d.AndroidPhone != "" && d.HasAfplay {
		fmt.Printf("                     └─ native (also available -- host speakers)\n")
	}

	printHealth("Camera", d.Camera)

	fmt.Println(strings.Repeat("─", 64))
}
