// Package market defines units at the ISS / model boundary.
package market

import "time"

const First = "2022-12-05"
const CategoryStart = "2025-04-01"
const FullHistory = "FULL" // selection in the model
const BaseLevel = "BASE"   // synthetic label for a limits row with no LEVEL

func Category(level string) bool {
	return level == "H" || level == "E" || level == "M" || level == "L"
}

// RateLevel resolves the source for each observation, even inside a trade.
func RateLevel(mode, day string) string {
	if mode == FullHistory {
		if day < CategoryStart {
			return BaseLevel
		}
		return "H"
	}
	if Category(mode) && day >= CategoryStart {
		return mode
	}
	return ""
}

var Codes = []string{"USDRUBF", "EURRUBF", "CNYRUBF"}
var Assets = map[string]string{"USDRUBF": "USDRUBTOM", "EURRUBF": "EURRUBTOM", "CNYRUBF": "CNYRUBTOM"}

func Date(s string) bool { _, err := time.Parse(time.DateOnly, s); return err == nil }

// Bar uses kopecks per contract, independent of the quoted units. SWAPRATE > 0 costs the long.
// Nil means missing, including when a session exists but a field is null.
type Bar struct {
	Date, Code     string
	Price, Funding *int64
}

// Rate retains every observed update, not just the last row in an ISS response.
type Rate struct {
	Date, Asset, Level, Stamp string
	PPM                       int64
}

func (r Rate) Usable() bool {
	return r.PPM > 0 && r.PPM <= 5_000_000 && r.Stamp != "" && r.Stamp <= r.Date+" 23:59:59" &&
		(r.Date < CategoryStart && r.Level == BaseLevel || r.Date >= CategoryStart && Category(r.Level))
}

// Spec is a validated RFUD pricing scenario. Scale is kopecks per quoted point.
type Spec struct {
	Code, Asset, Expiry, FirstDay string
	Scale                         float64
	Perpetual                     bool
	FundingScale                  float64
	SourceDay, Note               string
	SuggestedPPM                  int64
}
type Data struct {
	Calendar    []string // independently confirmed RFUD dates
	Specs       map[string]Spec
	Moves       map[string]map[string]int64
	Factors     map[string]map[string]float64
	Adjustments map[string]map[string]int64
	Bars        []Bar
	Rates       []Rate
}

// Quote is indicative only. Never write intraday observations into daily bars.
type Quote struct {
	Code, Date, TradeTime, Stamp string
	Scale                        float64
	Price, PPM                   int64
}
