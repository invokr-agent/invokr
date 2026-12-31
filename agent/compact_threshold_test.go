package agent

import "testing"

// Without a configured percent the trigger is the window less one response's
// reserve, clamped: small windows keep the 80% floor, large ones cap at 95%.
func TestCompactThresholdReserve(t *testing.T) {
	for _, c := range []struct {
		window  int64
		percent int
		want    int
	}{
		{61440, 0, 89},
		{65536, 0, 90},
		{65536, 99, 99},
		{16384, 0, 80},
		{200000, 0, 95},
		{61440, 70, 70},
		{0, 0, 80},
	} {
		b := &contextBudget{windowSize: c.window, compactPercent: c.percent}
		if got := b.compactThreshold(); got != c.want {
			t.Fatalf("window %d percent %d: threshold %d, want %d", c.window, c.percent, got, c.want)
		}
	}
}

// The warning comes before the compaction, also when only one percent is set.
func TestWarningThresholdStaysBelowCompaction(t *testing.T) {
	for _, c := range []struct{ warning, compact, want int }{
		{0, 0, 70},
		{0, 60, 59},
		{0, 99, 70},
		{70, 85, 70},
		{85, 0, 79}, // the automatic point of this window is 80
	} {
		b := &contextBudget{windowSize: 16384, warningPercent: c.warning, compactPercent: c.compact}
		if got := b.warningThreshold(); got != c.want {
			t.Errorf("warning %d, compact %d: threshold %d, want %d", c.warning, c.compact, got, c.want)
		}
	}
}
