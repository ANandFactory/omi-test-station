package station

type ProductConfig struct {
	Name       string // e.g. "Omi CV1 Wearable" — used in manifests and reports
	PartNumber string // e.g. "OMI-CV1-NRF5340" — used in manifests
	ShortName  string // e.g. "Omi CV1" — used in usage text
}

var product ProductConfig

func SetProduct(p ProductConfig) { product = p }
func GetProduct() ProductConfig  { return product }

func productShortName() string {
	if product.ShortName != "" {
		return product.ShortName
	}
	if product.Name != "" {
		return product.Name
	}
	return "Test Station"
}
