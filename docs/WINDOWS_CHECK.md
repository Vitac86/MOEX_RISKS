# Windows smoke test and debugging prompt

Use this prompt with a local Codex session in a checkout of this repository if native testing or troubleshooting is needed.

> Work in the Vitac86/MOEX_RISKS checkout on Windows x64. Read AGENTS.md, README.md and docs/METHOD.md. Check git status and preserve my changes. Build with build.cmd and run build/MOEX_Risks.exe. Verify the actual WebView2 bindings, first launch and the existing-cache path. If startup fails, build a console diagnostic binary with go build -buildvcs=false -tags desktop,production -o build/debug.exe . and capture the minimal relevant error. Use a disposable user-data directory for tests and leave my original cache intact.
>
> Check live anonymous MOEX ISS data for USDRUBF, EURRUBF and CNYRUBF using the existing HTTPS client. Validate all history pages, timestamps, SETTLEPRICE and SWAPRATE. A delayed HTTP 200 marked denied is usable if the requested data is present. Keep certificate and hostname verification on. If TLS fails, inspect the verified chain requirements and fix client-scoped trust only. Do not change Windows trust, collect secrets or use unofficial data.
>
> Test an offline restart, a failed refresh, the historical rates loader for a short period after 2025-04-01 and cancellation/resume. A missing rate must exclude a scenario. Check a multi-leg long/short portfolio with fixed RUB capital, insufficient entry cash, the horizon control, common sample, both event filters and the per-entry journal. Compare a few entries by hand. Ensure funding starts after entry and the two thresholds are tested strictly. Never publish market data or local paths.
>
> Verify an upgrade with a copy of a 0.1.0 or 0.2.0 cache. Confirm that completed rate dates are skipped and that the progress counter tracks saved days. Check 1,001 lots, 25,000 lots and 1,000,000 lots in each direction and reject fractional amounts or larger sizes. Confirm the three groups below the chart add up to the eligible entries and each opens the right journal filter. Verify that insufficient fixed RUB cash shows the minimum entry margin and shortfall.

>
> For 0.3.0, reconcile the trade journal with the first negative NPR2 day, even if it recovers. Verify that only the optional hypothetical continuation includes later dates. Check entry-specific deposits, long and short funding, break-even, the time distribution and unique first-hit dates. Compare the capital threshold and one kopeck less. Test zero extra sessions in stress mode and a mixed portfolio.
>
> Save a synthetic open portfolio with distinct entry dates, restart, and compare the daily and LAST marks. Validate the funding cutoff, a missing MR1, mismatched quote dates and offline behavior. With consent on the test machine, test five-minute polling and a native Windows notification. Disable polling and erase the synthetic portfolio via the UI. Do not copy real data into tests.
>
> For 0.4.0, use a separate profile. Verify the one-time transfer from the previous currency book into an empty ledger, offline startup, RFUD refresh, reconnect, daily history and search, favorite persistence, an expired code, a missing tick value, partial closes, same-day reversal and revision conflicts between two instances. Compare the displayed market timestamp, last price and margin to the original anonymous ISS response. Confirm there are no manual data download steps.
>
> For 0.4.1, start with a disposable copy of a 0.4.0 database containing the RFUD historical seed. Keep the sources dialog open during the first successful market poll. Check that the view changes from historical to current even if fewer than half as many codes arrive. Verify coverage, time of the next poll and missing fields against ISS. Confirm the new snapshot and journal survive an offline restart.
>
> For 0.5.0, switch from H to «ISS · Вся история» and test March through April 2025. Check limits for March 31 and rclimits (H) for April 1 against their original ISS responses. Confirm a trade spans the switch without restarting funding. Test early dates in December 2022 and mid-2024. Verify the per-portfolio rate counts, full-period selection, and missing dates. Use a disposable database to confirm cached category rows are reused across restarts. Switching back to H must restore the April cutoff.
>
> Reproduce any failure with a minimal synthetic regression test, fix the root cause, run tests and rebuild. Summarise what was actually verified in Russian, give the path to the executable and state any unresolved limitation. Leave changes locally for review unless I ask you to push.
