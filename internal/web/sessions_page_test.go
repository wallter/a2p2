package web

import "testing"

func TestTheOpenSessionsAreAskedForOnlyInView(t *testing.T) {
	t.Parallel()
	runScenario(t, "sessions")
}

func TestAPromptIsAllowedOnlyByAClickBelowItsWholeText(t *testing.T) {
	t.Parallel()
	runScenario(t, "prompts")
}
