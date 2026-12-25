// Package iss implements the public, anonymous MOEX ISS interface.
package iss

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

// Public Russian Trusted Root CA. Only used for this HTTPS client.
//
//go:embed root.pem
var root []byte

const endpoint = "https://iss.moex.com/iss/"
const maxBody = 64 << 20

type Client struct {
	http     *http.Client
	gate     sync.Mutex
	interval time.Duration
	next     time.Time
}

func New() (*Client, error) {
	pool, err := x509.SystemCertPool()
	if err != nil {
		return nil, err
	}
	if !pool.AppendCertsFromPEM(root) {
		return nil, fmt.Errorf("не удалось прочитать сертификат НУЦ")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	hc := &http.Client{Timeout: 25 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Client{http: hc, interval: 200 * time.Millisecond}, nil
}

type table struct {
	Columns []string
	Data    [][]json.RawMessage
}
type row map[string]json.RawMessage

func (t table) rows() (out []row, err error) {
	if len(t.Columns) == 0 || t.Data == nil {
		return nil, fmt.Errorf("нет columns/data в ответе ISS")
	}
	for _, d := range t.Data {
		if len(d) != len(t.Columns) {
			return nil, fmt.Errorf("неполная строка ISS")
		}
		r := row{}
		for i, key := range t.Columns {
			key = strings.ToUpper(key)
			if _, exists := r[key]; exists {
				return nil, fmt.Errorf("повтор столбца %s", key)
			}
			r[key] = d[i]
		}
		out = append(out, r)
	}
	return
}
func (r row) str(k string) string { var s string; _ = json.Unmarshal(r[k], &s); return s }
func (r row) scaled(k string, scale int64) (*int64, error) {
	v, ok := r[k]
	if !ok {
		return nil, fmt.Errorf("отсутствует поле %s", k)
	}
	if string(v) == "null" {
		return nil, nil
	}
	s := string(v)
	if len(s) > 24 || strings.ContainsAny(s, "eE/") {
		return nil, fmt.Errorf("неожиданный формат %s", k)
	}
	x, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil, fmt.Errorf("не число в %s", k)
	}
	x.Mul(x, big.NewRat(scale, 1))
	if !x.IsInt() || !x.Num().IsInt64() {
		return nil, fmt.Errorf("неподдерживаемая точность %s", k)
	}
	n := x.Num().Int64()
	return &n, nil
}

// waitStart spaces request starts without adding network and parsing time
// to the interval. The gate is shared by every worker using this client.
func (c *Client) waitStart(ctx context.Context) error {
	for ctx.Err() == nil {
		c.gate.Lock()
		delay := time.Until(c.next)
		if delay <= 0 {
			c.next = time.Now().Add(c.interval)
			c.gate.Unlock()
			return ctx.Err()
		}
		c.gate.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
	return ctx.Err()
}

func (c *Client) get(ctx context.Context, path string, q url.Values) (map[string]table, error) {
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Second << (attempt - 1)):
			}
		}
		if err := c.waitStart(ctx); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, "GET", endpoint+path+"?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "MOEXRisks/0.6.0")
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		resp.Body.Close()
		if resp.StatusCode >= 500 && attempt < 2 {
			continue
		}
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("MOEX ISS · HTTP %d", resp.StatusCode)
		}
		// HTTP 200 / X-MicexPassport-Marker: denied can be valid delayed data.
		if err != nil || len(body) > maxBody {
			return nil, fmt.Errorf("ответ ISS прерван или слишком велик")
		}
		var obj map[string]table
		if json.Unmarshal(body, &obj) != nil {
			return nil, fmt.Errorf("некорректный JSON от ISS")
		}
		return obj, nil
	}
	return nil, fmt.Errorf("ISS временно недоступен")
}
func (c *Client) pages(ctx context.Context, path, block string, q url.Values) ([]row, error) {
	q.Set("iss.meta", "off")
	var result []row
	total := -1
	for page := 0; page < 100; page++ {
		q.Set("start", strconv.Itoa(len(result)))
		obj, err := c.get(ctx, path, q)
		if err != nil {
			return nil, err
		}
		rows, err := obj[block].rows()
		if err != nil {
			return nil, err
		}
		cursor, err := obj[block+".cursor"].rows()
		if err != nil || len(cursor) != 1 {
			return nil, fmt.Errorf("%s: нет корректного курсора ISS", block)
		}
		ix, err1 := strconv.Atoi(string(cursor[0]["INDEX"]))
		size, err2 := strconv.Atoi(string(cursor[0]["TOTAL"]))
		if err1 != nil || err2 != nil || ix != len(result) || size < ix+len(rows) || total >= 0 && size != total {
			return nil, fmt.Errorf("%s: несогласованная нумерация страниц", block)
		}
		total = size
		result = append(result, rows...)
		if len(result) == total {
			return result, nil
		}
		if len(rows) == 0 {
			break
		}
	}
	return nil, fmt.Errorf("%s: неполный ответ ISS", block)
}

