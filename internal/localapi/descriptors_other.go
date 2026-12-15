//go:build !linux && !darwin

package localapi

func openFiles() *OpenFiles { return nil }
