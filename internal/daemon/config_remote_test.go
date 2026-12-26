package daemon

import (
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
)

var otherComputer = strings.Repeat("ab", 32)

func TestABadRemoteEntryStopsTheDaemonAndSaysWhy(t *testing.T) {
	t.Parallel()
	entry := func(computer, may, until string) string {
		return `{"computer":"` + computer + `","may":` + may + `,"until":"` + until + `"}`
	}
	good := entry(otherComputer, `["see","write"]`, "2027-03-31")
	for body, want := range map[string]string{
		entry("ab12", `["see"]`, "2027-03-31"):                     "full id",
		entry(otherComputer, `[]`, "2027-03-31"):                   `"see" is missing`,
		entry(otherComputer, `["write"]`, "2027-03-31"):            `"see" is missing`,
		entry(otherComputer, `["see","everything"]`, "2027-03-31"): `"everything" is not a right`,
		entry(otherComputer, `["see"]`, "31 March"):                `"until" must be a date`,
		`{"computer":"` + otherComputer + `","may":["see"]}`:       `"until" must be a date`,
		good + "," + good: "listed twice",
		`{"computer":"` + otherComputer + `","may":["see"],"for":"90d"}`: `"for" is not a config key`,
	} {
		_, err := LoadConfig(writeConfig(t, `{"remote":[`+body+`]}`))
		if err == nil || !strings.Contains(err.Error(), "config.json") || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", body, err, want)
		}
	}
	for _, ok := range []string{good, entry(otherComputer, `["see","approve"]`, "2027-03-31"), entry(strings.ToUpper(otherComputer), `["see"]`, "2020-01-01")} {
		if _, err := LoadConfig(writeConfig(t, `{"remote":[`+ok+`]}`)); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
}

func TestAnEntryCountsUntilTheEndOfItsDay(t *testing.T) {
	t.Parallel()
	gs, err := remoteGrants([]RemoteEntry{{Computer: otherComputer, May: []string{"see"}, Until: "2027-03-31"}})
	if err != nil || len(gs) != 1 || !gs[0].Until.Equal(time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("%+v %v", gs, err)
	}
}

func TestAnEntryOfTheConfigFileStaysStoppedAcrossARestartOfTheDaemon(t *testing.T) {
	t.Parallel()
	m := newMachineWith(t, "server", func(home string) {
		if err := SaveConfig(home, Config{Name: "server", UI: "127.0.0.1:0",
			Remote: []RemoteEntry{{Computer: otherComputer, May: []string{"see", "write"}, Until: "2090-03-31"}}}); err != nil {
			t.Fatal(err)
		}
	})
	list := func() []localapi.Permission {
		return call[localapi.PermissionsResp](m, "allow/list", localapi.Empty{}).Permissions
	}
	ps := list()
	if len(ps) != 1 || !ps[0].Open || !strings.Contains(ps[0].Title, "until "+time.Date(2090, 4, 1, 0, 0, 0, 0, time.UTC).Local().Format("2 January 2006, 15:04 MST")) ||
		!strings.Contains(strings.Join(ps[0].Lines, "\n"), "not in effect: it shares no room") {
		t.Fatalf("%+v", ps)
	}
	if got := call[localapi.PermissionsResp](m, "allow/stop", localapi.AllowStopReq{ID: ps[0].ID}); len(got.Permissions) != 1 {
		t.Fatalf("stopped %+v", got)
	}
	m.stop()
	m.start()
	if ps = list(); len(ps) != 1 || ps[0].Open {
		t.Fatalf("the entry gives again what the person stopped: %+v", ps)
	}
}
