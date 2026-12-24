// Package carbon turns electricity into CO2 with yearly national averages.
//
// The values are LIFECYCLE emissions of electricity generation, in grams of
// CO2-equivalent per kWh generated: all greenhouse gases, including upstream,
// supply chain and manufacturing stages. They are not direct (combustion only)
// emissions, and they do not account for imports, grid losses or a customer's
// own power contracts.
//
// Dataset: Ember, "Yearly Electricity Data" and "Yearly Electricity Data
// Europe" (2026), with major processing by Our World in Data:
// https://ourworldindata.org/grapher/carbon-intensity-electricity.csv
// Retrieved 2026-12-24.
//
// Licence: CC BY 4.0 (https://ember-energy.org/creative-commons/). Anything
// that shows these values, customer reports included, must credit Ember and
// Our World in Data.
//
// The year in each Source is the year the average covers, which is the latest
// one in the dataset for that country.
package carbon

import "strings"

// Rate is the average for one country.
type Rate struct {
	GPerKWh float64
	Source  string // publisher and year
}

const (
	ember2024 = "Ember, 2024"
	ember2025 = "Ember, 2025"
)

var rates = map[string]Rate{
	"AE": {467.51, ember2024},
	"AT": {116.91, ember2025},
	"BE": {149.82, ember2025},
	"CA": {190.72, ember2025},
	"CH": {39.22, ember2025},
	"CZ": {401.46, ember2025},
	"DE": {329.65, ember2025},
	"DK": {114.41, ember2025},
	"DZ": {632.94, ember2024},
	"EG": {563.23, ember2025},
	"ES": {153.6, ember2025},
	"FI": {57.47, ember2025},
	"FR": {41.44, ember2025},
	"GB": {217.41, ember2025},
	"GR": {315.09, ember2025},
	"IE": {256.54, ember2025},
	"IN": {670.13, ember2025},
	"IT": {284.78, ember2025},
	"JP": {477.26, ember2025},
	"LU": {123.38, ember2025},
	"MA": {596.4, ember2025},
	"NL": {253.56, ember2025},
	"NO": {28.11, ember2025},
	"PL": {588.6, ember2025},
	"PT": {127.91, ember2025},
	"QA": {581.52, ember2025},
	"RO": {250.75, ember2025},
	"SA": {691.95, ember2024},
	"SE": {35.26, ember2025},
	"SG": {497.09, ember2025},
	"TN": {560.29, ember2025},
	"TR": {474.74, ember2025},
	"US": {384.4, ember2025},
}

// Lookup finds a country by its ISO 3166 two-letter code.
func Lookup(country string) (Rate, bool) {
	r, ok := rates[strings.ToUpper(country)]
	return r, ok
}
