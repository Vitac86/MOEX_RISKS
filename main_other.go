//go:build !windows

// Offline harness for reviewing the same engine on Linux/macOS.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"github.com/Vitac86/MOEX_RISKS/internal/engine"
	"github.com/Vitac86/MOEX_RISKS/internal/market"
	"os"
)

func main() {
	dir := flag.String("dir", "", "cache directory")
	seed := flag.String("seed", "", "optional local USDRUBF history JSON")
	online := flag.Bool("sync", false, "request quotes from ISS")
	flag.Parse()
	if *dir == "" {
		flag.Usage()
		os.Exit(2)
	}
	app, err := openApp(*dir, *seed)
	if err != nil {
		panic(err)
	}
	defer app.db.Close()
	if *online {
		if _, err = app.Sync("quotes", "", ""); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
	c := engine.Config{Positions: []engine.Position{{Code: "USDRUBF", Lots: 1, PPM: 150000}}, DepositBP: 2000, Level: "FIX", From: market.First, Horizon: 15, Max: 250}
	out, err := app.Calculate(c, "")
	if err != nil {
		panic(err)
	}
	err = json.NewEncoder(os.Stdout).Encode(out)
	if err != nil {
		panic(err)
	}
}
