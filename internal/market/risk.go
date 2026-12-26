package market

import (
	"math"
	"strings"
	"time"
)

// RiskLevel is a row of rclimits, kept separate from the daily MR1 engine.
// Fractions and concentration limits have their native ISS units.
// A nil value is explicitly unavailable, never an implicit zero.
type RiskLevel struct {
	Date, Asset, Level, Stamp string
	MR1, MR2, MR3, LK1, LK2   *float64
}

func (r RiskLevel) Valid() bool {
	if !Date(r.Date) || !Category(r.Level) || strings.TrimSpace(r.Asset) == "" {
		return false
	}
	if _, err := time.Parse(time.DateTime, r.Stamp); err != nil {
		return false
	}
	for _, x := range []*float64{r.MR1, r.MR2, r.MR3} {
		if x != nil && !(*x > 0 && *x <= 5) {
			return false
		}
	}
	for _, x := range []*float64{r.LK1, r.LK2} {
		if x != nil && !(*x >= 0 && *x <= 1<<53-1) {
			return false
		}
	}
	return true
}

type RiskValues struct {
	Margin, MR1, MR2, MR3, LK1, LK2 *float64
}

// Stamp is the Moscow IMTIME or UPDATETIME. Observed is the local capture
// instant in RFC3339. It is not the effective date of a regulatory decision.
type RiskEvent struct {
	ID                                                              int64
	Kind, Code, Asset, Expiry, Level, Date, Stamp, Observed, Reason string
	FirstObserved                                                   string // Time first seen at this value, even in the latest view.
	Current                                                         RiskValues
	Previous                                                        *RiskValues
}

type RiskFilter struct {
	Kind, Search, Level string
	Codes, Assets       []string
	ChangesOnly, Latest bool
	After, Before       int64
	Limit               int
}

// Ignore placeholders and non-finite values in the securities block.
func AvailableMargin(value *float64) bool {
	return value != nil && *value > 0 && !math.IsInf(*value, 0)
}
