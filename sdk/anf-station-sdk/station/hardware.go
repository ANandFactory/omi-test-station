package station

import (
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

type MachineInfo struct {
	OS          string            `json:"os"`
	Arch        string            `json:"arch"`
	Hostname    string            `json:"hostname"`
	MACAddr     string            `json:"mac_address,omitempty"`
	CPU         string            `json:"cpu,omitempty"`
	Serial      string            `json:"serial,omitempty"`
	GoVer       string            `json:"go_version"`
	PythonVer   string            `json:"python_version,omitempty"`
	NrfjprogVer string            `json:"nrfjprog_version,omitempty"`
	NrfutilVer  string            `json:"nrfutil_version,omitempty"`
	PyPackages  map[string]string `json:"python_packages,omitempty"`
}

func GetMachineInfo() MachineInfo {
	hostname, _ := os.Hostname()
	return MachineInfo{
		OS:          runtime.GOOS + "/" + osVersion(),
		Arch:        runtime.GOARCH,
		Hostname:    hostname,
		MACAddr:     primaryMAC(),
		CPU:         cpuModel(),
		Serial:      machineSerial(),
		GoVer:       strings.TrimPrefix(runtime.Version(), "go"),
		PythonVer:   toolVersion("python3", "--version"),
		NrfjprogVer: toolVersion("nrfjprog", "--version"),
		NrfutilVer:  toolVersion("nrfutil", "--version"),
		PyPackages:  pythonPackageVersions(),
	}
}

func pythonPackageVersions() map[string]string {
	pkgs := []string{"bleak", "pyserial", "ppk2_api"}
	script := "import importlib.metadata as m\nfor p in ['" +
		strings.Join(pkgs, "','") +
		"']:\n try:\n  print(p+'='+m.version(p))\n except: pass"
	out, err := exec.Command("python3", "-Ic", script).Output()
	if err != nil {
		return nil
	}
	result := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if i := strings.Index(line, "="); i > 0 {
			result[line[:i]] = line[i+1:]
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func primaryMAC() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 || len(iface.HardwareAddr) == 0 {
			continue
		}
		if iface.Flags&net.FlagUp != 0 {
			return iface.HardwareAddr.String()
		}
	}
	for _, iface := range ifaces {
		if len(iface.HardwareAddr) > 0 {
			return iface.HardwareAddr.String()
		}
	}
	return ""
}

func cpuModel() string {
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command("sysctl", "-n", "machdep.cpu.brand_string").Output()
		if err == nil {
			return strings.TrimSpace(string(out))
		}
	case "linux":
		out, err := exec.Command("grep", "-m1", "model name", "/proc/cpuinfo").Output()
		if err == nil {
			s := strings.TrimSpace(string(out))
			if i := strings.Index(s, ":"); i >= 0 {
				return strings.TrimSpace(s[i+1:])
			}
		}
	case "windows":
		out, err := exec.Command("powershell", "-NoProfile", "-Command",
			"(Get-CimInstance Win32_Processor).Name").Output()
		if err == nil {
			s := strings.TrimSpace(string(out))
			if s != "" {
				return s
			}
		}
	}
	return ""
}

func machineSerial() string {
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command("ioreg", "-l").Output()
		if err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				if strings.Contains(line, "IOPlatformSerialNumber") {
					if i := strings.LastIndex(line, "\""); i > 0 {
						s := line[:i]
						if j := strings.LastIndex(s, "\""); j >= 0 {
							return s[j+1:]
						}
					}
				}
			}
		}
	case "linux":
		out, err := exec.Command("cat", "/sys/class/dmi/id/board_serial").Output()
		if err == nil {
			s := strings.TrimSpace(string(out))
			if s != "" && s != "None" {
				return s
			}
		}
	case "windows":
		out, err := exec.Command("powershell", "-NoProfile", "-Command",
			"(Get-CimInstance Win32_BIOS).SerialNumber").Output()
		if err == nil {
			s := strings.TrimSpace(string(out))
			if s != "" && s != "None" {
				return s
			}
		}
	}
	return ""
}

func toolVersion(name string, arg string) string {
	out, err := exec.Command(name, arg).CombinedOutput()
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(out))
	if i := strings.Index(s, "\n"); i >= 0 {
		s = s[:i]
	}
	for _, prefix := range []string{"Python ", "nrfjprog version: ", "nrfutil "} {
		s = strings.TrimPrefix(s, prefix)
	}
	s = strings.TrimSpace(s)
	return s
}