func (c *Client) History(ctx context.Context, code, from, to string) ([]market.Bar, error) {
	if market.Assets[code] == "" || !market.Date(from) || !market.Date(to) || from > to {
		return nil, fmt.Errorf("некорректный код или период")
	}
	rr, err := c.pages(ctx, "history/engines/futures/markets/forts/securities/"+code+".json", "history", url.Values{"from": {from}, "till": {to}})
	if err != nil {
		return nil, err
	}
	return bars(rr, code, from, to)
}

// DecodeSeed reads only the named history block in a local ISS-shaped fixture.
func DecodeSeed(raw []byte, code string) ([]market.Bar, error) {
	var obj map[string]table
	if len(raw) > maxBody || market.Assets[code] == "" || json.Unmarshal(raw, &obj) != nil {
		return nil, fmt.Errorf("ошибка формата локальной истории")
	}
	rows, err := obj["history"].rows()
	if err != nil {
		return nil, err
	}
	return bars(rows, code, market.First, "2099-12-31")
}
func bars(rows []row, code, from, to string) ([]market.Bar, error) {
	seen := map[string]bool{}
	var out []market.Bar
	for _, r := range rows {
		if r.str("BOARDID") != "RFUD" {
			continue
		}
		d := r.str("TRADEDATE")
		if !market.Date(d) || d < from || d > to || seen[d] || r.str("SECID") != code || r.str("ASSETCODE") != market.Assets[code] {
			return nil, fmt.Errorf("неверная серия или повтор даты %s %s", code, d)
		}
		seen[d] = true
		p, err := r.scaled("SETTLEPRICE", 100000)
		if err != nil {
			return nil, err
		}
		f, err := r.scaled("SWAPRATE", 100000)
		if err != nil {
			return nil, err
		}
		if p != nil && (*p <= 0 || *p > 100000000) || f != nil && (*f < -100000000 || *f > 100000000) {
			return nil, fmt.Errorf("аномальная цена или фандинг %s %s", code, d)
		}
		out = append(out, market.Bar{Date: d, Code: code, Price: p, Funding: f})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("нет строк RFUD для %s", code)
	}
	return out, nil
}

// ErrNoRates distinguishes a valid empty response from a failed request.
var ErrNoRates = errors.New("нет ставок ISS")

func (c *Client) Rates(ctx context.Context, date string) ([]market.Rate, error) {
	if !market.Date(date) || date < market.First {
		return nil, fmt.Errorf("дата вне периода модели")
	}
	block, columns := "rclimits", "tradedate,assetcode,level,mr1,updatetime"
	if date < market.CategoryStart {
		block, columns = "limits", "tradedate,assetcode,mr1,updatetime"
	}
	// A single paged response covers all ASSETCODEs, including contracts not
	// selected yet. Keep the cursor and omit the unused text and higher tiers.
	rr, err := c.pages(ctx, "rms/engines/futures/objects/"+block+".json", block, url.Values{
		"date": {date}, "iss.only": {block + "," + block + ".cursor"}, block + ".columns": {columns},
	})
	if err != nil {
		return nil, err
	}
	return parseRates(rr, date, block)
}

