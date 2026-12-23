package core

import "testing"

func TestParseRate(t *testing.T) {
	for input, want := range map[string]int64{"1.5 MiB/s": 1572864, "500 KiB/s": 512000, "8 Mbps": 1000000, "4MiB": 4 << 20, "0": 0, "128": 128, "1,024 KiB": 1048576} {
		if got, err := ParseRate(input); err != nil || got != want {
			t.Errorf("%s: %d %v", input, got, err)
		}
	}
	for _, input := range []string{"-2", "1", "NaN", "1e99", "0.001 B", "99999999999999999999999 Mbps", "123oops", "1e-999 Mbps", "1,5 MiB/s"} {
		if _, err := ParseRate(input); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
}
