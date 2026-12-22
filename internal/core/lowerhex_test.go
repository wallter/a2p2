package core

import "testing"

func TestIsLowerHexAcceptsOnlyLowercaseHexAndIsRoomIDOnlyRoomsWithThePrefix(t *testing.T) {
	t.Parallel()
	for s, want := range map[string]bool{"": true, "0af9": true, "0AF9": false, "0g": false, "a b": false} {
		if IsLowerHex(s) != want {
			t.Errorf("IsLowerHex(%q) = %v", s, !want)
		}
	}
	room := "r_" + "0123456789abcdef0123456789abcdef"
	for s, want := range map[string]bool{room: true, "local": false, "r_" + "0123456789ABCDEF0123456789abcdef": false, room[:10]: false, "x_" + room[2:]: false} {
		if IsRoomID(s) != want {
			t.Errorf("IsRoomID(%q) = %v", s, !want)
		}
	}
}