func parseRates(rr []row, date, block string) ([]market.Rate, error) {
	out := make([]market.Rate, 0, len(rr))
	seen := make(map[[3]string]bool, len(rr))
	missing := map[[2]string]bool{}
	damaged := false
	for _, r := range rr {
		// Incorrect dates, duplicated rows and broken schemas can indicate a
		// pagination error. They must never set the daily coverage marker.
		if r.str("TRADEDATE") != date {
			return nil, fmt.Errorf("ISS вернул ставки за другую дату")
		}
		if r["MR1"] == nil || r["ASSETCODE"] == nil || r["UPDATETIME"] == nil ||
			(block == "limits") != (r["LEVEL"] == nil) {
			return nil, fmt.Errorf("неполный или неожиданный набор полей %s", block)
		}
		a, l, ts := r.str("ASSETCODE"), r.str("LEVEL"), r.str("UPDATETIME")
		if block == "limits" {
			l = market.BaseLevel
		}
		if strings.TrimSpace(a) == "" || block != "limits" && !market.Category(l) {
			damaged = true
			continue
		}
		key := [3]string{a, l, ts}
		if seen[key] {
			return nil, fmt.Errorf("повтор ставки %s %s за %s", a, l, date)
		}
		seen[key] = true
		ppm, scaleErr := r.scaled("MR1", 1000000)
		_, stampErr := time.Parse(time.DateTime, ts)
		invalid := stampErr != nil || scaleErr != nil || ppm != nil && (*ppm <= 0 || *ppm > 5000000)
		if invalid || ppm == nil {
			// Quarantine this pair instead of falling back to an earlier
			// update or discarding other assets from the same response.
			damaged = damaged || invalid
			if stampErr != nil || ts <= date+" 23:59:59" {
				missing[[2]string{a, l}] = true
			}
			continue
		}
		out = append(out, market.Rate{Date: date, Asset: a, Level: l, Stamp: ts, PPM: *ppm})
	}
	if len(missing) > 0 {
		out = slices.DeleteFunc(out, func(r market.Rate) bool { return missing[[2]string{r.Asset, r.Level}] })
	}
	if len(out) == 0 {
		if damaged {
			return nil, fmt.Errorf("повреждены ставки ISS за %s", date)
		}
		return nil, fmt.Errorf("%w за %s", ErrNoRates, date)
	}
	return out, nil
}

// Quote reads the last actual trade and its timestamp. Never infer it from
// the previous settlement or system clock.
func (c *Client) Quote(ctx context.Context, code string) (market.Quote, error) {
	var q market.Quote
	if market.Assets[code] == "" {
		return q, fmt.Errorf("неизвестный фьючерс")
	}
	obj, err := c.get(ctx, "engines/futures/markets/forts/securities/"+code+".json", url.Values{"iss.meta": {"off"}})
	if err != nil {
		return q, err
	}
	rr, err := obj["marketdata"].rows()
	if err != nil {
		return q, err
	}
	for _, r := range rr {
		if r.str("BOARDID") != "RFUD" || r.str("SECID") != code {
			continue
		}
		last, e := r.scaled("LAST", 100000)
		date, stamp, trade := r.str("TRADEDATE"), r.str("SYSTIME"), r.str("TIME")
		_, se := time.Parse(time.DateTime, stamp)
		_, te := time.Parse(time.TimeOnly, trade)
		if q.Code != "" || e != nil || last == nil || *last <= 0 || *last > 100000000 || !market.Date(date) || se != nil || te != nil {
			return market.Quote{}, fmt.Errorf("%s · нет однозначной цены LAST с отметкой времени", code)
		}
		q = market.Quote{Code: code, Date: date, Stamp: stamp, TradeTime: trade, Price: *last}
	}
	if q.Code == "" {
		return q, fmt.Errorf("нет котировки RFUD для %s", code)
	}
	return q, nil
}
