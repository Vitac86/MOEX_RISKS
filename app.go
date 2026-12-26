package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Vitac86/MOEX_RISKS/internal/cache"
	"github.com/Vitac86/MOEX_RISKS/internal/engine"
	"github.com/Vitac86/MOEX_RISKS/internal/iss"
	"github.com/Vitac86/MOEX_RISKS/internal/market"
)

type feed interface {
	History(context.Context, string, string, string) ([]market.Bar, error)
	Rates(context.Context, string) ([]market.Rate, error)
}

type App struct {
	monitor   monitorCore
	seriesMu  sync.Mutex
	backupMu  sync.Mutex
	dir       string
	screen    overviewCache
	db        *cache.DB
	source    feed
	mu        sync.Mutex
	stop      context.CancelFunc
	progress  string
	initError string
	alert     func(int) error
}

type Coverage struct {
	Code, First, Last                   string
	Count, Gaps, FactorGaps, AdjustGaps int
}
type Status struct {
	Quotes           []Coverage
	Rates, BaseRates int
	Until, Warning   string
	MaxLots          int
	MaxCash          int64
}

func yesterday() string {
	return time.Now().In(time.FixedZone("MSK", 3*3600)).AddDate(0, 0, -1).Format(time.DateOnly)
}

func openApp(dir, seed string) (*App, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	db, err := cache.Open(filepath.Join(dir, "risk-v1.sqlite"))
	if err != nil {
		return nil, err
	}
	a := &App{db: db, dir: dir}
	if err := a.restoreDesk(seed); err != nil {
		a.initError = "Каталог · " + err.Error()
	}
	if seed != "" {
		info, err := a.Status()
		if err != nil {
			db.Close()
			return nil, err
		}
		if info.Quotes[0].Count == 0 {
			if s, err := os.Stat(seed); err == nil && s.Size() <= 8<<20 {
				raw, err := os.ReadFile(seed)
				if err == nil {
					var rows []market.Bar
					rows, err = iss.DecodeSeed(raw, "USDRUBF")
					if err == nil {
						err = db.SaveBars("USDRUBF", market.First, yesterday(), rows)
					}
				}
				if err != nil {
					a.initError = "Не загружена локальная история USD. " + err.Error()
				}
			}
		}
	}
	a.source, err = iss.New()
	if err != nil {
		a.initError = "Нет подключения ISS. " + err.Error()
		a.source = nil
	}
	return a, nil
}
func (a *App) Status() (Status, error) {
	data, err := a.db.Read()
	s := Status{Until: yesterday(), Warning: a.initError, MaxLots: engine.MaxLots, MaxCash: engine.MaxCash}
	if err != nil {
		return s, err
	}
	for _, code := range market.Codes {
		info := Coverage{Code: code}
		for _, b := range data.Bars {
			if b.Code != code {
				continue
			}
			if info.Count == 0 {
				info.First = b.Date
			}
			info.Last = b.Date
			info.Count++
			if b.Price == nil || b.Funding == nil {
				info.Gaps++
			}
		}
		s.Quotes = append(s.Quotes, info)
	}
	known, err := a.known()
	if err != nil {
		return s, err
	}
	for code, l := range known {
		sp, e := market.Contract(l)
		if e != nil {
			continue
		}
		h, e := a.series(sp)
		if e != nil {
			return s, e
		}
		row := Coverage{Code: code, Count: len(h.Rows)}
		for _, x := range h.Rows {
			if row.First == "" {
				row.First = x.Day
			}
			row.Last = x.Day
			if x.Price == nil || sp.Perpetual && x.Funding == nil {
				row.Gaps++
			}
			if x.Factor() == 0 {
				row.FactorGaps++
			}
			if sp.Note != "" {
				if _, ok := h.Dividends[x.Day]; !ok {
					row.AdjustGaps++
				}
			}
		}
		s.Quotes = append(s.Quotes, row)
	}
	s.BaseRates, s.Rates, err = a.db.RateCounts()
	if err != nil {
		return s, err
	}
	return s, nil
}

func (a *App) Calculate(c engine.Config, detail string) (engine.Result, error) {
	data, err := a.researchData(c, c.FixedStep)
	if err != nil {
		return engine.Result{}, err
	}
	return engine.Run(data, c, detail)
}

func (a *App) Cancel() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stop != nil {
		a.stop()
	}
}
func (a *App) Progress() string { a.mu.Lock(); defer a.mu.Unlock(); return a.progress }
func (a *App) note(s string)    { a.mu.Lock(); a.progress = s; a.mu.Unlock() }

