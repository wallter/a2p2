package node

import (
	"strings"
	"testing"
)

func TestTextNamesFollowTheRulesOfThePage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ text, want string }{
		{"@bob look", "@bob"},
		{"@bob, @carol. And @bob", "@bob @carol"},
		{"see (@bob) [@carol] {@dave}", "@bob @carol @dave"},
		{"first\n@bob\n\t@carol-2:", "@bob @carol-2"},
		{"@bob@1A2B3C4D now", "@bob@1a2b3c4d"},
		{"mail bob@example.com or @bob@mail.example.com", ""},
		{"import @types/node, x@y, /@bob", ""},
		{"run `@bob` and ``` @carol\n@dave ``` but @erin", "@erin"},
		{"````\n```\n@bob\n````\n@carol", "@carol"},
		{"``` never closed @bob", ""},
		{"a ` alone, @bob\n` again", "@bob"},
		{"log:\n> @bob failed\n  > @carol too\n@dave", "@dave"},
		{"@everyone and @bob", ""},
		{"tell @everyone, @bob", "@bob"},
		{"é@bob @ @-x", ""},
		{"**@bob** look", "@bob"},
		{"*@bob* and __@carol__", "@bob @carol"},
		{"_@bob_, @carol_ kept", "@bob @carol_"},
		{"_@bob@1A2B3C4D_", "@bob@1a2b3c4d"},
		{"@bob/@carol", "@bob @carol"},
		{"**@bob**/**@carol** and @dave/", "@bob @carol @dave"},
		{"\"@bob\" '@carol' “@dave” «@erin»", "@bob @carol @dave @erin"},
		{"(\"@bob\") <@carol> [**@dave**]", "@bob @carol @dave"},
		{"a*@bob.com x_@bob y\"@carol don't@dave", ""},
		{"*@types/node* **@scope/**", ""},
		{"see https://x.example/@bob and ssh://git@host/@carol", ""},
		{"(https://x.example/a?u=@bob) but @carol", "@carol"},
		{"./@bob src/@carol ~/x/@dave C:\\@erin", ""},
		{"node_modules/_@bob_", ""},
		{"`x` `@bob` \"`@carol`\"", ""},
	} {
		var got []string
		for _, n := range textNames(tc.text) {
			got = append(got, n.String())
		}
		if s := strings.Join(got, " "); s != tc.want {
			t.Errorf("%q names %q, want %q", tc.text, s, tc.want)
		}
	}
}

func TestNamesInTheTextBecomeAddresseesAndTheSenderIsTold(t *testing.T) {
	t.Parallel()
	a, b, s, room, lead, _ := quietRig(t)
	a.register("w1")
	a.send(room, "w1", "hello")
	b.mustPull(room, a, PullOpts{})
	w1, w2, here, there := "w1@"+short(a.id), "w2@"+short(b.id), "twin@"+short(b.id), "twin@"+short(a.id)
	for _, l := range []string{"w2", "twin"} {
		if _, err := s.Register(t.Context(), "test", l, ""); err != nil {
			t.Fatal(err)
		}
	}
	say := func(in SendInput) string {
		t.Helper()
		in.Agent, in.Room, in.Names = lead, room, true
		return notesOf(t, s, in)
	}
	for _, tc := range []struct{ name, text, want string }{
		{"a post", "@W1 and @w2 look", "Named in the text: " + w1 + ", " + w2 + ". It goes to nobody else in the room."},
		{"with its machine", "@" + w1 + " look", "Named in the text: " + w1 + ". It goes to nobody else in the room."},
		{"the sender", "@everyone, I am @lead", ""},
		{"a time", "@everyone else: @5pm", ""},
	} {
		if n := say(SendInput{Text: tc.text}); n != tc.want {
			t.Fatalf("%s: %q, want %q", tc.name, n, tc.want)
		}
	}
	if n := say(SendInput{Text: "@w1 look, @w2 too, not @ghost", To: []string{w1}}); n != "Named in the text: "+w2+". Nobody in this room is called @ghost." {
		t.Fatalf("with to: %q", n)
	}
	if n := say(SendInput{Text: "ask @human"}); !strings.HasPrefix(n, "Named in the text: human@"+short(b.id)) {
		t.Fatalf("the person: %q", n)
	}

	// A name with its machine goes the same way as To, heard from or not.
	if n := say(SendInput{Text: "@ghost@" + short(b.id) + " look"}); !strings.HasPrefix(n, "Named in the text: ghost@"+short(b.id)) {
		t.Fatalf("an agent not heard from: %q", n)
	}
	stranger := "0badc0de0bad"
	_, asTo := s.Send(t.Context(), SendInput{Agent: lead, Room: room, Text: "look", To: []string{"ghost@" + stranger}})
	_, inText := s.Send(t.Context(), SendInput{Agent: lead, Room: room, Text: "@ghost@" + stranger + " look", Names: true})
	if asTo == nil || inText == nil || inText.Error() != asTo.Error() {
		t.Fatalf("no such machine: in the text %v, as To %v", inText, asTo)
	}

	a.register("twin")
	a.send(room, "twin", "hello")
	b.mustPull(room, a, PullOpts{})
	_, err := s.Send(t.Context(), SendInput{Agent: lead, Room: room, Text: "@twin?", Names: true})
	if !isUser(err) || !strings.Contains(err.Error(), here) || !strings.Contains(err.Error(), there) {
		t.Fatalf("a name of two agents: %v", err)
	}
	if n := say(SendInput{Text: "@twin?", To: []string{there}}); strings.Contains(n, "Named") {
		t.Fatalf("a name already addressed: %q", n)
	}
	sent, err := s.Send(t.Context(), SendInput{Agent: lead, Room: room, Text: "@w1 is a name here"})
	if err != nil || len(sent.To) != 0 {
		t.Fatalf("without names: %+v %v", sent, err)
	}
}

func TestAReplyGoesToItsAuthorAndThoseItsTextNames(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	lead, w1, w2 := e.agent("lead"), e.agent("w1"), e.agent("w2")
	kick := e.send(SendInput{Agent: lead, Text: "kickoff"})
	e.send(SendInput{Agent: w2, Text: "me", ReplyTo: kick.ID})
	in := SendInput{Agent: w1, Text: "done, @w2 goes on", ReplyTo: kick.ID, Names: true}
	r := e.send(in)
	if got := e.s.AgentIDs(t.Context(), r.To); len(got) != 2 || got[0] != lead || got[1] != w2 || len(r.NotTold) != 0 {
		t.Fatalf("it goes to %v, not told %v", got, r.NotTold)
	}
	if n := strings.Join(e.s.SendNotes(t.Context(), in, r), "|"); !strings.HasPrefix(n, "Named in the text: "+w2+".") {
		t.Fatalf("%q", n)
	}
}
