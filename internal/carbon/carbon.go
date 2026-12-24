// Package carbon turns electricity into CO2 with yearly national averages.
package carbon

// Rate is the average for one country.
type Rate struct {
	GPerKWh float64
	Source  string // publisher and year
}

// Lookup finds a country by its ISO 3166 two-letter code.
func Lookup(country string) (Rate, bool) { panic("todo") }
