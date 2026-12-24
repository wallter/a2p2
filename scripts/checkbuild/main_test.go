package main

import (
	"debug/buildinfo"
	"debug/elf"
	"runtime/debug"
	"testing"
)

func TestAReleaseBinaryStampedAsModifiedIsRefused(t *testing.T) {
	if err := checkStamp(&buildinfo.BuildInfo{Main: debug.Module{Version: "(devel)"}}); err != nil {
		t.Fatalf("a build without a stamp: %v", err)
	}
	for _, info := range []*buildinfo.BuildInfo{
		{Main: debug.Module{Version: "v1.2.3+dirty"}},
		{Settings: []debug.BuildSetting{{Key: "vcs.modified", Value: "true"}}},
	} {
		if checkStamp(info) == nil {
			t.Fatalf("accepted %+v", info)
		}
	}
}

func TestLinuxReleaseNeedsNoDynamicLoader(t *testing.T) {
	load := &elf.Prog{ProgHeader: elf.ProgHeader{Type: elf.PT_LOAD}}
	if err := checkELF([]*elf.Prog{load}); err != nil {
		t.Fatal(err)
	}
	if checkELF(nil) == nil {
		t.Error("accepted empty program table")
	}
	for _, typ := range []elf.ProgType{elf.PT_INTERP, elf.PT_DYNAMIC} {
		if checkELF([]*elf.Prog{load, {ProgHeader: elf.ProgHeader{Type: typ}}}) == nil {
			t.Errorf("accepted %s", typ)
		}
	}
}

func TestPlatformImportsNeedReviewWhenTheyChange(t *testing.T) {
	for _, tc := range []struct {
		name         string
		check        func([]string) error
		known, extra string
	}{
		{"darwin", checkMacImports, "/usr/lib/libSystem.B.dylib", "/usr/local/lib/new.dylib"},
		{"windows", checkWindowsImports, "ExitProcess:KERNEL32.dll", "AnotherFunction:other.dll"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.check([]string{tc.known}); err != nil {
				t.Fatal(err)
			}
			if tc.check(nil) == nil {
				t.Error("accepted empty imports")
			}
			if tc.check([]string{tc.known, tc.extra}) == nil {
				t.Errorf("accepted %s", tc.extra)
			}
		})
	}
}
