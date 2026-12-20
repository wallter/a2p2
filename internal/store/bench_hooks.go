//go:build bench

package store

import "time"

func BenchOnTx(s *Store, f func(write bool, began time.Time)) {
	if f == nil {
		s.txHook.Store(nil)
		return
	}
	s.txHook.Store(&f)
}
