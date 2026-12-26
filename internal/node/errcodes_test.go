package node

import (
	"errors"
	"fmt"
	"testing"

	"github.com/wallter/a2p2/internal/wire"
)

func TestARefusalOfAPermissionIsToldInItsOwnWords(t *testing.T) {
	t.Parallel()
	for code, want := range map[string]string{"": ErrorInvalid, GrantNotAllowed: ErrorNotAllowed, GrantNotFound: ErrorNotFound} {
		if ue, ok := AsUserError(fmt.Errorf("allow: %w", &GrantRefusal{Code: code, Msg: "why"})); !ok || ue.CodeOf() != want || ue.Msg != "why" {
			t.Errorf("%q: %+v %v, want the code %s", code, ue, ok, want)
		}
	}
}

func TestARefusedAddressIsToldToAPersonAsNotAllowed(t *testing.T) {
	t.Parallel()
	ue, ok := AsUserError(fmt.Errorf("pull: %w", wire.ErrAddrRefused))
	if !ok || ue.CodeOf() != ErrorNotAllowed || ue.Msg != wire.ErrAddrRefused.Error() {
		t.Errorf("%+v %v, want the refusal with code %s", ue, ok, ErrorNotAllowed)
	}
	if ue, ok := AsUserError(errors.New("disk")); ok {
		t.Errorf("a fault of the machine is told as a refusal: %+v", ue)
	}
}
