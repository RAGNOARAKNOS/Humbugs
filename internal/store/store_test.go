package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/ragnoaraknos/Humbugs/internal/model"
)

func TestCoinsRecentWindow(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	const sku, total = "UK24GS", 8
	t0 := time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC)
	if err := st.UpsertCoin(sku, "Test coin", "https://example.invalid", t0); err != nil {
		t.Fatalf("UpsertCoin: %v", err)
	}
	// Snapshot i holds 100-i, so stock falls over time and order is checkable.
	for i := range total {
		snap := model.Snapshot{SKU: sku, CapturedAt: t0.Add(time.Duration(i) * 3 * time.Hour), TotalAvailable: 100 - i}
		if err := st.InsertSnapshot(snap); err != nil {
			t.Fatalf("InsertSnapshot %d: %v", i, err)
		}
	}

	coins, err := st.Coins()
	if err != nil {
		t.Fatalf("Coins: %v", err)
	}
	if len(coins) != 1 {
		t.Fatalf("len(coins) = %d, want 1", len(coins))
	}
	c := coins[0]
	if len(c.Recent) != model.TrendWindow {
		t.Fatalf("len(Recent) = %d, want %d", len(c.Recent), model.TrendWindow)
	}
	// Oldest first: the window is the last TrendWindow of the 8 snapshots.
	for j, snap := range c.Recent {
		want := 100 - (total - model.TrendWindow + j)
		if snap.TotalAvailable != want {
			t.Errorf("Recent[%d].TotalAvailable = %d, want %d", j, snap.TotalAvailable, want)
		}
	}
	if c.Latest == nil || c.Latest.TotalAvailable != 100-(total-1) {
		t.Errorf("Latest = %+v, want the newest snapshot (total %d)", c.Latest, 100-(total-1))
	}
	if c.Previous == nil || c.Previous.TotalAvailable != 100-(total-2) {
		t.Errorf("Previous = %+v, want the second-newest snapshot (total %d)", c.Previous, 100-(total-2))
	}
}
