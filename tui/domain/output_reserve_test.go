package domain

import "testing"

func TestOutputReservePromptCap(t *testing.T) {
	for name, tc := range map[string]struct {
		built          ContextWindow
		output, margin int
		window         ContextWindow
		want           int
	}{
		"1M of issue 323":            {1 << 20, 16384, 8192, 1 << 20, 1_024_000},
		"1M, derived margin":         {1 << 20, 16384, 0, 1 << 20, 1_024_000},
		"128K":                       {131072, 8192, 0, 131072, 120832},
		"32K":                        {32768, 4096, 0, 32768, 28160},
		"a smaller served window":    {1 << 20, 16384, 8192, 131072, 106496},
		"a window under the reserve": {1 << 20, 65536, 8192, 32768, 8192},
	} {
		reserve, err := NewOutputReserve(tc.built, tc.output, tc.margin)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := reserve.PromptCap(tc.window); got != tc.want {
			t.Errorf("%s: cap %d, want %d", name, got, tc.want)
		}
	}
	// Nothing known about the replies: three quarters, as before.
	if got := (OutputReserve{}).PromptCap(1 << 20); got != 786432 {
		t.Fatalf("fallback cap %d", got)
	}
}

func TestOutputReserveRefusesWhatLeavesNoPrompt(t *testing.T) {
	for _, tc := range []struct{ output, margin int }{{0, 0}, {255, 0}, {4096, -1}, {30000, 0}, {4096, 24576}} {
		if _, err := NewOutputReserve(32768, tc.output, tc.margin); err == nil {
			t.Errorf("output %d margin %d accepted", tc.output, tc.margin)
		}
	}
}
