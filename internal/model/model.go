// Package model defines the data structures shared across Humbugs: the shape of
// the Royal Mint product settings JSON and the snapshot we persist over time.
package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// FlexInt is an integer that tolerates the Royal Mint's loose JSON encoding,
// where a quantity may appear as an int (6252), a float (6252.0), or a quoted
// string ("6252"). It always reads back as a plain int.
type FlexInt int

// UnmarshalJSON parses a number (int or float) or a quoted numeric string.
func (f *FlexInt) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*f = 0
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		b = []byte(s)
	}
	v, err := strconv.ParseFloat(string(b), 64)
	if err != nil {
		return err
	}
	*f = FlexInt(v)
	return nil
}

// StockSummary mirrors the stockSummary object inside a Royal Mint product
// page's data-product-settings attribute.
type StockSummary struct {
	LimitedEditionPresentation FlexInt `json:"LimitedEditionPresentation"`
	TotalAvailable             FlexInt `json:"TotalAvailable"`
	BackorderAvailableQuantity FlexInt `json:"BackorderAvailableQuantity"`
	PreorderAvailableQuantity  FlexInt `json:"PreorderAvailableQuantity"`
	PurchaseAvailableQuantity  FlexInt `json:"PurchaseAvailableQuantity"`
	// StatusMessage and ShippingMessage are free-text context from the page,
	// e.g. "Available to Order" and "Shipping early August".
	StatusMessage   string `json:"StatusMessage"`
	ShippingMessage string `json:"ShippingMessage"`
}

// Product is the subset of the data-product-settings JSON that Humbugs models.
// The full raw JSON is preserved separately so unmodelled fields are not lost.
type Product struct {
	ProductName string `json:"productName"`
	SKU         string `json:"sku"`
	// Price is the plain numeric price as a string (e.g. "25.00"); the Royal
	// Mint encodes it as a JSON string. Use PriceValue for a float.
	Price string `json:"price"`
	// CurrentPrice is the display-ready, currency-formatted price (e.g. "£25.00").
	CurrentPrice string       `json:"currentPrice"`
	StockSummary StockSummary `json:"stockSummary"`
}

// PriceValue parses Price into a float64, returning 0 if it is blank or
// unparseable (e.g. when the page omits or formats it unexpectedly).
func (p Product) PriceValue() float64 {
	v, err := strconv.ParseFloat(p.Price, 64)
	if err != nil {
		return 0
	}
	return v
}

// Snapshot is a single point-in-time capture of a coin's stock, as stored in the
// snapshots table.
type Snapshot struct {
	SKU                        string
	CapturedAt                 time.Time
	Price                      float64
	DisplayPrice               string
	LimitedEditionPresentation int
	TotalAvailable             int
	BackorderAvailableQuantity int
	PreorderAvailableQuantity  int
	PurchaseAvailableQuantity  int
	StatusMessage              string
	ShippingMessage            string
	RawJSON                    string
}

// UnlimitedQty is the sentinel the Royal Mint puts in a stock quantity to mean
// "no limit" (seen as BackorderAvailableQuantity 999999). TotalAvailable
// includes it, so a coin with unlimited backorder reports a total of ~1M.
const UnlimitedQty = 999_999

// IsUnlimited reports whether a quantity is the Mint's "no limit" sentinel.
func IsUnlimited(n int) bool { return n >= UnlimitedQty }

// QtyText renders a quantity for display, showing the sentinel as "unlimited".
func QtyText(n int) string {
	if IsUnlimited(n) {
		return "unlimited"
	}
	return strconv.Itoa(n)
}

// finite returns n, or 0 when n is the unlimited sentinel.
func finite(n int) int {
	if IsUnlimited(n) {
		return 0
	}
	return n
}

// components are the quantities that make up TotalAvailable.
func (s Snapshot) components() [3]int {
	return [3]int{s.PurchaseAvailableQuantity, s.PreorderAvailableQuantity, s.BackorderAvailableQuantity}
}

// HasUnlimited reports whether any stock quantity is the unlimited sentinel.
func (s Snapshot) HasUnlimited() bool {
	for _, q := range s.components() {
		if IsUnlimited(q) {
			return true
		}
	}
	return false
}

// CountedTotal is TotalAvailable with any unlimited sentinel taken out, so it
// counts only stock that is real or capped. A sentinel is only subtracted when
// the total is big enough to include it.
func (s Snapshot) CountedTotal() int {
	t := s.TotalAvailable
	for _, q := range s.components() {
		if IsUnlimited(q) && t >= q {
			t -= q
		}
	}
	if t < 0 {
		return 0
	}
	return t
}

