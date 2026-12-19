package display

import "testing"

func TestFormatBytesMatchesCompactAndDetailedForms(t *testing.T) {
	for _, tc := range []struct {
		n        int64
		compact  string
		detailed string
	}{
		{0, "0 bytes", "0 bytes"},
		{1023, "1023 bytes", "1023 bytes"},
		{1024, "1 KiB", "1.0 KiB (1024 bytes)"},
		{1536, "1.5 KiB", "1.5 KiB (1536 bytes)"},
		{1024 * 1024, "1 MiB", "1.0 MiB (1048576 bytes)"},
		{3 * 1024 * 1024 / 2, "1.5 MiB", "1.5 MiB (1572864 bytes)"},
		{2 * 1024 * 1024 * 1024, "2 GiB", "2.0 GiB (2147483648 bytes)"},
	} {
		if got := FormatBytes(tc.n); got != tc.compact {
			t.Errorf("FormatBytes(%d) = %q, want %q", tc.n, got, tc.compact)
		}
		if got := FormatBytesDetailed(tc.n); got != tc.detailed {
			t.Errorf("FormatBytesDetailed(%d) = %q, want %q", tc.n, got, tc.detailed)
		}
	}
}
