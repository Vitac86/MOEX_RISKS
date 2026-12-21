package iss

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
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