// InStock is the quantity that can be bought and shipped now. The Mint usually
// sends PurchaseAvailableQuantity as null (decoded as 0), but its totals add up
// as TotalAvailable = in stock + backorder + preorder, so the in-stock part is
// derived from the others. An explicit purchase quantity wins if it is larger.
func (s Snapshot) InStock() int {
	derived := s.CountedTotal() - finite(s.BackorderAvailableQuantity) - finite(s.PreorderAvailableQuantity)
	if s.PurchaseAvailableQuantity > derived {
		derived = s.PurchaseAvailableQuantity
	}
	if derived < 0 {
		return 0
	}
	return derived
}

// Availability summarises whether a coin can currently be obtained, used to
// drive the dashboard's colour-coded badge.
type Availability string

const (
	AvailableToBuy Availability = "available" // in stock, ships now
	PreorderOnly   Availability = "preorder"  // not yet released, preorder open
	BackorderOnly  Availability = "backorder" // orderable now, ships later
	SoldOut        Availability = "soldout"   // nothing available
)

// Availability derives the buy status from a snapshot's quantities. Preorder
// (not yet released) takes precedence over backorder (orderable, ships later).
func (s Snapshot) Availability() Availability {
	switch {
	case s.InStock() > 0:
		return AvailableToBuy
	case s.PreorderAvailableQuantity > 0:
		return PreorderOnly
	case s.BackorderAvailableQuantity > 0:
		return BackorderOnly
	default:
		return SoldOut
	}
}

// Rank orders availability states from most to least actionable, for sorting
// the dashboard so the coins worth acting on appear first.
func (a Availability) Rank() int {
	switch a {
	case AvailableToBuy:
		return 0
	case PreorderOnly:
		return 1
	case BackorderOnly:
		return 2
	case SoldOut:
		return 3
	default:
		return 4
	}
}

// RemainingPercent reports how much of the limited edition is still available,
// as a 0-100 integer. It returns -1 when the edition size is unknown (0), so
// callers can distinguish "no bar" from "0% remaining".
func (s Snapshot) RemainingPercent() int {
	if s.LimitedEditionPresentation <= 0 {
		return -1
	}
	pct := float64(s.CountedTotal()) / float64(s.LimitedEditionPresentation) * 100
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return int(pct + 0.5)
}

// TrendWindow is how many of a coin's most recent snapshots the trend rate is
// fitted over.
const TrendWindow = 6

// Coin is a tracked coin together with its most recent snapshots (if any), so
// movement since the previous scrape and the trend over several scrapes can be
// reported.
type Coin struct {
	SKU       string
	Name      string
	URL       string
	FirstSeen time.Time
	LastSeen  time.Time
	Latest    *Snapshot
	Previous  *Snapshot
	// Recent holds up to TrendWindow of the most recent snapshots, oldest
	// first. Latest and Previous are its last two entries.
	Recent []Snapshot
}

// Change reports how a coin's stock moved. The delta and the availability
// transition compare the previous scrape with the latest one. The rate (and so
// the sell-out estimate) is a least-squares fit over up to TrendWindow recent
// snapshots, which damps a single noisy reading. Rates are normalised to a
// per-day basis because the interval between scrapes is not fixed. Totals
// exclude unlimited sentinels, so a backorder flipping to or from "unlimited"
// doesn't register as a ~1M swing.
func (c Coin) Change() *Change {
	if c.Latest == nil || c.Previous == nil {
		return nil
	}
	window := c.Recent
	if len(window) < 2 {
		window = []Snapshot{*c.Previous, *c.Latest}
	}
	return &Change{
		Since:      c.Latest.CapturedAt.Sub(c.Previous.CapturedAt),
		TotalDelta: c.Latest.CountedTotal() - c.Previous.CountedTotal(),
		NowTotal:   c.Latest.CountedTotal(),
		Unlimited:  c.Latest.HasUnlimited(),
		Prev:       c.Previous.Availability(),
		Now:        c.Latest.Availability(),
		Window:     len(window),
		Span:       window[len(window)-1].CapturedAt.Sub(window[0].CapturedAt),
		Rate:       trendRate(window),
	}
}

// trendRate fits a least-squares line through the snapshots' CountedTotal
// against time and returns its slope per day. It returns 0 for fewer than two
// snapshots or when they all share one timestamp.
func trendRate(snaps []Snapshot) float64 {
	n := len(snaps)
	if n < 2 {
		return 0
	}
	t0 := snaps[0].CapturedAt
	xs := make([]float64, n)
	var xMean, yMean float64
	for i, s := range snaps {
		xs[i] = s.CapturedAt.Sub(t0).Hours()
		xMean += xs[i]
		yMean += float64(s.CountedTotal())
	}
	xMean /= float64(n)
	yMean /= float64(n)
	var sxy, sxx float64
	for i, s := range snaps {
		dx := xs[i] - xMean
		sxy += dx * (float64(s.CountedTotal()) - yMean)
		sxx += dx * dx
	}
	if sxx == 0 {
		return 0
	}
	return sxy / sxx * 24
}

