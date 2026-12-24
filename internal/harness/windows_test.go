package harness

import (
	"reflect"
	"strings"
	"testing"
)

func TestInstallIsNotSupportedOnWindows(t *testing.T) {
	old := goos
	goos = "windows"
	defer func() { goos = old }()
	for _, name := range Names {
		o, r := setup(t)
		before := tree(t, o.HomeDir)
		if _, err := Install(name, o); err == nil || !strings.Contains(err.Error(), "not supported on Windows") {
			t.Errorf("%s: %v", name, err)
		}
		if len(r.calls) != 0 {
			t.Errorf("%s: ran the harness CLI %v", name, r.calls)
		}
		if after := tree(t, o.HomeDir); !reflect.DeepEqual(after, before) {
			t.Errorf("%s: wrote something: %v", name, after)
		}
	}
}

func TestUninstallIsNotSupportedOnWindows(t *testing.T) {
	old := goos
	goos = "windows"
	defer func() { goos = old }()
	for _, name := range Names {
		o, r := setup(t)
		seed(t, name, o)
		before := tree(t, o.HomeDir)
		if _, err := Uninstall(name, o); err == nil || !strings.Contains(err.Error(), "not supported on Windows") {
			t.Errorf("%s: %v", name, err)
		}
		if len(r.calls) != 0 {
			t.Errorf("%s: ran the harness CLI %v", name, r.calls)
		}
		if after := tree(t, o.HomeDir); !reflect.DeepEqual(after, before) {
			t.Errorf("%s: wrote something: %v", name, after)
		}
	}
}

func TestDoctorIsNotSupportedOnWindows(t *testing.T) {
	old := goos
	goos = "windows"
	defer func() { goos = old }()
	o, _ := setup(t)
	checks := Doctor(o)
	if len(checks) != 1 {
		t.Fatalf("checks %v", checks)
	}
	c := checks[0]
	if !c.OK || !strings.Contains(c.Info, "not supported on Windows") {
		t.Errorf("the one line: %+v", c)
	}
}
