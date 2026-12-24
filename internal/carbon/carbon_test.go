package carbon

import (
	"regexp"
	"testing"
)

func TestRates(t *testing.T) {
	source := regexp.MustCompile(`^\S.*, 20\d\d$`)
	for code, r := range rates {
		if r.GPerKWh <= 0 || r.GPerKWh > 1200 {
			t.Errorf("%s: rate %v out of range", code, r.GPerKWh)
		}
		if !source.MatchString(r.Source) {
			t.Errorf("%s: source %q has no publisher and year", code, r.Source)
		}
	}
}

func TestLookup(t *testing.T) {
	upper, ok := Lookup("FR")
	if !ok {
		t.Fatal("FR not found")
	}
	if lower, ok := Lookup("fr"); !ok || lower != upper {
		t.Errorf("fr = %v, %v; want %v", lower, ok, upper)
	}
	for _, code := range []string{"", "ZZ", "FRA", "UK"} {
		if r, ok := Lookup(code); ok {
			t.Errorf("Lookup(%q) = %v, want unknown", code, r)
		}
	}
}
