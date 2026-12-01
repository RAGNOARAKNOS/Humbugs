package royalmint

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ragnoaraknos/Humbugs/internal/model"
)

func TestParseReader(t *testing.T) {
	f, err := os.Open("testdata/product.html")
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	defer f.Close()

	res, err := ParseReader(f)
	if err != nil {
		t.Fatalf("ParseReader: %v", err)
	}

	p := res.Product
	if p.SKU != "UK24GS" {
		t.Errorf("SKU = %q, want UK24GS", p.SKU)
	}
	if p.ProductName != "2024 Gold Proof Sovereign" {
		t.Errorf("ProductName = %q", p.ProductName)
	}
	if p.Price != "620.00" {
		t.Errorf("Price = %q, want \"620.00\"", p.Price)
	}
	if p.PriceValue() != 620.00 {
		t.Errorf("PriceValue() = %v, want 620.00", p.PriceValue())
	}
	if p.CurrentPrice != "£620.00" {
		t.Errorf("CurrentPrice = %q, want \"£620.00\"", p.CurrentPrice)
	}
	if got, want := int(p.StockSummary.PurchaseAvailableQuantity), 1150; got != want {
		t.Errorf("PurchaseAvailableQuantity = %d, want %d", got, want)
	}
	if got, want := int(p.StockSummary.LimitedEditionPresentation), 7495; got != want {
		t.Errorf("LimitedEditionPresentation = %d, want %d", got, want)
	}
	if p.StockSummary.StatusMessage != "Available to Order" {
		t.Errorf("StatusMessage = %q", p.StockSummary.StatusMessage)
	}
	if p.StockSummary.ShippingMessage != "Shipping early August" {
		t.Errorf("ShippingMessage = %q", p.StockSummary.ShippingMessage)
	}
	if !strings.Contains(res.RawJSON, "stockSummary") {
		t.Errorf("RawJSON not captured: %q", res.RawJSON)
	}
}

func TestParseReaderMissingElement(t *testing.T) {
	_, err := ParseReader(strings.NewReader("<html><body>no settings here</body></html>"))
	if err == nil {
		t.Fatal("expected error for missing data-product-settings element")
	}
}

// TestParseReaderUnlimited covers the shape live pages actually send: a null
// purchase quantity, float quantities, and the unlimited backorder sentinel.
func TestParseReaderUnlimited(t *testing.T) {
	f, err := os.Open("testdata/product_unlimited.html")
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	defer f.Close()

	res, err := ParseReader(f)
	if err != nil {
		t.Fatalf("ParseReader: %v", err)
	}
	ss := res.Product.StockSummary
	snap := model.Snapshot{
		LimitedEditionPresentation: int(ss.LimitedEditionPresentation),
		TotalAvailable:             int(ss.TotalAvailable),
		BackorderAvailableQuantity: int(ss.BackorderAvailableQuantity),
		PreorderAvailableQuantity:  int(ss.PreorderAvailableQuantity),
		PurchaseAvailableQuantity:  int(ss.PurchaseAvailableQuantity),
	}
	if snap.PurchaseAvailableQuantity != 0 {
		t.Errorf("PurchaseAvailableQuantity (null) = %d, want 0", snap.PurchaseAvailableQuantity)
	}
	if got := snap.InStock(); got != 1583 {
		t.Errorf("InStock() = %d, want 1583", got)
	}
	if got := snap.CountedTotal(); got != 1583 {
		t.Errorf("CountedTotal() = %d, want 1583", got)
	}
	if !snap.HasUnlimited() {
		t.Error("HasUnlimited() = false, want true")
	}
	if got := snap.Availability(); got != model.AvailableToBuy {
		t.Errorf("Availability() = %q, want %q", got, model.AvailableToBuy)
	}
}

