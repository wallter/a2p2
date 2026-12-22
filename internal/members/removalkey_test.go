package members

import "testing"

func TestRemovalGroupIDIs32BytesOfSHA384(t *testing.T) {
	t.Parallel()
	for k, want := range map[string]string{
		"a|1": "reef267701c50f099059aeffa00932c8c1eaee91936e640feef2fa5291166608c",
		"a|2": "r02065dc8bbdf8fcf87c3a415a49eb25f94318839d012ad72ab7c74e8257b90fb",
	} {
		if got := removalKey(k); got != want {
			t.Errorf("%q names %q, want %q", k, got, want)
		}
	}
}
