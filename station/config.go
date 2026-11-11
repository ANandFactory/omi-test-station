package station

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strings"
)

func ValidateStation() error {
	if StationID == "" {
		return fmt.Errorf("this binary was not built with a station ID\n\n" +
			"Build with: make build-fct STATION_ID=FCT-SZ-01 PROGRAM_ID=<uuid> ...")
	}
	if ProgramID == "" {
		return fmt.Errorf("this binary was not built with a program ID\n\n" +
			"Build with: make build-fct PROGRAM_ID=8b2b4615-... STATION_ID=... ...")
	}
	return nil
}

func ApplyConfigFallbacks(cfg *Config) {
	if StationLocation == "" && cfg.Location != "" {
		StationLocation = cfg.Location
	}
	if StationOperator == "" && cfg.Operator != "" {
		StationOperator = cfg.Operator
	}
	if ProductName == "" && cfg.ProductName != "" {
		ProductName = cfg.ProductName
	}
}

type Config struct {
	UART        string
	JLink       string
	Location    string
	Operator    string
	StationName string
	ProductName string
	Speaker     string
}

var (
	sectionRe = regexp.MustCompile(`^\[(\w+)\]$`)
	kvRe      = regexp.MustCompile(`^(\w+)\s*=\s*"([^"]*)"$`)
)

func LoadConfig(path string) *Config {
	cfg := &Config{}
	f, err := os.Open(path)
	if err != nil {
		return cfg
	}
	defer f.Close()

	sections := map[string]map[string]string{}
	section := ""
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if m := sectionRe.FindStringSubmatch(line); m != nil {
			section = m[1]
			if sections[section] == nil {
				sections[section] = map[string]string{}
			}
			continue
		}
		if m := kvRe.FindStringSubmatch(line); m != nil && section != "" {
			sections[section][m[1]] = m[2]
		}
	}

	if d, ok := sections["device"]; ok {
		cfg.UART = d["uart"]
		cfg.JLink = d["jlink"]
	}
	if s, ok := sections["station"]; ok {
		cfg.Location = s["location"]
		cfg.StationName = s["name"]
	}
	if w, ok := sections["wats"]; ok {
		cfg.Operator = w["operator"]
	}
	if p, ok := sections["product"]; ok {
		cfg.ProductName = p["name"]
	}
	if a, ok := sections["acoustic"]; ok {
		cfg.Speaker = a["speaker"]
	}
	return cfg
}
