package iss

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

// URL paths can only be chosen here. No user-provided host or query fragments.
var routes = map[string]string{
	"forts": "futures/markets/forts",
}
var safeCode = regexp.MustCompile("^[A-Za-z0-9._@+-]{1,100}$")

func validCode(s string) bool { return safeCode.MatchString(s) && s != "." && s != ".." }

func num(r row, k string) *float64 {
	v, err := strconv.ParseFloat(string(r[k]), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}
func first(r row, names ...string) string {
	for _, n := range names {
		if v := r.str(n); v != "" {
			return v
		}
	}
	return ""
}
func sessionDate(s string) string {
	if len(s) >= 10 && market.Date(s[:10]) {
		return s[:10]
	}
	return ""
}
func toListing(segment string, s, m row) market.Instrument {
	code, board := s.str("SECID"), s.str("BOARDID")
	l := market.Instrument{Key: segment + "/" + board + "/" + code, Segment: segment, Board: board, Code: code, Name: first(s, "SHORTNAME", "SECNAME", "SECID"),
		Asset: s.str("ASSETCODE"), FirstDay: sessionDate(s.str("FRSTTRADE")), Kind: s.str("SECTYPE"), Expiry: sessionDate(first(s, "LASTTRADEDATE", "MATDATE")),
		Title: s.str("SECNAME"), Step: num(s, "MINSTEP"), Tick: num(s, "STEPPRICE"), Lot: num(s, "LOTVOLUME"),
		Margin: num(s, "INITIALMARGIN"), IMTime: s.str("IMTIME"), Interest: num(m, "OPENPOSITION"),
		Volume: num(m, "VOLTODAY"), Funding: num(m, "SWAPRATE"), Stamp: m.str("SYSTIME")}
	l.Settlement = num(m, "SETTLEPRICE")
	if l.Settlement != nil && *l.Settlement == 0 {
		l.Settlement = nil
	}
	l.Date = sessionDate(m.str("TRADEDATE"))
	if l.Date == "" {
		l.Date = sessionDate(l.Stamp)
	}
	if l.Date != "" {
		if p := num(m, "LAST"); p != nil {
			l.Price = p
			l.Basis = "LAST"
			l.Clock = m.str("TIME")

			if v := num(s, "PREVPRICE"); v != nil && *v > 0 {
				pct := (*p / *v - 1) * 100
				l.Change = &pct
			} else {
				l.Change = nil
			}
		} else if p := num(m, "SETTLEPRICE"); p != nil && *p != 0 {
			l.Price = p
			l.Basis = "SETTLEPRICE"
			l.Clock = m.str("UPDATETIME")
			l.Change = num(m, "SETTLETOPREVSETTLEPRC")
		}
	}
	return l
}

// Some ISS methods return a complete table with no cursor. If a cursor is
// present, each table owns its own offset, total and pagination order.
func (c *Client) fullScreenTable(ctx context.Context, path, block string, q url.Values, firstPage map[string]table) ([]row, error) {
	obj := firstPage
	total := -1
	var all []row
	for page := 0; page < 200; page++ {
		rows, err := obj[block].rows()
		if err != nil || len(rows) == 0 {
			return nil, fmt.Errorf("ISS не вернула данные %s", block)
		}
		cursor, ok := obj[block+".cursor"]
		if !ok {
			if page == 0 {
				return rows, nil
			}
			return nil, fmt.Errorf("прервана выгрузка %s", block)
		}
		info, e := cursor.rows()
		if e != nil || len(info) != 1 {
			return nil, fmt.Errorf("повреждён курсор %s", block)
		}
		ix, e := strconv.Atoi(string(info[0]["INDEX"]))
		size, f := strconv.Atoi(string(info[0]["TOTAL"]))
		if e != nil || f != nil || ix != len(all) || size < ix+len(rows) || total >= 0 && size != total {
			return nil, fmt.Errorf("неполная страница %s", block)
		}
		total = size
		all = append(all, rows...)
		if len(all) == total {
			return all, nil
		}
		next := url.Values{"iss.meta": {"off"}, "iss.only": {block + "," + block + ".cursor"}, block + ".columns": {q.Get(block + ".columns")}, "start": {strconv.Itoa(len(all))}}
		obj, err = c.get(ctx, path, next)
		if err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("превышено число страниц %s", block)
}

func (c *Client) Screen(ctx context.Context, segment string) (market.Snapshot, error) {
	var z market.Snapshot
	route, ok := routes[segment]
	if !ok {
		return z, errors.New("неизвестный раздел ISS")
	}
	q := url.Values{"iss.meta": {"off"}, "iss.only": {"securities,marketdata,securities.cursor,marketdata.cursor"},
		"securities.columns": {"SECID,BOARDID,SHORTNAME,SECNAME,ASSETCODE,SECTYPE,FRSTTRADE,LASTTRADEDATE,MINSTEP,STEPPRICE,LOTVOLUME,INITIALMARGIN,IMTIME,PREVPRICE"},
		"marketdata.columns": {"SECID,BOARDID,TRADEDATE,SYSTIME,TIME,UPDATETIME,LAST,SETTLEPRICE,SETTLETOPREVSETTLEPRC,VOLTODAY,OPENPOSITION,SWAPRATE"}}
	path := "engines/" + route + "/securities.json"
	q.Set("start", "0")
	firstPage, err := c.get(ctx, path, q)
	if err != nil {
		return z, err
	}
	sec, err := c.fullScreenTable(ctx, path, "securities", q, firstPage)
	if err != nil {
		return z, err
	}
	ticks, err := c.fullScreenTable(ctx, path, "marketdata", q, firstPage)
	if err != nil {
		return z, err
	}
	md := map[string]row{}
	for _, t := range ticks {
		if t.str("BOARDID") != "RFUD" {
			continue
		}
		code := t.str("SECID")
		if code == "" || md[code] != nil {
			return z, errors.New("нет кода или повтор кода RFUD в marketdata")
		}
		md[code] = t
	}
	seen := map[string]bool{}
	listings := make([]market.Instrument, 0, len(sec))
	day := ""
	for _, s := range sec {
		if s.str("BOARDID") != "RFUD" {
			continue
		}
		code := s.str("SECID")
		if code == "" || seen[code] {
			return z, errors.New("нет кода или повтор кода RFUD в securities")
		}
		seen[code] = true
		l := toListing(segment, s, md[code])
		day = max(day, l.Date)
		listings = append(listings, l)
	}
	if len(listings) == 0 || day == "" {
		return z, errors.New("нет инструментов RFUD с датой торгов")
	}
	return market.Snapshot{Segment: segment, Day: day, Received: time.Now().UTC().Format(time.RFC3339), Items: listings}, nil
}

// The optional offline seed contains only unmodified rows of the ISS history block.
func Archive(data []byte) (market.Snapshot, error) {
	var obj map[string]table
	z := market.Snapshot{Segment: "forts", Archive: true}
	if len(data) > 16<<20 || json.Unmarshal(data, &obj) != nil {
		return z, errors.New("неверный файл начального снимка")
	}
	rr, err := obj["history"].rows()
	if err != nil || len(rr) == 0 {
		return z, errors.New("пустой файл снимка")
	}
	seen := map[string]bool{}
	for _, r := range rr {
		d := r.str("TRADEDATE")
		if !market.Date(d) || z.Day != "" && d != z.Day || r.str("BOARDID") != "RFUD" || r.str("SECID") == "" {
			return z, errors.New("неверный режим или дата снимка")
		}
		z.Day = d
		l := toListing("forts", r, r)
		if seen[l.Key] {
			return z, errors.New("повтор кода RFUD")
		}
		seen[l.Key] = true
		l.Volume = num(r, "VOLUME")
		z.Items = append(z.Items, l)
	}
	return z, nil
}

func (c *Client) Series(ctx context.Context, l market.Instrument, from, to string) ([]market.Observation, error) {
	path, ok := routes[l.Segment]
	if !ok || !validCode(l.Code) || !validCode(l.Board) || !market.Date(from) || !market.Date(to) || from > to {
		return nil, errors.New("недопустимые параметры истории")
	}
	rr, err := c.pages(ctx, "history/engines/"+path+"/securities/"+l.Code+".json", "history", url.Values{"from": {from}, "till": {to}})
	if err != nil {
		return nil, err
	}
	out := []market.Observation{}
	last := ""
	for _, r := range rr {
		if r.str("BOARDID") != l.Board {
			continue
		}
		d := r.str("TRADEDATE")
		if (l.Asset != "" && r.str("ASSETCODE") != l.Asset) || r.str("SECID") != l.Code || !market.Date(d) || d < from || d > to || d <= last {
			return nil, fmt.Errorf("несогласованная история %s", l.Code)
		}
		last = d
		p := num(r, "SETTLEPRICE")
		if p != nil && *p == 0 {
			p = nil
		}
		out = append(out, market.Observation{Day: d, OpenValue: num(r, "OPENPOSITIONVALUE"), DailyStep: num(r, "MINSTEP"), DailyTick: num(r, "STEPPRICE"), DailyLot: num(r, "LOTVOLUME"), Price: p, Volume: num(r, "VOLUME"), Interest: num(r, "OPENPOSITION"), Funding: num(r, "SWAPRATE")})
	}
	if len(out) == 0 {
		return nil, errors.New("в ISS нет истории за период")
	}
	return out, nil
}
