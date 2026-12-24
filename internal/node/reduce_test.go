package node

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/model/delivery"
)

func dumpOps(ops []op) string {
	var b strings.Builder
	for _, o := range ops {
		fmt.Fprintf(&b, "%d|%s|%s|%s|%s|%v|%v|%d|%d|%v\n", o.kind, o.machine, o.server, o.agent, o.to,
			o.everyone, o.ask, o.target, o.n, o.same)
	}
	return b.String()
}

func parseOps(t testing.TB, text string) []op {
	var out []op
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		f := strings.Split(line, "|")
		if len(f) != 10 {
			continue
		}
		num := func(s string) int {
			n, err := strconv.Atoi(s)
			if err != nil {
				t.Fatalf("%q: %v", line, err)
			}
			return n
		}
		out = append(out, op{kind: opKind(num(f[0])), machine: delivery.MachineID(f[1]), server: delivery.MachineID(f[2]),
			agent: f[3], to: f[4], everyone: f[5] == "true", ask: f[6] == "true", target: num(f[7]), n: num(f[8]),
			same: f[9] == "true"})
	}
	return out
}

func goOps(ops []op) string {
	var b strings.Builder
	for _, o := range ops {
		fmt.Fprintf(&b, "\t%#v,\n", o)
	}
	return strings.ReplaceAll(b.String(), "node.op", "")
}

type catcher struct {
	testing.TB
	msg string
}

type caught struct{}

func (c *catcher) Fatalf(format string, a ...any) { c.msg = fmt.Sprintf(format, a...); panic(caught{}) }
func (c *catcher) Fatal(a ...any)                 { c.msg = fmt.Sprint(a...); panic(caught{}) }
func (c *catcher) Errorf(format string, a ...any) { c.msg = fmt.Sprintf(format, a...); panic(caught{}) }
func (c *catcher) Logf(string, ...any)            {}

// replay runs the operations over real exchanges, or with direct as the
// schedules that write into the stores do.
func replay(t *testing.T, ops []op, direct bool) (msg string) {
	c := &catcher{TB: t}
	founders := map[delivery.MachineID][]string{"M": {"alice", "bob"}, "P": {"pat"}, "Q": {"quinn"}}
	later := map[delivery.MachineID][]string{"N": {"nina"}, "O": {"otto"}}
	var h *harness
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(caught); !ok {
				panic(r)
			}
			msg = c.msg
		}
		if h != nil {
			func() { defer func() { _ = recover() }(); h.close() }()
		}
	}()
	if direct {
		h = newHarness(c, directMachines)
	} else {
		h = newPullHarness(c, founders, later)
	}
	for _, o := range ops {
		h = h.apply(o)
	}
	if !direct && !h.stopped {
		h.px.settle(h)
	}
	return ""
}

func TestReduceAFailingSchedule(t *testing.T) {
	t.Parallel()
	file, match := os.Getenv("A2P2_MODEL_REDUCE"), os.Getenv("A2P2_MODEL_MATCH")
	if file == "" {
		t.Skip("set A2P2_MODEL_REDUCE to a file of operations a failure logged")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	ops := parseOps(t, string(b))
	direct := os.Getenv("A2P2_MODEL_DIRECT") == "1"
	fails := func(ops []op) bool {
		m := replay(t, ops, direct)
		return m != "" && strings.Contains(m, match)
	}
	if !fails(ops) {
		t.Fatalf("the %d operations do not fail with %q", len(ops), match)
	}

	for chunk := max(len(ops)/2, 1); ; {
		removed := false
		for i := 0; i+chunk <= len(ops); {
			try := append(append([]op{}, ops[:i]...), ops[i+chunk:]...)
			if fails(try) {
				ops, removed = try, true
				continue
			}
			i += chunk
		}
		if !removed {
			if chunk == 1 {
				break
			}
			chunk /= 2
		}
	}
	t.Logf("%d operations; failure:\n%s\n%s", len(ops), replay(t, ops, direct), goOps(ops))
}
