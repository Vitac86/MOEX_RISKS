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
	db        *cache.DB
	source    feed
	mu        sync.Mutex
	stop      context.CancelFunc
	progress  string
	initError string
}

type Coverage struct {
	Code, First, Last string
	Count, Gaps       int
}
type Status struct {
	Quotes         []Coverage
	Rates          int
	Until, Warning string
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
	a := &App{db: db}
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
	s := Status{Until: yesterday(), Warning: a.initError}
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
	unique := map[string]bool{}
	for _, r := range data.Rates {
		unique[r.Date] = true
	}
	s.Rates = len(unique)
	return s, nil
}

func (a *App) Calculate(c engine.Config, detail string) (engine.Result, error) {
	data, err := a.db.Read()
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
// never invalidates completed batches. Archive loads are explicit and resumable.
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
	case "rates", "recent":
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
		for i, d := range dates {
			a.note(fmt.Sprintf("Ставки · %s · %d / %d", d, i+1, len(dates)))
			rr, err := a.source.Rates(ctx, d)
			if ctx.Err() != nil {
				return fmt.Sprintf("Остановлено. Сохранено сессий — %d", i), nil
			}
			if err == nil {
				err = a.db.SaveRates(d, rr)
			}
			if err != nil {
				return "", fmt.Errorf("ставки за %s · %w", d, err)
			}
		}
		return fmt.Sprintf("Загружено дат ставок — %d", len(dates)), nil
	default:
		return "", errors.New("неизвестный тип обновления")
	}
}
