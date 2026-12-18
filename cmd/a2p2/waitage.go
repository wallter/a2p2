package main

import (
	"fmt"
	"time"
)

func ageText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "under 1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return unitPair(int(d/time.Hour), "h", int(d%time.Hour/time.Minute), "m")
	}
	return unitPair(int(d/(24*time.Hour)), "d", int(d%(24*time.Hour)/time.Hour), "h")
}

func unitPair(a int, au string, b int, bu string) string {
	if b == 0 {
		return fmt.Sprintf("%d%s", a, au)
	}
	return fmt.Sprintf("%d%s %d%s", a, au, b, bu)
}

func oldestAge(stamp string, now time.Time) (string, time.Time) {
	t, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return "", time.Time{}
	}
	return ageText(max(0, now.Sub(t))), t
}
