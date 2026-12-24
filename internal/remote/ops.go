package remote

import "slices"

// Op is one operation that another computer may ask for.
type Op struct {
	Name   string
	Needs  Right
	Fields string // the only arguments a request may hold
}

// Ops is all that another computer can ask of this one. It looks like the
// page's list (internal/web/calls.go) but is one of its own: the page's holds
// decisions that stay with the person at this computer. Not here, and not to
// be added: confirm, room files, settings, permissions, invites, the address
// of the page, the content of files.
//
// A read marks nothing: not seen, and no receipt that a text was shown. An
// answer to a question is a send with reply_to, as on the page.
var Ops = []Op{
	{"status", See, ""},
	{"mail", See, ""},
	{"rooms", See, "room"},
	{"history", See, "room before limit"},
	{"search", See, "match room before limit"},
	{"thread", See, "id after"},
	{"trace", See, "id"},
	{"sessions", See, ""},
	{"agents", See, ""},
	{"requests", See, ""},
	{"send", Write, "room text to reply_to reply_version"},
	{"ack", Write, "id version"},
}

// Find gives the operation of that name.
func Find(name string) (Op, bool) {
	i := slices.IndexFunc(Ops, func(o Op) bool { return o.Name == name })
	if i < 0 {
		return Op{}, false
	}
	return Ops[i], true
}
