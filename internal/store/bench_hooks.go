//go:build bench

package store

import "time"

func BenchOnTx(f func(write bool, began time.Time)) { txHook = f }
