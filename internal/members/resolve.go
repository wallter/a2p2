package members

import (
	"strings"
)

type Effect struct {
	Applied bool
	Reason  string
}

const (
	ReasonBadID         = "its id does not match its content"
	ReasonMalformed     = "it is malformed"
	ReasonMissingParent = "an entry it says it had seen is missing"
	ReasonBadChain      = "its previous entry is not its author's previous entry"
	ReasonOtherCreate   = "a create entry other than the room's own"
	ReasonOtherRoom     = "it is signed for another room"
	ReasonNotVerified   = "it is not a verified entry"

	ReasonForkRefused     = "another entry its author signed at this position was accepted first"
	ReasonRefusedParent   = "an entry it had seen was refused as a fork"
	ReasonDroppedHeld     = "too many entries were waiting for entries they had seen; the oldest was dropped"
	ReasonTooManyBranches = "its author signed more entries at this position than a machine keeps"
	ReasonNoAdminGrant    = "it is its author's first entry, and it had seen no grant making its author an admin"
	ReasonInvalidParent   = "an entry it had seen is itself invalid"
	ReasonNoRoot          = "the set does not contain exactly one create entry"
	ReasonNotAdmin        = "its author was not an admin in what it had seen"
	ReasonAlreadyMember   = "the machine was already a member in what its author had seen"
	ReasonAlreadyAdmin    = "the machine was already an admin in what its author had seen"
	ReasonNotMember       = "the machine was not a member in what its author had seen"
	ReasonNeedsSecond     = "changing the admin set needs a matching entry from another admin"
	ReasonAfterCut        = "its author was removed as an admin, and no remover had seen this grant"
	ReasonFork            = "its author signed two different entries at one position, and no removal has settled which one stands"
	ReasonForkBranch      = "its author's admin role rests on entries its target signed at or after a position where the target signed two different entries"
	ReasonAuthorVoid      = "its author's own admin role had no effect"
	ReasonRemovalWins     = "a removal of the same machine that it had not seen takes precedence"
	ReasonSelfVote        = "a machine's vote on its own removal does not count"
)

type State struct {
	Members []string
	Admins  []string

	Admitted []string

	Permissions map[string]Permission
	Effects     map[string]Effect

	members, admins map[string]bool

	removedBy map[string]string

	unseen map[string][]map[string]bool
}

type Permission struct {
	All    bool
	Closed bool
	From   map[string][]string
	Grants []string
}

// SECURITY: a head the caller cannot relate hides everything by that author (fail closed).
func (p Permission) Hidden(author, rec string, atOrBefore func(head, rec string) (yes, known bool)) bool {
	if p.All {
		return false
	}
	if p.Closed {
		return true
	}
	for _, h := range p.From[author] {
		if yes, known := atOrBefore(h, rec); yes || !known {
			return true
		}
	}
	return false
}

type ruleSet struct {
	id func(entry) string
}

func (r ruleSet) idOf(e entry) string {
	if r.id == nil {
		return e.hash()
	}
	return r.id(e)
}

var final = ruleSet{}

func resolveSet(entries []entry) State { return final.resolve(entries) }

func (r ruleSet) resolve(entries []entry) State {
	return r.resolveShared(entries, map[string]*State{}, "")
}

func (r ruleSet) resolveRoom(root string, entries []entry) State {
	return r.resolveShared(entries, map[string]*State{}, root)
}

func (r ruleSet) resolveShared(entries []entry, memo map[string]*State, root string) State {
	effects := map[string]Effect{}
	valid := validate(entries, effects, root, r.idOf)
	key := strings.Join(sortedKeys(valid), ",")
	st, ok := memo[key]
	if !ok {
		st = newGraph(r, valid).top()
		memo[key] = st
	}
	out := *st
	out.Effects = effects
	for id, ef := range st.Effects {
		out.Effects[id] = ef
	}
	return out
}

func validate(entries []entry, eff map[string]Effect, root string, idOf func(entry) string) map[string]entry {
	byID := map[string]entry{}
	rootRoom := roomOf(entries, root)
	for _, e := range entries {
		switch {
		case e.ID != idOf(e):
			eff[e.ID] = Effect{Reason: ReasonBadID}
		case malformed(e):
			eff[e.ID] = Effect{Reason: ReasonMalformed}
		case root != "" && e.Kind == kCreate && e.ID != root:
			eff[e.ID] = Effect{Reason: ReasonOtherCreate}
		case root != "" && e.room != rootRoom:
			eff[e.ID] = Effect{Reason: ReasonOtherRoom}
		default:
			byID[e.ID] = e
		}
	}

	valid := map[string]entry{}
	done := map[string]bool{}
	var check func(id string) bool
	check = func(id string) bool {
		if done[id] {
			_, ok := valid[id]
			return ok
		}
		done[id] = true
		e, ok := byID[id]
		if !ok {
			return false
		}
		for _, p := range e.Parents {
			if !check(p) {
				reason := ReasonInvalidParent
				for _, q := range e.Parents {
					if _, ok := byID[q]; !ok {
						reason = ReasonMissingParent
					}
				}
				eff[id] = Effect{Reason: reason}
				return false
			}
		}
		if e.Prev != "" {
			if p := valid[e.Prev]; p.Author != e.Author || p.Seq != e.Seq-1 {
				eff[id] = Effect{Reason: ReasonBadChain}
				return false
			}
		}
		valid[id] = e
		return true
	}
	for _, id := range sortedKeys(byID) {
		check(id)
	}
	roots := 0
	for _, e := range valid {
		if e.Kind == kCreate {
			roots++
		}
	}
	if roots != 1 {
		for id := range valid {
			eff[id] = Effect{Reason: ReasonNoRoot}
		}
		return map[string]entry{}
	}
	return valid
}

func malformed(e entry) bool {
	if e.Author == "" {
		return true
	}
	if e.Kind == kCreate {
		return e.Seq != 1 || e.Prev != "" || len(e.Parents) != 0 || e.Target != ""
	}
	if e.Kind != kAdd && e.Kind != kRemove && e.Kind != kAdmin {
		return true
	}
	if e.Seq < 1 || (e.Seq == 1) != (e.Prev == "") || e.Target == "" || len(e.Parents) == 0 {
		return true
	}
	seen := map[string]bool{}
	for _, p := range e.Parents {
		if seen[p] {
			return true
		}
		seen[p] = true
	}
	return e.Prev != "" && !seen[e.Prev]
}
