package market

import (
	"math"
	"testing"
)

func ptr(n float64) *float64 { return &n }
func TestModelFamilies(t *testing.T) {
	for _, v := range []struct {
		code                                string
		price, step, tick, lot, scale, fund float64
		perp                                bool
	}{
		{"SiH7", 85400, 1, 1, 1000, 100, 0, false}, {"GZH7", 9300, 1, 1, 100, 100, 0, false}, {"BRF7", 84, .01, 8.3, 10, 83000, 0, false},
		{"IMOEXF", 3100, .5, 5, 10, 1000, 1000, true}, {"BTCUSDF", 70000, 1, .08, 1, 8, 100, true}, {"SBERF", 300, .01, 1, 100, 10000, 10000, true}} {
		l := Instrument{Segment: "forts", Board: "RFUD", Code: v.code, Asset: "A", Expiry: "2027-03-15", Step: &v.step, Tick: &v.tick, Lot: &v.lot, Price: &v.price}
		if v.perp {
			l.Expiry = "2100-01-01"
		}
		s, err := Contract(l)
		if err != nil || s.Perpetual != v.perp || math.Abs(s.Scale-v.scale) > .00001 || s.FundingScale != v.fund {
			t.Fatal(v.code, s, err)
		}
	}
}
func TestVariableTickAndFunding(t *testing.T) {
	s := Spec{Code: "BRF7", Expiry: "2027-03-15", Asset: "BR", Scale: 85000}
	obs := []Observation{{Day: "2026-12-01", Price: ptr(80), Interest: ptr(20), OpenValue: ptr(1280000)}, {Day: "2026-12-02", Price: ptr(80), Interest: ptr(20), OpenValue: ptr(1360000)}, {Day: "2026-12-03", Price: ptr(81), Interest: ptr(20), OpenValue: ptr(1377000)}, {Day: "2026-12-04", Price: ptr(82)}}
	d := Data{}
	d.AppendSeries(s, obs, false)
	if v, ok := d.Moves[s.Code]["2026-12-02"]; !ok || v != 0 || d.Moves[s.Code]["2026-12-03"] != 85000 || *d.Bars[0].Price != 6400000 || *d.Bars[1].Price != 6800000 || d.Bars[3].Price != nil || *d.Bars[2].Funding != 0 {
		t.Fatal(d)
	}
	s.Perpetual = true
	s.FundingScale = 100
	obs[1].Funding = ptr(-1.73465)
	obs[2].Funding = ptr(0)
	d = Data{}
	d.AppendSeries(s, obs, true)
	if d.Bars[0].Funding != nil || *d.Bars[1].Funding != -173 || *d.Bars[2].Funding != 0 || *d.Bars[3].Price != 6970000 {
		t.Fatal(d)
	}
}
func TestNoTechnicalSeries(t *testing.T) {
	for _, c := range []string{"SiH7_CLT", "SiH7-SiM7", "A/b", "NO_SPEC"} {
		s := Instrument{Code: c, Segment: "forts", Board: "RFUD", Expiry: "2028-03-01", Asset: "A", Step: ptr(1), Tick: ptr(1)}
		if c == "NO_SPEC" {
			s.Tick = nil
		}
		if _, err := Contract(s); err == nil {
			t.Fatal(c)
		}
	}
}
