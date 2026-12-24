package display

import (
	"testing"
	"time"
)

func TestAgeNamesDaysAndHoursOrHoursAndMinutes(t *testing.T) {
	t.Parallel()
	for d, want := range map[time.Duration]string{
		30 * time.Second: "under 1m", 7 * time.Minute: "7m", 5*time.Hour + 12*time.Minute: "5h 12m",
		51 * time.Hour: "2d 3h", 48 * time.Hour: "2d",
	} {
		if got := Age(d); got != want {
			t.Errorf("%s: %q, want %q", d, got, want)
		}
	}
}
