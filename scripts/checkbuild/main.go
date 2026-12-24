// Command checkbuild inspects a freshly built a2p2 without running the
// target binary. Use it on our own build output before writing SHA256SUMS.
package main

import (
	"debug/buildinfo"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"fmt"
	"os"
	"strings"
)

func check(target, path string) error {
	system, arch, ok := strings.Cut(target, "/")
	if !ok || (arch != "amd64" && arch != "arm64") {
		return fmt.Errorf("unsupported target %q", target)
	}
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return err
	}
	if info.Path != "github.com/wallter/a2p2/cmd/a2p2" {
		return fmt.Errorf("unexpected main package %q", info.Path)
	}
	if err := checkStamp(info); err != nil {
		return err
	}
	settings := map[string]string{}
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	for _, s := range []struct{ key, want string }{
		{"GOOS", system}, {"GOARCH", arch}, {"CGO_ENABLED", "0"}, {"-trimpath", "true"},
	} {
		if got := settings[s.key]; got != s.want {
			return fmt.Errorf("want %s=%s, got %q", s.key, s.want, got)
		}
	}
	switch system {
	case "linux":
		f, err := elf.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		if f.Machine != map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}[arch] {
			return fmt.Errorf("unexpected ELF machine %s", f.Machine)
		}
		return checkELF(f.Progs)
	case "darwin":
		f, err := macho.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		if f.Cpu != map[string]macho.Cpu{"amd64": macho.CpuAmd64, "arm64": macho.CpuArm64}[arch] {
			return fmt.Errorf("unexpected Mach-O CPU %s", f.Cpu)
		}
		libs, err := f.ImportedLibraries()
		if err != nil {
			return err
		}
		return checkMacImports(libs)
	case "windows":
		f, err := pe.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		if f.Machine != map[string]uint16{"amd64": pe.IMAGE_FILE_MACHINE_AMD64, "arm64": pe.IMAGE_FILE_MACHINE_ARM64}[arch] {
			return fmt.Errorf("unexpected PE machine %#x", f.Machine)
		}
		// debug/pe.ImportedLibraries is a stub. ImportedSymbols reports
		// function:dll for the named imports emitted by the Go linker.
		symbols, err := f.ImportedSymbols()
		if err != nil {
			return err
		}
		return checkWindowsImports(symbols)
	default:
		return fmt.Errorf("unsupported target %q", target)
	}
}

// checkStamp refuses a release binary stamped as built from a changed tree:
// nobody could rebuild it from the tag. make release passes -buildvcs=false.
func checkStamp(info *buildinfo.BuildInfo) error {
	if strings.HasSuffix(info.Main.Version, "+dirty") {
		return fmt.Errorf("dirty module version %q", info.Main.Version)
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.modified" && s.Value == "true" {
			return fmt.Errorf("built from a modified tree (vcs.modified=true)")
		}
	}
	return nil
}

func checkELF(progs []*elf.Prog) error {
	load := false
	for _, p := range progs {
		switch p.Type {
		case elf.PT_INTERP, elf.PT_DYNAMIC:
			return fmt.Errorf("expected static ELF, found %s", p.Type)
		case elf.PT_LOAD:
			load = true
		}
	}
	if !load {
		return fmt.Errorf("missing ELF load segment")
	}
	return nil
}

func checkMacImports(libs []string) error {
	if len(libs) == 0 {
		return fmt.Errorf("missing Mach-O imports")
	}
	for _, lib := range libs {
		switch lib {
		case "/usr/lib/libSystem.B.dylib", "/usr/lib/libresolv.9.dylib",
			"/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation",
			"/System/Library/Frameworks/Security.framework/Versions/A/Security":
		default:
			return fmt.Errorf("unexpected Mach-O import %q", lib)
		}
	}
	return nil
}

func checkWindowsImports(symbols []string) error {
	if len(symbols) == 0 {
		return fmt.Errorf("missing PE imports")
	}
	for _, s := range symbols {
		_, dll, _ := strings.Cut(s, ":")
		if !strings.EqualFold(dll, "kernel32.dll") {
			return fmt.Errorf("unexpected PE import %q", s)
		}
	}
	return nil
}

func main() {
	args := os.Args[1:]
	if len(args) == 0 || len(args)%2 != 0 {
		fmt.Fprintln(os.Stderr, "usage: checkbuild GOOS/GOARCH BINARY [...]")
		os.Exit(2)
	}
	for len(args) > 0 {
		target, path := args[0], args[1]
		if err := check(target, path); err != nil {
			fmt.Fprintf(os.Stderr, "checkbuild: %s (%s): %v\n", path, target, err)
			os.Exit(1)
		}
		fmt.Printf("checkbuild: %s passed\n", target)
		args = args[2:]
	}
}
