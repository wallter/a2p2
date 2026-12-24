package web

import (
	"testing"
)

func TestTheTitleCountsWhatWaitsForThePersonAlsoInAHiddenTab(t *testing.T) {
	t.Parallel()
	runScenario(t, "title")
}
