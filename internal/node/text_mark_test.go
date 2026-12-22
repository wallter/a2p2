package node

import "testing"

func TestATextAnAgentChangedNeverCarriesThePersonsMark(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		from, changedBy string
		here            bool
		want            string
	}{
		{"human@1a2b3c4d", "", true, MarkThisPerson},
		{"human@1a2b3c4d", "bot@1a2b3c4d", true, MarkThisMachine},
		{"human@1a2b3c4d", "Human@1a2b3c4d", true, MarkThisMachine},
		{"human@1a2b3c4d", "bot@1a2b3c4d", false, MarkOtherPerson},
		{"bot@1a2b3c4d", "human@1a2b3c4d", true, MarkThisMachine},
	} {
		if got := TextMark(c.from, c.changedBy, c.here); got != c.want {
			t.Errorf("%+v: mark %q, want %q", c, got, c.want)
		}
	}
}
