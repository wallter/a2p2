package core

import "testing"

func TestAMessageIsFYIByItsFirstWordAfterTheNames(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{
		"FYI": true, "FYI the build passed": true, "FYI: done": true, "fyi, done": true, " FYI\ndone": true,
		"FYI。": true, "@everyone FYI: done": true, "@bob @eve@0a1b2c3d FYI done": true,
		"": false, "@everyone": false, "@ FYI": false, "FY": false, "FYIs": false, "FYI2 done": false,
		"done, FYI": false, "@everyone done FYI": false, "no FYI": false,
	} {
		if got := IsFYI(text); got != want {
			t.Errorf("IsFYI(%q) = %v", text, got)
		}
	}
}
