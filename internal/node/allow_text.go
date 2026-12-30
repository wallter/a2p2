package node

import (
	"context"
	"errors"
	"fmt"
	"github.com/wallter/a2p2/internal/display"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func offerText(a store.Allowance, label string, net Network) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Until %s, any agent on this computer may do this without asking you:\n", display.DateTime(a.Expires))
	switch {
	case a.Net != "":
		fmt.Fprintf(&b, "- once, turn networking on: %s\n", NetworkText(Network{State: a.Net, Listen: a.Listen}))
	default:
		fmt.Fprintf(&b, "- nothing about networking, which is %s already\n", net.State)
	}
	if a.Kind == store.AllowJoin {
		b.WriteString("- accept one invite, for one room, as an ordinary member without its earlier messages, only from computer\n")
		fmt.Fprintf(&b, "    %s\n", a.Machines[0])
	} else {
		fmt.Fprintf(&b, "- make invites for room %s (%s), each valid 10 minutes\n", display.Isolate(display.EscapeDisplay(label)), a.Room)
		fmt.Fprintf(&b, "- let in %d %s, as ordinary members without earlier messages: ", a.Places, computers(a.Places))
		if len(a.Machines) == 0 {
			b.WriteString("whichever uses an invite first\n")
		} else {
			b.WriteString("only\n")
		}
		for _, m := range a.Machines {
			fmt.Fprintf(&b, "    %s\n", m)
		}
	}
	b.WriteString("It replaces an earlier permission for the same.")
	if a.Net != "" {
		b.WriteString(" If it ends unused, networking goes back to off.")
	}
	return b.String()
}

func computers(n int) string {
	if n == 1 {
		return "computer"
	}
	return "computers"
}

type AllowanceView struct {
	store.Allowance
	RoomLabel string

	Title string
	Lines []string
}

func (s *Surface) allowanceView(ctx context.Context, a store.Allowance) (AllowanceView, error) {
	v := AllowanceView{Allowance: a}
	if a.Kind == store.AllowRoom {
		lr, err := s.m.st.LogRoom(ctx, a.Room)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return v, err
		}
		v.RoomLabel = s.r.ShownLabel(a.Room, lr.Label)
	}
	v.Title, v.Lines = allowanceText(a, v.RoomLabel)
	return v, nil
}

func allowanceText(a store.Allowance, label string) (title string, lines []string) {
	if a.Kind == store.AllowPair {
		title = "Room sharing with " + short(a.Machines[0])
		if !a.Open() {
			title += " ended " + display.DateTime(a.Ended) + " (" + a.Why + ")"
		} else {
			title += " until stopped"
		}
		lines = append(lines, "Paired "+display.DateTime(a.Created)+" with "+a.Machines[0], "New and existing rooms with retained history, members only.")
		lines = append(lines, fmt.Sprintf("%d invites, %d uses (last %d shown)", a.Invites, a.Used, len(a.LetIn)))
		for _, u := range a.LetIn {
			lines = append(lines, fmt.Sprintf("Room %s at %s, %s", u.Room, display.DateTime(u.At()), allowedBy(a.Created, u.By)))
		}
		if a.Refusals > 0 {
			lines = append(lines, fmt.Sprintf("%d refused, last reason: %s", a.Refusals, display.EscapeDisplay(a.Refusal)))
		}
		return title, lines
	}
	what := "permission to accept one invite"
	if a.Kind == store.AllowRoom {
		what = fmt.Sprintf("permission to let %d %s into room %s", a.Places, computers(a.Places), display.Isolate(display.EscapeDisplay(label)))
	}
	if a.Open() {
		title = fmt.Sprintf("%s, open until %s", what, display.DateTime(a.Expires))
	} else {
		title = fmt.Sprintf("%s, ended %s: %s", what, display.DateTime(a.Ended), a.Why)
	}
	add := func(format string, x ...any) { lines = append(lines, fmt.Sprintf(format, x...)) }
	add("given %s, until %s", display.DateTime(a.Created), display.DateTime(a.Expires))
	switch {
	case len(a.Machines) == 0:
		add("for any computer that has an invite made under it")
	case a.Kind == store.AllowJoin:
		add("only from computer %s", a.Machines[0])
	default:
		add("only for %s %s", computers(len(a.Machines)), strings.Join(a.Machines, ", "))
	}
	if a.Kind == store.AllowRoom {
		add("invites made: %d", a.Invites)
	}
	for _, u := range a.LetIn {
		verb := "let in computer"
		if a.Kind == store.AllowJoin {
			verb = "joined room " + u.Room + " of computer"
		}
		name := ""
		if u.Name != "" {
			name = display.Isolate(display.EscapeDisplay(u.Name)) + ", "
		}
		add("%s %s%s at %s, %s", verb, name, u.Node, display.DateTime(u.At()), allowedBy(a.Created, u.By))
	}
	if len(a.LetIn) == 0 {
		add("not used")
	}
	switch {
	case a.NetRequest != "" && a.NetOff != "":
		add("turned networking on, and off again when it ended unused")
	case a.NetRequest != "" && a.Net == NetworkOn:
		add("turned networking on: it listens on %s until you run a2p2 net off", display.EscapeDisplay(a.Listen))
	case a.NetRequest != "":
		add("turned networking on, outbound only, until you run a2p2 net off")
	}
	if a.Refusals > 0 {
		add("times refused: %d, the last because %s", a.Refusals, display.EscapeDisplay(a.Refusal))
	}
	if a.Label != "" {
		add("last used by agent %s", display.EscapeDisplay(a.Label))
	}
	return title, lines
}

func allowedBy(given time.Time, by string) string {
	if by == "" {
		return "confirmed by you"
	}
	return "by your permission of " + given.Local().Format("15:04 MST") + ", used by " + core.CleanLabel(by)
}

func allowanceAlerts(vs []AllowanceView) []Alert {
	var out []Alert
	for _, v := range vs {
		if v.Shown() {
			out = append(out, Alert{Kind: AlertPermission, ID: v.ID, Room: v.Room, Since: v.Created,
				Text: v.Title + "; " + strings.Join(v.Lines, "; ")})
		}
	}
	return out
}
