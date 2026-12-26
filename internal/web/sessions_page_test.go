package web

import "testing"

func TestTheOpenSessionsAreAskedForOnlyInView(t *testing.T) {
	t.Parallel()
	runScenario(t, "sessions")
}

func TestAPromptIsAllowedOnlyOnPurposeBelowItsWholeText(t *testing.T) {
	t.Parallel()
	runScenario(t, "prompts")
}

func TestACallWithoutAnAnswerEndsAndEveryAlertIsDrawn(t *testing.T) {
	t.Parallel()
	runScenario(t, "silent")
}
