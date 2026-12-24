package node

import (
	"errors"
	"fmt"
	"testing"

	"github.com/wallter/a2p2/internal/wire"
)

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