// Change is the movement in available stock: the delta between the latest two
// snapshots and the trend rate over a window of recent ones.
type Change struct {
	Since      time.Duration // elapsed time between the previous and latest scrapes
	TotalDelta int           // CountedTotal now minus previous (negative = stock fell)
	NowTotal   int           // current CountedTotal
	Unlimited  bool          // latest snapshot has an unlimited quantity, so it can't sell out
	Prev       Availability  // availability at the previous scrape
	Now        Availability  // availability at the latest scrape
	Window     int           // number of snapshots the rate is fitted over
	Span       time.Duration // time from the oldest to the latest snapshot in the window
	Rate       float64       // least-squares slope of CountedTotal over the window, per day
}

// PerDay is the signed trend rate of available stock per 24 hours, fitted over
// the window. It is 0 when the window has no time span.
func (c Change) PerDay() float64 {
	if c.Span <= 0 {
		return 0
	}
	return c.Rate
}

// SoldPerDay is the rate at which stock is being consumed (positive when stock
// is falling, 0 otherwise).
func (c Change) SoldPerDay() float64 {
	if p := c.PerDay(); p < 0 {
		return -p
	}
	return 0
}

// EstSelloutDays projects how many days until stock reaches zero at the trend
// rate of decline, or -1 when stock is not declining, the window has no span,
// or some quantity is unlimited (so the coin can't sell out).
func (c Change) EstSelloutDays() float64 {
	if c.Unlimited {
		return -1
	}
	s := c.SoldPerDay()
	if s <= 0 || c.NowTotal <= 0 {
		return -1
	}
	return float64(c.NowTotal) / s
}

// AvailabilityChanged reports whether the buy status changed between scrapes.
func (c Change) AvailabilityChanged() bool { return c.Prev != c.Now }

// Direction is "down", "up", or "flat" — used to colour the trend in the UI.
func (c Change) Direction() string {
	switch {
	case c.TotalDelta < 0:
		return "down"
	case c.TotalDelta > 0:
		return "up"
	default:
		return "flat"
	}
}

// DeltaText renders the raw movement, e.g. "▼ 312", "▲ 50", or "no change".
func (c Change) DeltaText() string {
	switch {
	case c.TotalDelta < 0:
		return fmt.Sprintf("▼ %d", -c.TotalDelta)
	case c.TotalDelta > 0:
		return fmt.Sprintf("▲ %d", c.TotalDelta)
	default:
		return "no change"
	}
}

// RateText renders the signed per-day trend rate, e.g. "≈−740/day" or
// "≈+50/day", or "" when negligible or the window has no time span. It is
// signed because the trend can run the other way to the latest delta (a
// restock after a run of sales).
func (c Change) RateText() string {
	if c.Span <= 0 {
		return ""
	}
	p := c.PerDay()
	r := math.Abs(p)
	if r < 0.5 {
		return ""
	}
	sign := "+"
	if p < 0 {
		sign = "−"
	}
	return fmt.Sprintf("≈%s%d/day", sign, int(r+0.5))
}

// WindowText describes the window the rate is fitted over, e.g.
// "6 updates, 18h". It is "" for a two-snapshot window, where the rate is just
// the rate since the last check.
func (c Change) WindowText() string {
	if c.Window < 3 || c.Span <= 0 {
		return ""
	}
	return fmt.Sprintf("%d updates, %s", c.Window, durationText(c.Span))
}

// SelloutText renders the projected time to sell out, or "" if not declining.
func (c Change) SelloutText() string {
	d := c.EstSelloutDays()
	switch {
	case d < 0:
		return ""
	case d < 1:
		return "≈<1d to sell out"
	default:
		return fmt.Sprintf("≈%dd to sell out", int(d+0.5))
	}
}

// SinceText renders the interval since the previous scrape, e.g. "over 5h".
func (c Change) SinceText() string {
	if c.Since <= 0 {
		return ""
	}
	if c.Since < time.Hour {
		return "under 1h"
	}
	return "over " + durationText(c.Since)
}

// durationText renders a duration coarsely: "under 1h", "5h", or "3d" (from
// 48h up).
func durationText(d time.Duration) string {
	switch h := d.Hours(); {
	case h < 1:
		return "under 1h"
	case h < 48:
		return fmt.Sprintf("%dh", int(h))
	default:
		return fmt.Sprintf("%dd", int(h/24))
	}
}

// Summary is a one-line trend description for CLI output.
func (c Change) Summary() string {
	parts := []string{c.DeltaText()}
	if r := c.RateText(); r != "" {
		if w := c.WindowText(); w != "" {
			r += " (" + w + ")"
		}
		parts = append(parts, r)
	}
	if s := c.SelloutText(); s != "" {
		parts = append(parts, s)
	}
	return strings.Join(parts, ", ")
}
