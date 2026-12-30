package localapi

import (
	"github.com/wallter/a2p2/internal/node"
)

type (
	FetchReq struct {
		Agent   string `json:"agent"`
		Room    string `json:"room,omitempty"`
		SHA384  string `json:"sha384"`
		Message string `json:"message,omitempty"`
		WaitMS  int64  `json:"wait_ms,omitempty"`
	}

	FetchResp struct {
		FromShared *bool    `json:"from_shared,omitempty"`
		State      string   `json:"state"`
		Message    string   `json:"message,omitempty"`
		Name       string   `json:"name,omitempty"`
		Path       string   `json:"path,omitempty"`
		Size       int64    `json:"size"`
		Have       int64    `json:"have,omitempty"`
		From       string   `json:"from,omitempty"`
		Reason     string   `json:"reason,omitempty"`
		Holders    []Holder `json:"holders,omitempty"`
	}

	Holder = node.FetchHolder

	RoomFilesReq struct {
		Room string `json:"room"`
		Mode string `json:"mode,omitempty"`
		Ask  *bool  `json:"ask,omitempty"`
	}

	RoomFiles struct {
		Mode   string `json:"mode"`
		Held   int64  `json:"held"`
		Budget int64  `json:"budget"`

		Ask bool `json:"ask"`
	}

	FilesUsage struct {
		Held    int64 `json:"held"`
		Budget  int64 `json:"budget"`
		Unknown int64 `json:"unknown,omitempty"`

		UnknownBytes int64 `json:"unknown_bytes,omitempty"`
	}
)

func FetchOf(r node.FetchResult) FetchResp {
	out := FetchResp{State: r.State, Message: r.Message, Name: r.Name, Path: r.Path, Size: r.Size,
		Have: r.Have, From: r.From, FromShared: r.FromShared, Reason: r.Reason, Holders: r.Holders}
	return out
}

func (r FetchResp) Advice() string {
	switch r.State {
	case node.FetchFetching:
		return "Download in progress. Fetch again later for the path."
	case node.FetchPartial:
		return "Only part of the file is here. Fetch again later."
	case node.FetchComing:
		return "Waiting for a copy. Fetch again later."
	case node.FetchUnavailable:
		return "No copy available now. Check with the sender."
	case node.FetchGone:
		if r.Reason == "withdrawn" || r.Reason == "expired" {
			return "The message no longer offers this file. Stop retrying."
		}
		return "Check the latest message before fetching again."
	case node.FetchTooLarge:
		return "Check room and machine file budgets with a2p2 status --all. See a2p2 help files for recovery."
	}
	return ""
}

func RoomFilesOf(v node.RoomFilesView) RoomFiles {
	return RoomFiles{Mode: v.Mode, Held: v.Held, Budget: v.Budget, Ask: v.Ask}
}
