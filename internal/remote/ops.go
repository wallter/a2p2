package remote

import "slices"

// Op is one operation that another computer may ask for.
type Op struct {
	Name   string
	Needs  Right
	Fields string // the only arguments a request may hold
	Acts   bool   // it does something: the page asks with POST, and the log has each
}

// Ops is all that another computer can ask of this one. It looks like the
// page's list (internal/web/calls.go) but is one of its own: the page's holds
// decisions that stay with the person at this computer. Not here, and not to
// be added: confirm, room files, settings, permissions, invites, the address
// of the page, the content of files.
//
// A read marks nothing: not seen, and no receipt that a text was shown. An
// answer to a question is a send with reply_to, as on the page; answer is for a
// permission prompt.
var Ops = []Op{
	{"status", See, "", false},
	{"mail", See, "", false},
	{"rooms", See, "room", false},
	{"history", See, "room before limit", false},
	{"search", See, "match room before limit", false},
	{"thread", See, "id after", false},
	{"trace", See, "id", false},
	{"sessions", See, "", false},
	{"agents", See, "", false},
	{"requests", See, "", false},
	{"send", Write, "room text to reply_to reply_version", true},
	{"ack", Write, "id version", true},
	{"prompts", Approve, "", false},
	{"answer", Approve, "id hash verdict", true},
}

// Find gives the operation of that name.
func Find(name string) (Op, bool) {
	i := slices.IndexFunc(Ops, func(o Op) bool { return o.Name == name })
	if i < 0 {
		return Op{}, false
	}
	return Ops[i], true
}
