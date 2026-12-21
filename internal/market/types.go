// Package market defines units at the ISS / model boundary.
package market

import "time"

const First = "2022-12-05"
const CategoryStart = "2025-04-01"

var Codes = []string{"USDRUBF", "EURRUBF", "CNYRUBF"}
var Assets = map[string]string{"USDRUBF": "USDRUBTOM", "EURRUBF": "EURRUBTOM", "CNYRUBF": "CNYRUBTOM"}

func Date(s string) bool { _, err := time.Parse(time.DateOnly, s); return err == nil }

// Bar uses kopecks per 1000-unit contract. SWAPRATE > 0 costs the long.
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

type Data struct {
	Bars  []Bar
	Rates []Rate
}

// Quote is indicative only. Never write intraday observations into daily bars.
type Quote struct {
	Code, Date, TradeTime, Stamp string
	Price, PPM                   int64
}
