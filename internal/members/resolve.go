package members

// This file holds the public Resolve and its vocabulary — Effect, State
// and Permission — and the entry validation; the graph, the state
// computation, the votes and the permissions are in the resolve_*.go
// files, named for what they compute.

import (
	"strings"
)

// Effect says whether an entry changed anything and, if not, why (A4).
type Effect struct {
	Applied bool
	Reason  string
}

// Reasons an entry can have no effect. They are shown to people, so they
// are plain sentences.
const (
	ReasonBadID         = "its id does not match its content"
	ReasonMalformed     = "it is malformed"
	ReasonMissingParent = "an entry it says it had seen is missing"
	ReasonBadChain      = "its previous entry is not its author's previous entry"
	ReasonOtherCreate   = "a create entry other than the room's own"
	ReasonOtherRoom     = "it is signed for another room"
	ReasonNotVerified   = "it is not a verified entry"
	// Machine only.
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

// State is what a set of entries means: who is a member, who is an admin,
// and for every entry whether it had an effect.
type State struct {
	Members []string
	Admins  []string
	// Admitted lists every machine that has ever had an effective
	// admission in this set: the creator, and every target of an add or
	// admin grant that took effect, even if a later removal undid it.
	Admitted []string
	// Permissions gives, for each current member, its history permission.
	Permissions map[string]Permission
	Effects     map[string]Effect

	members, admins map[string]bool
	// removedBy is, per machine, the ids of the removals of it that took
	// effect, joined. Two removal votes for an admin combine only if their
	// authors had seen the same removals of it, so an old vote cannot be
	// reused after the machine was added back.
	removedBy map[string]string
	// unseen is, per machine, one set per removal of it that took effect:
	// the ids of its own entries that had not seen that removal complete
	// (graph.seesEvent: enough votes for its quorum, a fork counting as the
	// target's own vote). A fork by the machine is settled by a removal
	// both its entries are in the set of (Machine.settle).
	unseen map[string][]map[string]bool
}

// Permission is a member's current history permission (PROTOCOL section
// 3). It comes from the effective grants of its current membership period:
// the adds, and the admin grants that admitted it (its target was not a
// member in the signer's view), that had seen every removal of it that
// counts. Promoting an existing member changes nothing.
//
// All means it may read every earlier record: every one of those grants
// has history. Otherwise From is the union, per author, of the heads of
// the grants without history: a record by that author at or before one of
// its heads is hidden. The union is the more restrictive of the grants.
// The caller decides "at or before" over records; a head it does not hold,
// or cannot relate, hides everything by that author (fail closed). Closed
// means no grant of the current period is known (the member's only
// admission had no effect and it is a member through a later promotion):
// it may read no earlier record. The creator, never removed, has All.
type Permission struct {
	All    bool
	Closed bool
	From   map[string][]string
	Grants []string // ids of the grants, sorted
}

// Hidden reports whether a record by author, with id rec, is hidden from
// the member: it is at or before one of the member's heads for that
// author. atOrBefore(head, rec) is the caller's relation over records
// (through prev and links) and whether it could decide it; a head it does
// not hold, or cannot relate, hides everything by that author (fail
// closed). A Closed permission hides everything.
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

// ruleSet is the one rule set, with the entry id function. While the room
// has one admin (as seen by the author) that admin alone may change the
// admin set; with more, two distinct admins must sign matching entries (T9).
// A removal is a member removal (one admin is enough) or an admin removal
// (needs the threshold); it is an admin removal also when the target has
// been made an admin concurrently.
type ruleSet struct {
	// id is the entry id function: the model hash when nil (the tests),
	// the signed-bytes id for entries from internal/core (the daemon).
	// Machine.receive and validate both check ids with it.
	id func(entry) string
}

// idOf returns e's id as r's id function computes it.
func (r ruleSet) idOf(e entry) string {
	if r.id == nil {
		return e.hash()
	}
	return r.id(e)
}

// final is the rule set of the model and, with the signed-bytes id, of the
// daemon.
var final = ruleSet{}

// Resolve applies the final rules. It is a pure function of the set of
// entries: order and duplicates in the slice do not matter.
func resolveSet(entries []entry) State { return final.resolve(entries) }

// Resolve computes the state of a room from a set of entries.
// The room's create is the set's only create entry; a set with several
// has no room (ReasonNoRoot): use ResolveRoom, which names it.
func (r ruleSet) resolve(entries []entry) State {
	return r.resolveShared(entries, map[string]*State{}, "")
}

// ResolveRoom computes the state of the room whose create entry is root.
// Every other create entry has no effect (ReasonOtherCreate), and neither
// has anything that depends on one. This is what a machine uses: it is
// pinned to its room's create.
func (r ruleSet) resolveRoom(root string, entries []entry) State {
	return r.resolveShared(entries, map[string]*State{}, root)
}

// resolveShared is Resolve with a cache of whole-set states, which the
// exhaustive tests share across calls: the state of a causally closed set
// depends only on its entries.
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

// validate checks each entry's form and chain and keeps the valid ones.
// Every entry it drops gets a reason.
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
	// An entry is valid if every entry it had seen is valid and its previous
	// entry is its author's previous entry.
	valid := map[string]entry{}
	done := map[string]bool{}
	var check func(id string) bool
	check = func(id string) bool {
		if done[id] {
			_, ok := valid[id]
			return ok
		}
		done[id] = true // also stops a cycle, which only forged ids can make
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
