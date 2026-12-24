package localapi

import (
	"github.com/wallter/a2p2/internal/node"
)

type (
	RegisterReq struct {
		Harness string `json:"harness"`
		Label   string `json:"label,omitempty"`
		Cwd     string `json:"cwd,omitempty"`
		// Shell asks for the agent of the folder Cwd (D200).
		Shell bool `json:"shell,omitempty"`

		Session Session `json:"session,omitzero"`
		// NameSession gives the label to the session too.
		NameSession bool `json:"name_session,omitempty"`

		Unattended string `json:"unattended,omitempty"`
	}

	RegisterResp = node.Registered

	Session = node.Session

	SessionName = node.SessionName

	LevelReq struct {
		Agent string `json:"agent"`
		Room  string `json:"room,omitempty"`
		Level string `json:"level,omitempty"`
	}

	RoomLevel struct {
		Room      string `json:"room"`
		RoomLabel string `json:"room_label"`
		Level     string `json:"level"`
	}

	LevelResp struct {
		Levels []RoomLevel `json:"levels"`
		// NewRooms is the level a room this machine gets later starts at.
		NewRooms string `json:"new_rooms,omitempty"`
	}

	IdentityReq struct {
		Agent string `json:"agent,omitempty"`
		Label string `json:"label,omitempty"`
	}

	IdentityResp struct {
		node.AgentIdentity
		Version string `json:"version,omitempty"`
	}
)

func roomLevelsOf(ls []node.RoomLevel) []RoomLevel {
	if ls == nil {
		return nil
	}
	out := make([]RoomLevel, 0, len(ls))
	for _, l := range ls {
		out = append(out, RoomLevel{Room: l.Room, RoomLabel: l.Label, Level: l.Level})
	}
	return out
}
