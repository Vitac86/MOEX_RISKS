package main

import (
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

type dividendMock struct {
	deskMock
	values map[string]float64
	err    error
}

func (m dividendMock) Dividends(_ context.Context, _, from, to string) (map[string]float64, error) {
	if m.values == nil {
		return nil, m.err
	}
	out := make(map[string]float64)
	for date, value := range m.values {
		if date >= from && date <= to {
			out[date] = value
		}
	}
	return out, m.err
}

func dividendHistory(days ...string) dailySeries {
	h := dailySeries{}
	for _, d := range days {
		h.Rows = append(h.Rows, market.Observation{Day: d})
	}
	return h
}

func TestDividendRegistryOutsideRFUD(t *testing.T) {
	for _, code := range []string{"SBERF", "GAZPF"} {
		t.Run(code, func(t *testing.T) {
			h := dividendHistory("2025-06-05", "2025-06-06", "2025-06-09", "2025-06-10", "2025-06-11")
			h.Dividends = map[string]float64{"2025-06-05": 0, "2025-06-06": 0, "2025-06-09": 0}
			a := &App{source: dividendMock{values: map[string]float64{"2025-06-08": 2.5, "2025-06-11": 1.75}}}
			err := a.loadDividends(t.Context(), market.Spec{Code: code}, &h)
			want := map[string]float64{"2025-06-05": 0, "2025-06-10": 0, "2025-06-11": 1.75}
			if err == nil || !maps.Equal(h.Dividends, want) {
				t.Fatalf("unexpected registry treatment: %v, %v", h.Dividends, err)
			}
		})
	}
}

func TestDividendRegistryAfterLastSession(t *testing.T) {
	h := dividendHistory("2025-06-05", "2025-06-06")
	h.Checked = "2025-06-08"
	a := &App{source: dividendMock{values: map[string]float64{"2025-06-08": 2.5}}}
	err := a.loadDividends(t.Context(), market.Spec{Code: "SBERF"}, &h)
	if err == nil || !maps.Equal(h.Dividends, map[string]float64{"2025-06-05": 0}) {
		t.Fatalf("registry after last session: %v, %v", h.Dividends, err)
	}
}

func TestDividendPublishedDates(t *testing.T) {
	for _, tc := range []struct {
		name, code  string
		input, want map[string]float64
		warning     bool
	}{
		{"no stock events", "GAZPF", map[string]float64{}, map[string]float64{"2025-06-06": 0, "2025-06-09": 0}, false},
		{"stock registry", "SBERF", map[string]float64{"2025-06-09": 3.45}, map[string]float64{"2025-06-06": 0, "2025-06-09": 3.45}, false},
		{"valid index zero", "IMOEXF", map[string]float64{"2025-06-06": 0, "2025-06-09": 3.45}, map[string]float64{"2025-06-06": 0, "2025-06-09": 3.45}, false},
		{"index date missing", "IMOEXF", map[string]float64{"2025-06-06": 0, "2025-06-08": 0}, map[string]float64{"2025-06-06": 0}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := dividendHistory("2025-06-06", "2025-06-09")
			a := &App{source: dividendMock{values: tc.input}}
			err := a.loadDividends(t.Context(), market.Spec{Code: tc.code}, &h)
			if (err != nil) != tc.warning || !maps.Equal(h.Dividends, tc.want) {
				t.Fatalf("got %v, %v", h.Dividends, err)
			}
		})
	}
}

func TestDividendKeepCacheOnFailure(t *testing.T) {
	for _, source := range []dividendMock{{err: errors.New("offline")}, {}, {values: map[string]float64{}}} {
		h := dividendHistory("2025-06-06", "2025-06-09")
		h.Dividends = map[string]float64{"2025-06-06": 2.55}
		a := &App{source: source}
		if err := a.loadDividends(t.Context(), market.Spec{Code: "SBERF"}, &h); err == nil || !maps.Equal(h.Dividends, map[string]float64{"2025-06-06": 2.55}) {
			t.Fatalf("cache changed: %v, %v", h.Dividends, err)
		}
	}
}