func TestInStock(t *testing.T) {
	cases := []struct {
		name string
		snap model.Snapshot
		want int
	}{
		{"explicit purchase", model.Snapshot{TotalAvailable: 1200, PreorderAvailableQuantity: 50, PurchaseAvailableQuantity: 1150}, 1150},
		{"derived from total", model.Snapshot{TotalAvailable: 3529, BackorderAvailableQuantity: 3394}, 135},
		{"backorder only", model.Snapshot{TotalAvailable: 236, BackorderAvailableQuantity: 236}, 0},
		{"derived minus preorder", model.Snapshot{TotalAvailable: 100, BackorderAvailableQuantity: 30, PreorderAvailableQuantity: 20}, 50},
		{"unlimited backorder in total", model.Snapshot{TotalAvailable: 1001582, BackorderAvailableQuantity: model.UnlimitedQty}, 1583},
		{"unlimited backorder not in total", model.Snapshot{TotalAvailable: 1583, BackorderAvailableQuantity: model.UnlimitedQty}, 1583},
		{"never negative", model.Snapshot{TotalAvailable: 10, BackorderAvailableQuantity: 40}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.snap.InStock(); got != tc.want {
				t.Errorf("InStock() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestCountedTotal(t *testing.T) {
	cases := []struct {
		name string
		snap model.Snapshot
		want int
	}{
		{"no sentinel", model.Snapshot{TotalAvailable: 3529, BackorderAvailableQuantity: 3394}, 3529},
		{"sentinel in total", model.Snapshot{TotalAvailable: 1001582, BackorderAvailableQuantity: model.UnlimitedQty}, 1583},
		{"sentinel not in total", model.Snapshot{TotalAvailable: 1583, BackorderAvailableQuantity: model.UnlimitedQty}, 1583},
		{"only the sentinel", model.Snapshot{TotalAvailable: model.UnlimitedQty, BackorderAvailableQuantity: model.UnlimitedQty}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.snap.CountedTotal(); got != tc.want {
				t.Errorf("CountedTotal() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestQtyText(t *testing.T) {
	if got := model.QtyText(model.UnlimitedQty); got != "unlimited" {
		t.Errorf("QtyText(%d) = %q, want \"unlimited\"", model.UnlimitedQty, got)
	}
	if got := model.QtyText(5); got != "5" {
		t.Errorf("QtyText(5) = %q, want \"5\"", got)
	}
}

func TestFlexIntDecoding(t *testing.T) {
	// The Royal Mint encodes quantities inconsistently; all must parse.
	const doc = `{"stockSummary":{"TotalAvailable":6252.0,"BackorderAvailableQuantity":"42","PreorderAvailableQuantity":7,"PurchaseAvailableQuantity":null,"LimitedEditionPresentation":12500}}`
	var p model.Product
	if err := json.Unmarshal([]byte(doc), &p); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	ss := p.StockSummary
	if ss.TotalAvailable != 6252 {
		t.Errorf("TotalAvailable (float) = %d, want 6252", ss.TotalAvailable)
	}
	if ss.BackorderAvailableQuantity != 42 {
		t.Errorf("BackorderAvailableQuantity (string) = %d, want 42", ss.BackorderAvailableQuantity)
	}
	if ss.PreorderAvailableQuantity != 7 {
		t.Errorf("PreorderAvailableQuantity (int) = %d, want 7", ss.PreorderAvailableQuantity)
	}
	if ss.PurchaseAvailableQuantity != 0 {
		t.Errorf("PurchaseAvailableQuantity (null) = %d, want 0", ss.PurchaseAvailableQuantity)
	}
}

func TestRemainingPercent(t *testing.T) {
	cases := []struct {
		name string
		snap model.Snapshot
		want int
	}{
		{"half", model.Snapshot{TotalAvailable: 50, LimitedEditionPresentation: 100}, 50},
		{"rounds", model.Snapshot{TotalAvailable: 1, LimitedEditionPresentation: 3}, 33},
		{"none left", model.Snapshot{TotalAvailable: 0, LimitedEditionPresentation: 100}, 0},
		{"unknown edition", model.Snapshot{TotalAvailable: 5, LimitedEditionPresentation: 0}, -1},
		{"caps at 100", model.Snapshot{TotalAvailable: 120, LimitedEditionPresentation: 100}, 100},
		{"ignores unlimited sentinel", model.Snapshot{TotalAvailable: 1000 + model.UnlimitedQty, BackorderAvailableQuantity: model.UnlimitedQty, LimitedEditionPresentation: 2000}, 50},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.snap.RemainingPercent(); got != tc.want {
				t.Errorf("RemainingPercent() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestChange(t *testing.T) {
	t0 := time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC)
	coin := model.Coin{
		Previous: &model.Snapshot{CapturedAt: t0, TotalAvailable: 1000, PurchaseAvailableQuantity: 10},
		Latest:   &model.Snapshot{CapturedAt: t0.Add(12 * time.Hour), TotalAvailable: 880, BackorderAvailableQuantity: 880},
	}
	ch := coin.Change()
	if ch == nil {
		t.Fatal("Change() = nil, want non-nil")
	}
	if ch.TotalDelta != -120 {
		t.Errorf("TotalDelta = %d, want -120", ch.TotalDelta)
	}
	// -120 over 12h normalises to -240/day.
	if got := ch.PerDay(); math.Abs(got-(-240)) > 1e-9 {
		t.Errorf("PerDay() = %v, want -240", got)
	}
	if got := ch.SoldPerDay(); math.Abs(got-240) > 1e-9 {
		t.Errorf("SoldPerDay() = %v, want 240", got)
	}
	// 880 remaining / 240 per day ≈ 3.67 days.
	if got := ch.EstSelloutDays(); math.Abs(got-3.6667) > 0.01 {
		t.Errorf("EstSelloutDays() = %v, want ~3.67", got)
	}
	if got := ch.DeltaText(); got != "▼ 120" {
		t.Errorf("DeltaText() = %q, want \"▼ 120\"", got)
	}
	if got := ch.RateText(); got != "≈240/day" {
		t.Errorf("RateText() = %q, want \"≈240/day\"", got)
	}
	if !ch.AvailabilityChanged() {
		t.Error("AvailabilityChanged() = false, want true (available → backorder)")
	}
	if ch.Direction() != "down" {
		t.Errorf("Direction() = %q, want down", ch.Direction())
	}
}

func TestChangeUnlimited(t *testing.T) {
	t0 := time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC)
	coin := model.Coin{
		Previous: &model.Snapshot{CapturedAt: t0, TotalAvailable: 1001600, BackorderAvailableQuantity: model.UnlimitedQty},
		Latest:   &model.Snapshot{CapturedAt: t0.Add(24 * time.Hour), TotalAvailable: 1001582, BackorderAvailableQuantity: model.UnlimitedQty},
	}
	ch := coin.Change()
	if ch == nil {
		t.Fatal("Change() = nil, want non-nil")
	}
	if ch.TotalDelta != -18 {
		t.Errorf("TotalDelta = %d, want -18", ch.TotalDelta)
	}
	if ch.NowTotal != 1583 {
		t.Errorf("NowTotal = %d, want 1583 (sentinel excluded)", ch.NowTotal)
	}
	if got := ch.EstSelloutDays(); got != -1 {
		t.Errorf("EstSelloutDays() = %v, want -1 for unlimited stock", got)
	}
	if got := ch.SelloutText(); got != "" {
		t.Errorf("SelloutText() = %q, want empty for unlimited stock", got)
	}
}

func TestChangeNoPrevious(t *testing.T) {
	coin := model.Coin{Latest: &model.Snapshot{TotalAvailable: 100}}
	if ch := coin.Change(); ch != nil {
		t.Errorf("Change() = %+v, want nil when no previous snapshot", ch)
	}
}

func TestAvailability(t *testing.T) {
	cases := []struct {
		name string
		snap model.Snapshot
		want model.Availability
	}{
		{"buyable", model.Snapshot{PurchaseAvailableQuantity: 5}, model.AvailableToBuy},
		{"preorder", model.Snapshot{PreorderAvailableQuantity: 5}, model.PreorderOnly},
		{"backorder", model.Snapshot{BackorderAvailableQuantity: 5}, model.BackorderOnly},
		{"preorder beats backorder", model.Snapshot{PreorderAvailableQuantity: 1, BackorderAvailableQuantity: 5}, model.PreorderOnly},
		{"soldout", model.Snapshot{}, model.SoldOut},
		{"in stock derived from total", model.Snapshot{TotalAvailable: 3529, BackorderAvailableQuantity: 3394}, model.AvailableToBuy},
		{"total all backorder", model.Snapshot{TotalAvailable: 236, BackorderAvailableQuantity: 236}, model.BackorderOnly},
		{"unlimited backorder, none in stock", model.Snapshot{TotalAvailable: model.UnlimitedQty, BackorderAvailableQuantity: model.UnlimitedQty}, model.BackorderOnly},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.snap.Availability(); got != tc.want {
				t.Errorf("Availability() = %q, want %q", got, tc.want)
			}
		})
	}
}
