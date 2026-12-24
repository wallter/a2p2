package web

import "testing"

func TestTheOpenSessionsAreAskedForOnlyInView(t *testing.T) {
	t.Parallel()
	runScenario(t, "sessions")
}
