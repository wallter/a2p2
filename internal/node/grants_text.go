package node

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/store"
)

// dateText is a moment in the time of this computer, as a person reads it. It
// names the zone: the reader may be at another computer.
func dateText(t time.Time) string { return t.Local().Format("2 January 2006, 15:04 MST") }

const (
	grantDirects = "What it writes can direct your agents, also those that ask for no permission before they act."
	grantOnward  = "Through this computer it also reaches each computer that allows this one, now or later, as far as both allow it (a2p2 remote lists them)."
	grantAnswers = "It sees the whole text of each permission prompt of your agents, and what it allows runs here as you. It can allow only once, never for good."
	grantNever   = "It cannot confirm requests, change settings or get the content of files."
)

// grantAllows completes "computer X can ...".
func grantAllows(may string) string {
	rights, does := remote.SplitRights(may), []string{"read all your sessions and messages here"}
	if slices.Contains(rights, remote.Write) {
		does = append(does, "write as you")
	}
	if slices.Contains(rights, remote.Approve) {
		does = append(does, "answer the permission prompts of your agents")
	}
	if n := len(does); n > 1 {
		return strings.Join(does[:n-1], ", ") + " and " + does[n-1]
	}
	return does[0]
}

func (s *Surface) grantOffer(g store.Grant) string {
	var b strings.Builder
	if g.Kind == store.GrantDevice {
		fmt.Fprintf(&b, "This device can %s until %s:\n  %s\n%s\nIt ends earlier after 30 days without use.\n",
			grantAllows(g.May), dateText(g.Until), deviceName(g.Name), grantOnward)
	} else {
		fmt.Fprintf(&b, "Computer %s can %s until %s.\n  its full id: %s\n", s.computerName(g.Who), grantAllows(g.May), dateText(g.Until), g.Who)
	}
	if slices.Contains(remote.SplitRights(g.May), remote.Write) {
		b.WriteString(grantDirects + "\n")
	}
	if slices.Contains(remote.SplitRights(g.May), remote.Approve) {
		b.WriteString(grantAnswers + "\n")
	}
	b.WriteString(grantNever)
	if g.Kind == store.GrantDevice {
		b.WriteString(" Say yes only if it is yours and shows this code now.")
	} else {
		b.WriteString(" It replaces an earlier permission for that computer.")
	}
	return b.String()
}

func deviceName(name string) string { return display.Isolate(display.EscapeDisplay(name)) }

// grantWho names who has the grant in daemon.log, never by the hash of a secret.
func grantWho(g store.Grant) string {
	if g.Kind == store.GrantDevice {
		return display.EscapeDisplay(g.Name)
	}
	return g.Who
}

// computerName is the name that a computer gave itself, for people, with the
// start of its id.
func (s *Surface) computerName(id string) string {
	name := s.r.nameOf(id)
	if name == "" {
		return core.ShortNode(id)
	}
	return display.Isolate(display.EscapeDisplay(name)) + " (" + core.ShortNode(id) + ")"
}

func (r *Rooms) nameOf(node string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range sortedIDs(r.rooms) {
		if name := r.rooms[id].cache[node].Name; name != "" {
			return name
		}
	}
	return ""
}

// GrantView is a grant with its record in words, names escaped.
type GrantView struct {
	store.Grant
	Title string
	Lines []string
}

func (s *Surface) grantView(g store.Grant) GrantView {
	v := GrantView{Grant: g}
	add := func(format string, x ...any) { v.Lines = append(v.Lines, fmt.Sprintf(format, x...)) }
	device := g.Kind == store.GrantDevice
	who := "computer " + s.computerName(g.Who)
	if device {
		who = "device " + deviceName(g.Name)
	}
	what := who + " can " + grantAllows(g.May)
	if g.Open() {
		v.Title = what + " until " + dateText(g.Until)
	} else {
		v.Title = "ended " + dateText(g.Ended) + ", because " + g.Why + ": " + what
	}
	if !device {
		add("its full id: %s", g.Who)
	}
	how := "at a terminal"
	if g.Origin == store.GrantByConfig {
		how = "by config.json"
	}
	add("given %s %s, until %s", how, dateText(g.Created), dateText(g.Until))
	if g.Open() && slices.Contains(remote.SplitRights(g.May), remote.Write) {
		add("%s", grantDirects)
	}
	if g.Open() && slices.Contains(remote.SplitRights(g.May), remote.Approve) {
		add("%s", grantAnswers)
	}
	if g.Open() && device {
		add("%s", grantOnward)
	}
	if g.Open() && !device && !s.r.SharesRoom(g.Who) {
		add("not in effect: it shares no room with this computer")
	}
	if g.Used.IsZero() {
		add("not used")
	} else {
		add("last used on %s (a2p2 remote log)", g.Used.Local().Format("2 January 2006"))
	}
	return v
}

func grantAlerts(gs []GrantView) []Alert {
	var out []Alert
	for _, g := range gs {
		if g.Shown() {
			out = append(out, Alert{Kind: AlertPermission, ID: g.ID, Since: g.Created, Text: g.Title + "; " + strings.Join(g.Lines, "; ")})
		}
	}
	return out
}

// RemoteLine is a line of the log of Remote Control. Computer and About are
// escaped for a person.
type RemoteLine struct {
	At       time.Time
	Computer string
	ID       string // the computer's full id, or the id of a device's grant
	Op       string
	About    string
	Result   string
}

// RemoteLog lists what other computers and devices did here, the newest first.
func (s *Surface) RemoteLog(ctx context.Context) ([]RemoteLine, error) {
	ls, err := s.m.st.RemoteLog(ctx)
	if err != nil {
		return nil, err
	}
	labels, err := s.roomLabels(ctx)
	if err != nil {
		return nil, err
	}
	names, err := s.deviceNames(ctx)
	if err != nil {
		return nil, err
	}
	names[s.m.ID] = "this computer"
	out := make([]RemoteLine, 0, len(ls))
	for _, l := range ls {
		if names[l.Who] == "" {
			names[l.Who] = s.computerName(l.Who)
		}
		about := display.EscapeDisplay(l.About)
		if label := labels[l.About]; label != "" {
			about = "room " + display.Isolate(display.EscapeDisplay(label))
		}
		out = append(out, RemoteLine{At: l.At, Computer: names[l.Who], ID: l.Who, Op: l.Op, About: about, Result: l.Result})
	}
	return out, nil
}