// Sync publishes a full response per instrument or per rate date. Cancelling
// never invalidates completed batches. Archive loads are resumable.
func (a *App) Sync(kind, from, to string) (string, error) {
	if a.source == nil {
		return "", errors.New(a.initError)
	}
	if from != "" && !market.Date(from) || to != "" && !market.Date(to) || to != "" && from > to {
		return "", errors.New("неверный период")
	}
	a.mu.Lock()
	if a.stop != nil {
		a.mu.Unlock()
		return "", errors.New("обновление уже выполняется")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.stop = cancel
	a.mu.Unlock()
	defer func() { cancel(); a.mu.Lock(); a.stop = nil; a.progress = ""; a.mu.Unlock() }()
	switch kind {
	case "quotes", "reload":
		st, err := a.Status()
		if err != nil {
			return "", err
		}
		var failures []string
		for _, item := range st.Quotes {
			if ctx.Err() != nil {
				return "", errors.New("обновление остановлено")
			}
			a.note("Итоги торгов · " + item.Code)
			since := market.First
			if item.Last != "" && kind != "reload" {
				t, _ := time.Parse(time.DateOnly, item.Last)
				since = max(since, t.AddDate(0, 0, -10).Format(time.DateOnly))
			}
			bars, err := a.source.History(ctx, item.Code, since, st.Until)
			if err == nil {
				err = a.db.SaveBars(item.Code, since, st.Until, bars)
			}
			if ctx.Err() != nil {
				return "", errors.New("обновление остановлено")
			}
			if err != nil {
				failures = append(failures, item.Code+" — "+err.Error())
				if strings.Contains(err.Error(), "HTTP 429") {
					break
				}
			}
		}
		if len(failures) > 0 {
			return "", errors.New(strings.Join(failures, " · "))
		}
		return "История проверена по ISS", nil
	case "rates", "recent", "fullRates":
		if kind != "fullRates" {
			from = max(from, market.CategoryStart)
		}
		if kind == "recent" {
			through, _ := time.Parse(time.DateOnly, yesterday())
			from = max(from, through.AddDate(0, 0, -10).Format(time.DateOnly))
		}
		data, err := a.db.Read()
		if err != nil {
			return "", err
		}
		dates := cache.Needed(data, from, to)
		if len(dates) == 0 {
			return "Нет новых дат ставок в выбранном периоде", nil
		}
		return a.loadRates(ctx, dates)
	default:
		return "", errors.New("неизвестный тип обновления")
	}
}

// Each rate date is independent. The ISS client spaces actual HTTP requests
// across all workers, including cursor pages and retries.
func (a *App) loadRates(parent context.Context, dates []string) (string, error) {
	const workers = 3
	ctx, stop := context.WithCancelCause(parent)
	defer stop(nil)
	pending := make(chan string, len(dates))
	for _, d := range dates {
		pending <- d
	}
	close(pending)
	var wg sync.WaitGroup
	var commit sync.Mutex
	saved, skipped := 0, 0
	a.note(fmt.Sprintf("Ставки · сохранено 0 из %d", len(dates)))
	for range min(workers, len(dates)) {
		wg.Go(func() {
			for d := range pending {
				if ctx.Err() != nil {
					return
				}
				rr, err := a.source.Rates(ctx, d)
				if err != nil && !errors.Is(err, iss.ErrNoRates) {
					stop(fmt.Errorf("ставки за %s · %w", d, err))
					return
				}
				// SQLite has a single writer. Finish any transaction already
				// in progress, then report only durably committed sessions.
				commit.Lock()
				if ctx.Err() != nil {
					commit.Unlock()
					return
				}
				if errors.Is(err, iss.ErrNoRates) {
					skipped++
				}
				if err = a.db.SaveRateDay(d, rr); err != nil {
					stop(fmt.Errorf("ставки за %s · %w", d, err))
					commit.Unlock()
					return
				} else if len(rr) > 0 {
					saved++
				}
				a.note(fmt.Sprintf("Ставки ISS · проверено %d из %d · сохранено %d · %s", saved+skipped, len(dates), saved, d))
				commit.Unlock()
			}
		})
	}
	wg.Wait()
	if cause := context.Cause(ctx); cause != nil {
		if cause == context.Canceled {
			return fmt.Sprintf("Остановлено. Сохранено сессий — %d из %d", saved, len(dates)), nil
		}
		return "", fmt.Errorf("%w. Сохранено сессий — %d из %d", cause, saved, len(dates))
	}
	if skipped > 0 {
		return fmt.Sprintf("Сохранено дат ставок — %d. Без доступных ставок ISS — %d.", saved, skipped), nil
	}
	return fmt.Sprintf("Загружено дат ставок — %d", saved), nil
}

func (a *App) Size(c engine.Config, targetBP int, budget int64) (engine.Sizing, error) {
	d, err := a.researchData(c, c.FixedStep)
	if err != nil {
		return engine.Sizing{}, err
	}
	return engine.Plan(d, c, targetBP, budget)
}

func (a *App) Value(book engine.Book, quotes []market.Quote, shocks []engine.Shock) (engine.Assessment, error) {
	d, err := a.researchData(book.Config, true)
	if err != nil {
		return engine.Assessment{}, err
	}
	if len(book.Open) > 0 {
		for i, x := range book.Open {
			spec := d.Specs[x.Code]
			if !spec.Perpetual && spec.Expiry < today() {
				return engine.Assessment{}, fmt.Errorf("%s · серия истекла. Доступен исторический расчёт", x.Code)
			}
			if len(quotes) > i && quotes[i].Scale > 0 && quotes[i].Scale != spec.Scale {
				return engine.Assessment{}, errors.New("стоимость шага изменилась, повторите оценку")
			}
			if i < len(book.Quoted) && book.Quoted[i] > 0 {
				val := market.Money(&book.Quoted[i], spec.Scale)
				if val == nil {
					return engine.Assessment{}, fmt.Errorf("%s · цена за пределами диапазона", x.Code)
				}
				book.Open[i].Price = *val
			}
		}
	}
	return engine.Assess(d, book, quotes, shocks)
}

type quoteFeed interface {
	Quote(context.Context, string) (market.Quote, error)
}

// Only security codes are sent to ISS. Live rates are isolated from the
// historical database. Never combine legs across trading dates.
func (a *App) Latest(codes []string, level string) ([]market.Quote, error) {
	source, ok := a.source.(quoteFeed)
	if !ok {
		return nil, errors.New("нет подключения ISS")
	}
	universe, err := a.Universe()
	if err != nil {
		return nil, err
	}
	if len(codes) == 0 || len(codes) > len(universe) {
		return nil, errors.New("проверьте инструменты")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var out []market.Quote
	var rr []market.Rate
	seen := map[string]bool{}
	for i, code := range codes {
		sp, err := pickSpec(universe, code)
		if err != nil {
			return nil, err
		}
		if seen[code] {
			return nil, errors.New("неизвестный или повторный код")
		}
		seen[code] = true
		var q market.Quote
		if market.Assets[code] != "" {
			q, err = source.Quote(ctx, code)
		} else {
			var current market.Instrument
			for _, l := range a.Catalogue().Items {
				if l.Code == code {
					current = l
					break
				}
			}
			p := market.Money(current.Price, sp.Scale)
			_, stampErr := time.Parse(time.DateTime, current.Stamp)
			_, clockErr := time.Parse(time.TimeOnly, current.Clock)
			if p == nil || *p <= 0 || current.Basis != "LAST" || stampErr != nil || clockErr != nil || !market.Date(current.Date) {
				return nil, fmt.Errorf("%s · нет LAST с отметкой времени в таблице рынка", code)
			}
			q = market.Quote{Code: code, Date: current.Date, Stamp: current.Stamp, TradeTime: current.Clock, Price: *p, Scale: sp.Scale}
		}
		if err != nil {
			return nil, err
		}
		if i > 0 && out[0].Date != q.Date {
			return nil, errors.New("торговые даты последних сделок различаются")
		}
		if level != "FIX" {
			if i == 0 {
				rr, err = a.source.Rates(ctx, q.Date)
				if err != nil {
					return nil, err
				}
			}
			q.PPM = engine.RateAtAsset(rr, sp.Asset, level, q.Date, q.Stamp)
			if q.PPM == 0 {
				return nil, fmt.Errorf("нет MR1 для %s за %s", code, q.Date)
			}
		}
		out = append(out, q)
	}
	return out, nil
}

// Alert never sends account details or free-form messages to the OS.
func (a *App) Alert(level int) error {
	a.mu.Lock()
	alert := a.alert
	a.mu.Unlock()
	if level < 1 || level > 6 || alert == nil {
		return errors.New("системные уведомления недоступны")
	}
	return alert(level)
}
