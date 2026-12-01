package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/ragnoaraknos/Humbugs/internal/model"
)

func TestCoinsSnapshots(t *testing.T) {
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
		snap := model.Snapshot{SKU: sku, CapturedAt: t0.Add(time.Duration(i) * 3 * time.Hour), TotalAvailable: 100 - i, RawJSON: `{"i":1}`}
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
	if len(c.Snapshots) != total {
		t.Fatalf("len(Snapshots) = %d, want all %d", len(c.Snapshots), total)
	}
	// Oldest first, and without the raw payload.
	for j, snap := range c.Snapshots {
		if want := 100 - j; snap.TotalAvailable != want {
			t.Errorf("Snapshots[%d].TotalAvailable = %d, want %d", j, snap.TotalAvailable, want)
		}
		if snap.RawJSON != "" {
			t.Errorf("Snapshots[%d].RawJSON = %q, want empty", j, snap.RawJSON)
		}
	}
	if c.Latest == nil || c.Latest.TotalAvailable != 100-(total-1) {
		t.Errorf("Latest = %+v, want the newest snapshot (total %d)", c.Latest, 100-(total-1))
	}
	if c.Previous == nil || c.Previous.TotalAvailable != 100-(total-2) {
		t.Errorf("Previous = %+v, want the second-newest snapshot (total %d)", c.Previous, 100-(total-2))
	}

	// History keeps the raw payload.
	hist, err := st.History(sku)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(hist) != total {
		t.Fatalf("len(History) = %d, want %d", len(hist), total)
	}
	if hist[0].TotalAvailable != 100 || hist[0].RawJSON != `{"i":1}` {
		t.Errorf("History[0] = total %d, raw %q; want total 100 with its raw JSON", hist[0].TotalAvailable, hist[0].RawJSON)
	}
}
