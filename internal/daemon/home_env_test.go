package daemon

import "testing"

func TestARelativeA2P2HomeIsRefusedAndAnAbsoluteOneAccepted(t *testing.T) {
	t.Setenv("A2P2_HOME", "state/here")
	if err := CheckHomeEnv(); err == nil {
		t.Fatal("a relative A2P2_HOME was accepted")
	}
	t.Setenv("A2P2_HOME", t.TempDir())
	if err := CheckHomeEnv(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("A2P2_HOME", "")
	if err := CheckHomeEnv(); err != nil {
		t.Fatal(err)
	}
}