func BuildMachineMeta(m MachineInfo, instruments []InstrumentInfo) map[string]string {
	meta := map[string]string{
		"Machine OS":   m.OS,
		"Machine Arch": m.Arch,
		"Machine Host": m.Hostname,
		"Go Version":   m.GoVer,
	}
	if m.MACAddr != "" {
		meta["MAC Address"] = m.MACAddr
	}
	if m.CPU != "" {
		meta["CPU"] = m.CPU
	}
	if m.Serial != "" {
		meta["Machine Serial"] = m.Serial
	}
	if m.PythonVer != "" {
		meta["Python Version"] = m.PythonVer
	}
	if m.NrfjprogVer != "" {
		meta["nrfjprog Version"] = m.NrfjprogVer
	}
	if m.NrfutilVer != "" {
		meta["nrfutil Version"] = m.NrfutilVer
	}
	for pkg, ver := range m.PyPackages {
		meta["pip:"+pkg] = ver
	}
	if len(instruments) > 0 {
		var parts []string
		for _, inst := range instruments {
			label := inst.Role + ":" + inst.Name
			if inst.Version != "" {
				label += " v" + inst.Version
			}
			if inst.Address != "" {
				label += " [" + inst.Address + "]"
			}
			parts = append(parts, label)
		}
		meta["Instruments"] = strings.Join(parts, " | ")
	}
	return meta
}

func MergeMeta(base, extra map[string]string) map[string]string {
	if base == nil && extra == nil {
		return nil
	}
	out := map[string]string{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func BuildSubunits(hwIDs HardwareIDs) []Subunit {
	p := GetProduct()
	chipFamily := hwIDs.ChipFamily
	if chipFamily == "" {
		chipFamily = "SoC"
	}
	return []Subunit{{
		Type:       chipFamily,
		PartNumber: p.PartNumber,
		Serial:     hwIDs.Serial,
		Revision:   hwIDs.BoardRev,
	}}
}

func BuildFirmwareHashes() map[string]string {
	hashes := map[string]string{}
	if AppHash != "" {
		hashes["APP (merged.hex)"] = AppHash
	}
	if NetHash != "" {
		hashes["NET (merged_CPUNET.hex)"] = NetHash
	}
	if len(hashes) == 0 {
		return nil
	}
	return hashes
}

type HardwareIDs struct {
	ChipUID     string            `json:"chip_uid,omitempty"`
	Serial      string            `json:"serial,omitempty"`
	BoardRev    string            `json:"board_rev,omitempty"`
	ChipFamily  string            `json:"chip_family,omitempty"`
	ChipVariant string            `json:"chip_variant,omitempty"`
	ChipPackage string            `json:"chip_package,omitempty"`
	FlashKB     int               `json:"flash_kb,omitempty"`
	RAMKB       int               `json:"ram_kb,omitempty"`
	BTAddr      string            `json:"bt_addr,omitempty"`
	Extra       map[string]string `json:"extra,omitempty"`
}

type Subunit struct {
	Type       string `json:"type"`
	PartNumber string `json:"part_number"`
	Serial     string `json:"serial,omitempty"`
	Revision   string `json:"revision,omitempty"`
}

type Gate struct {
	Verdict string `json:"verdict"`
}

type DeviceIdentity struct {
	ChipUID string
	Serial  string
	Source  string // "cache", "platform", "pipeline", "efuse"
}

type RunManifest struct {
	RunID          string            `json:"run_id"`
	Timestamp      string            `json:"timestamp"`
	ProgramID      string            `json:"program_id"`
	Stage          string            `json:"stage"`
	Purpose        string            `json:"purpose"`
	DeviceID       string            `json:"device_id"`
	SerialNumber   string            `json:"serial_number,omitempty"`
	BoardRevision  string            `json:"board_revision,omitempty"`
	HWIDs          HardwareIDs       `json:"hardware_ids,omitempty"`
	Board          string            `json:"board"`
	Firmware       string            `json:"firmware"`
	FWHash         string            `json:"fw_hash,omitempty"`
	Host           string            `json:"host"`
	Operator       string            `json:"operator"`
	Location       string            `json:"location"`
	Machine        MachineInfo       `json:"machine"`
	Instruments    []InstrumentInfo  `json:"instruments,omitempty"`
	PartNumber     string            `json:"part_number"`
	ProductName    string            `json:"product_name"`
	ReleaseVersion string            `json:"release_version,omitempty"`
	ProgramVer     string            `json:"program_version"`
	StationVer     string            `json:"station_version"`
	Overall        string            `json:"overall"`
	ErrorDetail    string            `json:"error_detail,omitempty"`
	Passed         int               `json:"passed"`
	Failed         int               `json:"failed"`
	Skipped        int               `json:"skipped"`
	Total          int               `json:"total"`
	ElapsedS       float64           `json:"elapsed_s"`
	Gates          map[string]Gate   `json:"gates"`
	ResultsFile    string            `json:"results_file,omitempty"`
	LogFile        string            `json:"log_file,omitempty"`
	FirmwareHashes map[string]string `json:"firmware_hashes,omitempty"`
	Subunits       []Subunit         `json:"subunits,omitempty"`
	Meta           map[string]string `json:"meta,omitempty"`
	StationID      string            `json:"station_id,omitempty"`
}
