package iss

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func fake(payload func(*http.Request) string) *Client {
	return &Client{http: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"X-Micexpassport-Marker": {"denied"}}, Body: io.NopCloser(strings.NewReader(payload(req)))}, nil
	})}}
}

const sample = `{"history":{"columns":["TRADEDATE","SECID","BOARDID","ASSETCODE","SETTLEPRICE","SWAPRATE"],"data":[["2025-05-0%d","USDRUBF","RFUD","USDRUBTOM",81.19000,%s]]},"history.cursor":{"columns":["INDEX","TOTAL","PAGESIZE"],"data":[[%d,2,1]]}}`

func TestHistory(t *testing.T) {
	c := fake(func(r *http.Request) string {
		if r.URL.Host != "iss.moex.com" || r.URL.Scheme != "https" || r.URL.Query().Get("from") != "2025-05-01" || r.Header.Get("Authorization") != "" {
			t.Fatal(r.URL)
		}
		if r.URL.Query().Get("start") == "0" {
			return fmt.Sprintf(sample, 1, "null", 0)
		}
		return fmt.Sprintf(sample, 2, "-0.12345", 1)
	})
	bars, err := c.History(context.Background(), "USDRUBF", "2025-05-01", "2025-05-02")
	if err != nil || len(bars) != 2 || bars[0].Funding != nil || *bars[1].Funding != -12345 || *bars[1].Price != 8119000 {
		t.Fatal(bars, err)
	}
}
func TestBadHistory(t *testing.T) {
	for _, s := range []string{"<html>", "{}", fmt.Sprintf(sample, 1, "0", 0), fmt.Sprintf(sample, 1, "1.123456", 0), fmt.Sprintf(sample, 3, "0", 0)} {
		c := fake(func(*http.Request) string { return s })
		if _, err := c.History(context.Background(), "USDRUBF", "2025-05-01", "2025-05-02"); err == nil {
			t.Fatal("accepted", s)
		}
	}
}
func TestRates(t *testing.T) {
	sampleRates := `{"rclimits":{"columns":["tradedate","assetcode","level","mr1","updatetime"],"data":[["2025-04-04","CNYRUBTOM","H",0.087650,"2025-04-04 11:10:00"],["2025-04-04","CNYRUBTOM","H",0.100000,"2025-04-05 00:01:00"]]},"rclimits.cursor":{"columns":["INDEX","TOTAL","PAGESIZE"],"data":[[0,2,1000]]}}`
	c := fake(func(*http.Request) string { return sampleRates })
	rr, err := c.Rates(context.Background(), "2025-04-04")
	if err != nil || len(rr) != 2 || rr[0].PPM != 87650 || rr[1].PPM != 100000 {
		t.Fatal(rr, err)
	}
	if _, err = c.Rates(context.Background(), "2025-04-05"); err == nil {
		t.Fatal("wrong session accepted")
	}
}
func TestTLS(t *testing.T) {
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	conf := c.http.Transport.(*http.Transport).TLSClientConfig
	if conf.RootCAs == nil || conf.InsecureSkipVerify || c.http.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("TLS / redirect policy")
	}
}

func TestSharedRequestPacing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &Client{interval: 200 * time.Millisecond}
		start := time.Now()
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() {
				for range 2 {
					if err := c.waitStart(t.Context()); err != nil {
						t.Error(err)
					}
					time.Sleep(120 * time.Millisecond)
				}
			})
		}
		wg.Wait()
		if elapsed := time.Since(start); elapsed != 1120*time.Millisecond {
			t.Fatal(elapsed)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := c.waitStart(ctx); err != context.Canceled {
			t.Fatal(err)
		}
	})
}

func TestRateThrottleAndRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls int
		c := &Client{interval: 200 * time.Millisecond, http: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			calls++
			status := 503
			if calls == 2 {
				status = 429
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}}
		start := time.Now()
		_, err := c.Rates(t.Context(), "2025-04-04")
		if err == nil || !strings.Contains(err.Error(), "HTTP 429") || calls != 2 || time.Since(start) != time.Second {
			t.Fatal(err, calls)
		}
	})
}

func TestIndicativeQuote(t *testing.T) {
	raw := `{"marketdata":{"columns":["SECID","BOARDID","TRADEDATE","TIME","SYSTIME","LAST"],"data":[["USDRUBF","RFUD","2025-04-04","12:30:00","2025-04-04 12:31:00",82.123]]}}`
	c := fake(func(*http.Request) string { return raw })
	q, err := c.Quote(t.Context(), "USDRUBF")
	if err != nil || q.Price != 8212300 || q.TradeTime != "12:30:00" {
		t.Fatal(q, err)
	}
	if _, err = c.Quote(t.Context(), "CNYRUBF"); err == nil {
		t.Fatal("mismatched quote")
	}
	raw = strings.Replace(raw, "82.123", "null", 1)
	if _, err = c.Quote(t.Context(), "USDRUBF"); err == nil {
		t.Fatal("null LAST accepted")
	}
}

func TestHistoricalBaseRatePages(t *testing.T) {
	const page = `{"limits":{"columns":["TRADEDATE","ASSETCODE","MR1","UPDATETIME"],"data":[["2025-03-31","USDRUBTOM",0.125000,"2025-03-2%d 16:00:00"]]},"limits.cursor":{"columns":["INDEX","TOTAL","PAGESIZE"],"data":[[%d,2,1]]}}`
	c := fake(func(r *http.Request) string {
		if r.URL.Path != "/iss/rms/engines/futures/objects/limits.json" || r.URL.Query().Get("date") != "2025-03-31" {
			t.Fatal(r.URL)
		}
		if r.URL.Query().Get("start") == "0" {
			return fmt.Sprintf(page, 7, 0)
		}
		return fmt.Sprintf(page, 8, 1)
	})
	rr, err := c.Rates(t.Context(), "2025-03-31")
	if err != nil || len(rr) != 2 || rr[0].PPM != 125000 || rr[1].Level != "BASE" {
		t.Fatal(rr, err)
	}
	for _, bad := range []string{"2025-04-01", "2025-03-31"} {
		c = fake(func(r *http.Request) string {
			index := 0
			if r.URL.Query().Get("start") == "1" {
				index = 1
			}
			return strings.Replace(fmt.Sprintf(page, 7, index), "2025-03-31", bad, 1)
		})
		if _, err := c.Rates(t.Context(), "2025-03-31"); err == nil {
			t.Fatal("wrong day or duplicate accepted")
		}
	}
}

func TestArchiveNullDoesNotStopOtherCurrencies(t *testing.T) {
	const raw = `{"limits":{"columns":["TRADEDATE","ASSETCODE","MR1","UPDATETIME"],"data":[["2024-12-20","USDRUBTOM",0.15,"2024-12-20 11:00:00"],["2024-12-20","USDRUBTOM",null,"2024-12-20 15:00:00"],["2024-12-20","CNYRUBTOM",0.08,"2024-12-19 10:00:00"]]},"limits.cursor":{"columns":["INDEX","TOTAL","PAGESIZE"],"data":[[0,3,1000]]}}`
	c := fake(func(*http.Request) string { return raw })
	r, err := c.Rates(t.Context(), "2024-12-20")
	if err != nil || len(r) != 1 || r[0].Asset != "CNYRUBTOM" || r[0].PPM != 80000 {
		t.Fatal(r, err)
	}
}
