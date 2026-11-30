package station

type ProductConfig struct {
	Name         string // e.g. "Omi CV1 Wearable" — used in manifests and reports
	PartNumber   string // e.g. "OMI-CV1-NRF5340" — used in manifests
	ShortName    string // e.g. "Omi CV1" — used in usage text
	EnvPrefix    string // e.g. "OMI" — Viper env variable prefix (OMI_STATION_ID, etc.)
	ConfigEnvVar string // e.g. "OMI_CONFIG" — env var for config file path override
	ConfigDir    string // e.g. "omi-test-station" — user config dir name under XDG/AppData
}

var product ProductConfig

func SetProduct(p ProductConfig) { product = p }
func GetProduct() ProductConfig  { return product }

func productEnvPrefix() string {
	if product.EnvPrefix != "" {
		return product.EnvPrefix
	}
	return "STATION"
}

func productConfigEnvVar() string {
	if product.ConfigEnvVar != "" {
		return product.ConfigEnvVar
	}
	return "STATION_CONFIG"
}

func productConfigDir() string {
	if product.ConfigDir != "" {
		return product.ConfigDir
	}
	return "test-station"
}

func productShortName() string {
	if product.ShortName != "" {
		return product.ShortName
	}
	if product.Name != "" {
		return product.Name
	}
	return "Test Station"
}
