//go:build bench

package node

import "time"

func BenchOnScan(s *Surface, f func(rooms int, began time.Time)) { s.scanned = f }
