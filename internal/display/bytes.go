package display

import (
	"fmt"
	"strconv"
)

var byteUnits = [...]string{"KiB", "MiB", "GiB"}

func scaleBytes(n int64) (float64, string) {
	v, u := float64(n)/1024, 0
	for v >= 1024 && u < len(byteUnits)-1 {
		v, u = v/1024, u+1
	}
	return v, byteUnits[u]
}

func FormatBytes(n int64) string {
	if n < 1024 {
		return strconv.FormatInt(n, 10) + " bytes"
	}
	v, unit := scaleBytes(n)
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d %s", int64(v), unit)
	}
	return fmt.Sprintf("%.1f %s", v, unit)
}

func FormatBytesDetailed(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d bytes", n)
	}
	v, unit := scaleBytes(n)
	return fmt.Sprintf("%.1f %s (%d bytes)", v, unit, n)
}
