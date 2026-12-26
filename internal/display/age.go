package display

import (
	"fmt"
	"time"
)

// Age is how long something took or is ago, in at most two units.
func Age(d time.Duration) string {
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

// DateTime is a moment in the time of this computer, as a person reads it. It
// names the zone: the reader may be at another computer.
func DateTime(t time.Time) string { return t.Local().Format("2 January 2006, 15:04 MST") }
