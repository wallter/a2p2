package mcpshim

// The shapes results share: a room, a notice and a person, and the JSON
// helpers every result is written with.

import (
	"github.com/wallter/a2p2/internal/localapi"
)

// The messages of results and their helpers are shared with the daemon,
// which measures the inbox result it pages (localapi/toolview.go, D70).
type (
	roomRef  = localapi.ToolRoom
	levelOut = localapi.ToolLevel
	inboxOut = localapi.ToolInbox
)

const (
	notice      = localapi.ToolNotice
	personYours = localapi.PersonYours
	personOther = localapi.PersonOther
	personNot   = localapi.PersonNot
)

func jsonOut(v any) (string, error)                   { return localapi.ToolJSON(v) }
func clip(s string, n int) string                     { return localapi.Clip(s, n) }
func line(s string, n int) string                     { return localapi.ToolLine(s, n) }
func lines(ss []string) []string                      { return localapi.ToolLines(ss) }
func person(from string, here bool) string            { return localapi.ToolPerson(from, here) }
func view(es []localapi.Entry, local string) inboxOut { return localapi.ToolView(es, local) }

// Field names shared by every result: a machine is "machine" (its short
// id, or its full key with id_shared when another machine known here has
// the same short id) and "machine_name"; a room is "room" (its id) and
// "room_label", with local true only for this machine's own room
// (roomRef). The daemon shows no other room as "local", and gives two
// rooms that read alike "#" and the start of their ids.

// ref is room id with its label as a result shows it.
func ref(id, label, local string) roomRef {
	return roomRef{Room: id, Label: line(label, 0), Local: id != "" && id == local}
}
