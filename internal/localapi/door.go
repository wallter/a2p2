package localapi

import (
	"context"

	"github.com/wallter/a2p2/internal/grants"
	"github.com/wallter/a2p2/internal/node"
)

type (
	// DoorReq opens or closes the door for a phone, or with an empty Set only
	// asks about it.
	DoorReq struct {
		Set    string `json:"set,omitempty"` // on or off
		Origin string `json:"origin,omitempty"`
		Owner  string `json:"owner,omitempty"`
	}
	// DoorResp is the state of the door. refused holds words of whoever was refused.
	DoorResp struct {
		On        bool   `json:"on"`
		Origin    string `json:"origin,omitempty"`
		Owner     string `json:"owner,omitempty"`
		Listen    string `json:"listen,omitempty"`
		Fault     string `json:"fault,omitempty"` // on, but not open
		Devices   int    `json:"devices"`         // signed in
		Refused   string `json:"refused,omitempty"`
		RefusedAt string `json:"refused_at,omitempty"`
	}

	// StatusDoor is what status says of a door that is on.
	StatusDoor struct {
		Origin  string `json:"origin"`
		Listen  string `json:"listen"`
		Devices int    `json:"devices"`
		Fault   string `json:"fault,omitempty"`
	}

	// Door is the door of the daemon (package door). Two functions and no
	// interface: with one, deadcode counts every method of package node as used.
	Door struct {
		Set    func(context.Context, grants.Door) error
		Status func(context.Context) (DoorResp, error)
	}
)

// forStatus is nil if there is no door or it is off.
func (d Door) forStatus(ctx context.Context) (*StatusDoor, error) {
	if d.Status == nil {
		return nil, nil
	}
	st, err := d.Status(ctx)
	if err != nil || !st.On {
		return nil, err
	}
	return &StatusDoor{Origin: st.Origin, Listen: st.Listen, Devices: st.Devices, Fault: st.Fault}, nil
}

func doorRoute(calls CallTable, d Door) {
	handle(calls, "remote/door", func(ctx context.Context, r DoorReq) (DoorResp, error) {
		var set grants.Door
		var err error
		switch r.Set {
		case "":
			return d.Status(ctx)
		case node.NetworkOn:
			set, err = grants.CheckDoor(r.Origin, r.Owner)
		case node.NetworkOff:
		default:
			err = userErr("the door is on or off")
		}
		if err == nil {
			err = d.Set(ctx, set)
		}
		if err != nil {
			return DoorResp{}, err
		}
		return d.Status(ctx)
	})
}
