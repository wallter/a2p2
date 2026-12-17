package harness

import (
	"os"
	"strings"
	"testing"
)

func TestInstallNamesABackupOnlyWhenOneWasMade(t *testing.T) {
	for _, name := range hookNames {

		o, _ := setup(t)
		o.Run = fakeCLI(o.HomeDir)
		p := hookPath(name, o)
		rep, err := Install(name, o)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(p + bakSuffix); err == nil {
			t.Fatalf("%s: a backup file exists, the test no longer shows the fault", name)
		}
		if strings.Contains(rep, p+bakSuffix) {
			t.Errorf("%s: install created %s and made no backup, but the report says the file as it was before a2p2 first changed it is kept at %s:\n%s",
				name, p, p+bakSuffix, rep)
		}

		o2, _ := setup(t)
		o2.Run = fakeCLI(o2.HomeDir)
		seed(t, name, o2)
		p2 := hookPath(name, o2)
		rep2, err := Install(name, o2)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(p2 + bakSuffix); err != nil {
			t.Fatalf("%s: existing file: no backup was made", name)
		}
		if !strings.Contains(rep2, p2+bakSuffix) {
			t.Errorf("%s: existing file: the report does not name the backup that is there:\n%s", name, rep2)
		}
	}
}
