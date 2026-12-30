# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

Humbugs is a single-binary Go CLI that scrapes UK Royal Mint product pages, appends stock snapshots to a local SQLite database, and serves a small dashboard over that history. Background and planned work: `docs/conops.md` and `docs/roadmap.md`.

## Commands

CI (`.github/workflows/ci.yml`) runs exactly these, so run them before calling a change done:

```sh
go vet ./...
go test ./...
go build ./...
```

- Single test: `go test ./internal/royalmint -run TestChange` (add `-v` for output; subtests use `-run 'TestAvailability/preorder'`).
- Build the binary: `go build -o humbugs ./cmd/humbugs` (`humbugs.exe` on Windows). Keep every dependency pure Go: `docs/conops.md` requires the tool to build on Windows without a C toolchain, and the Dockerfile builds with `CGO_ENABLED=0` into `distroless/static`. The `go` line in `go.mod` (currently 1.27.3) is the single source of the Go version: CI reads it via `go-version-file`, and the Dockerfile's `golang:1.27` stage must satisfy it.
- Run it locally: `cp coins.example.yaml coins.yaml`, then `humbugs scrape`, `humbugs list`, `humbugs serve` (defaults: `--config coins.yaml`, `--db humbugs.db`, listen `:8080`, web editing off unless `serve --allow-edit`). The listen address resolves in this order: `--port`, then `--addr`, then `$HUMBUGS_ADDR`, then `:8080`.
- `scrape` makes one pass and exits, and nothing inside Humbugs schedules it. History builds up only when something external runs it repeatedly: the README covers Windows Task Scheduler, and the container has no scheduler yet (see the roadmap).
- Docker: `docker compose up -d` serves the dashboard; `docker compose run --rm humbugs scrape` runs a scrape pass. `/data` holds `coins.yaml` and `humbugs.db`.
- `coins.yaml` and `*.db` are gitignored local state. Never commit them.

## Architecture

The data flows in one direction, and each stage lives in its own `internal/` package. `cmd/humbugs/main.go` wires the stages together.

1. **`config`**: `coins.yaml` gives a list of `{name, url}`. The URL is the only required input. `name` is an optional label that overrides the scraped product name. The file is the single source of truth for what is tracked. `Editor` changes it in place for the web UI: it re-reads the file on every call, edits the `yaml.Node` tree so comments survive, checks the result reads back correctly, and replaces the file by rename. `PageKey` (host and path, no query) decides whether two URLs are the same product.
2. **`royalmint`**: fetches each page and reads the JSON in the first `div[data-product-settings]` attribute. This is the same source the original bookmarklet used (`docs/bookmarklet.md`). `Scrape` handles HTTP. `ParseReader` is split out so tests can run offline against `testdata/product.html`.
3. **`main.snapshotFrom`**: maps the scraped `model.Product` into a flat `model.Snapshot`.
4. **`store`**: `UpsertCoin` keys coins by **SKU, which is discovered from the page and does not appear in the config**. `InsertSnapshot` only appends. `Coins()` returns each coin with all of its snapshots in `Snapshots`, oldest first, and the newest two also set as `Latest` and `Previous`. Those snapshots are loaded without `RawJSON` (about 26 KB each), because the dashboard reads them on every render. `History(sku)` returns all snapshots in chronological order, including `RawJSON`. Both go through the one private `snapshots(sku, withRaw)` query.
5. **Consumers**: `humbugs list` (tabwriter output in `main.go`) and `web` (stdlib `ServeMux` with manual path parsing). `/api/coin/{sku}/history` returns JSON that Chart.js (loaded from the jsDelivr CDN) plots in `coin.html`. `/manage` (`web/manage.go`) lists the configured coins; its `POST` routes exist only under `serve --allow-edit`, behind `http.CrossOriginProtection`. `serve` never scrapes or writes coin data. It compares the config with the store by `PageKey` to label coins "awaiting first scrape" or "no longer tracked", and labels nothing if the config is missing or invalid. Keep form actions relative: the live deployment serves Humbugs under a sub-path.

Key cross-cutting points:

- **Derived logic lives on model types**, not in the UI layers. `Snapshot.Availability()` checks purchase, then preorder, then backorder, otherwise sold out. `RemainingPercent()` returns `-1` when the edition size is unknown. `Coin.Change()` takes the delta (`DeltaText`) and the availability transition from the latest two snapshots. It takes the rate from a weighted least-squares slope over all of `Snapshots`, normalised to per-day. Each snapshot's weight halves per `model.TrendHalfLife` (24h) of age, so all history counts but recent sales dominate. The rate drives the sell-out estimate, `Direction()` (the colour) and `TrendText()` (the headline), so the trend can run the other way to the latest delta, for example just after a restock. The CLI and the HTML templates both call these methods directly. The exceptions are presentation helpers in `web`: the dashboard's sort order (`sortByActionability`, built on `Availability.Rank()`) and the template funcs `statusLabel` and `barClass`. Templates are `html/template`, embedded via `//go:embed`. A missing template func fails at startup in `NewServer`, but a renamed or removed model method doesn't fail the build or startup: it fails only when a page renders. After touching `model`, run `serve` and load both the index and a coin page.
- **`model.FlexInt`** exists because the Mint encodes quantities inconsistently (int, float, quoted string, or null). Use it for any new numeric field read from the settings JSON.
- **`raw_json`** stores the full settings payload with every snapshot, so fields Humbugs doesn't model yet are not lost. Keep it.
- **Schema changes**: `store.Open` runs `CREATE TABLE IF NOT EXISTS` and then the `migrations` slice. Each migration is an `ALTER TABLE ... ADD COLUMN`, and a "duplicate column name" error is tolerated, which makes the migrations idempotent. A new snapshot field has to be added in all of these places:
  - `model.Product`/`StockSummary` (if it's read from the JSON), `model.Snapshot`, and `main.snapshotFrom`
  - the `schema` const
  - a new `migrations` entry (for existing databases)
  - `InsertSnapshot`, in both the column list and the args
  - the SELECT in `snapshots`, wrapped in `COALESCE(...)` because older rows hold NULL
  - `scanSnapshot`, whose `Scan` args must follow the SELECT column order exactly
- **Politeness is a design constraint**: scrapes are sequential with `politeDelay` (3s) between fetches and use an identifying User-Agent. Don't parallelise or speed them up. When a fetch or parse fails, `scrape` logs the coin, moves on, and exits non-zero at the end, keeping the coins that succeeded. A store error is different: it aborts the whole pass immediately.
- **Tests**: all tests, including those for `model` logic (availability, remaining %, change/rate maths, `FlexInt`), live in `internal/royalmint/scrape_test.go`. `internal/store/store_test.go` checks `Coins()` against a temporary database. `internal/config/editor_test.go` covers coin list edits, and `internal/web/server_test.go` covers the dashboard and `/manage` over `httptest`. No other package has tests yet, and no test touches the network.

## Releasing

Pushes and PRs to `main` only run vet, test, and build. Pushing a `v*` semver tag (e.g. `git tag -a v1.2.3 -m v1.2.3 && git push origin v1.2.3`) also builds and publishes a multi-arch image to `ghcr.io/ragnoaraknos/humbugs`, tagged `1.2.3`, `1.2`, `1`, and `latest`.
