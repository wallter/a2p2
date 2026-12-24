package delivery

import (
	"fmt"
	"math/rand"
	"sort"
	"testing"
)

func TestRandomSchedulesWithFilesKeepTheAttachmentRules(t *testing.T) {
	t.Parallel()
	runs, steps := 400, 100
	if testing.Short() {
		runs = 100
	}
	var total fileStats
	for seed := 0; seed < runs; seed++ {
		st, err := fileSchedule(int64(seed), steps)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		total.complete += st.complete
		total.refused += st.refused
		total.dropped += st.dropped
		total.uploads += st.uploads
		total.crashes += st.crashes
	}
	if total.complete < runs/2 || total.refused < runs || total.dropped < runs/4 || total.uploads < runs/16 || total.crashes < runs/8 {
		t.Fatalf("schedules exercised too little: %+v", total)
	}
	t.Logf("%d schedules: %+v", runs, total)
}

type fileStats struct{ complete, refused, dropped, uploads, crashes int }

func fileSchedule(seed int64, steps int) (fileStats, error) {
	var st fileStats
	rng := rand.New(rand.NewSource(seed))
	w := room("A", "B", "C")
	for _, id := range []MachineID{"A", "B", "C"} {
		if rng.Intn(3) == 0 {
			w.Machine(id).NoInbound = true
		}
		w.SetFileMode(id, FileMode(rng.Intn(3)))
	}
	type sent struct {
		msg  RecordID
		hash string
		from MachineID
	}
	var msgs []sent
	ids := func() []MachineID {
		var out []MachineID
		for _, id := range w.order {
			if !w.machines[id].Gone {
				out = append(out, id)
			}
		}
		return out
	}
	pick := func() MachineID { xs := ids(); return xs[rng.Intn(len(xs))] }
	file := 0
	for step := 0; step < steps; step++ {
		a, b := pick(), pick()
		before := heldCount(w)
		var op string
		switch rng.Intn(16) {
		case 0, 1:
			op = "send"
			file++
			data := fmt.Sprintf("file-%d-%s", file, a)
			msg := Msg{Body: "m"}
			if rng.Intn(2) == 0 && a != b {
				msg.To = []Addr{at(b)}
			}
			w.PutLocalFile(a, "f", data)
			if n, err := w.SendFiles(a, ag(a), msg, "f"); err == nil {
				if id, err := w.Decide(a, n, rng.Intn(5) > 0); err == nil && id != "" {
					msgs = append(msgs, sent{id, hashBody(data), a})
				}
			}
		case 2, 3, 4:
			op = "pull"
			w.Pull(a, b, PullOpt{Offer: rng.Intn(2) == 0})
		case 5, 6, 7:
			op = "fetch"
			if len(msgs) > 0 {
				s := msgs[rng.Intn(len(msgs))]
				from := b
				if rng.Intn(2) == 0 {
					from = s.from
				}
				w.Pull(a, from, PullOpt{})
				if es, err := w.List(a, ag(a)); err == nil {
					_ = w.Seen(a, ag(a), es.Entries)
					_ = w.Showed(a, ag(a), w.Thread(a, s.msg))
					opt := FetchOpt{}
					if rng.Intn(3) == 0 {
						opt.Max = 4
					}
					if r, err := w.Fetch(a, ag(a), s.msg, s.hash, from, opt); err == nil && r.Complete {
						st.complete++
					} else if err != nil {
						st.refused++
					}
				}
			}
		case 8:
			op = "withdraw"
			if len(msgs) > 0 {
				s := msgs[rng.Intn(len(msgs))]
				w.Withdraw(s.from, ag(s.from), s.msg)
			}
		case 9:
			op = "replace"
			if len(msgs) > 0 {
				s := msgs[rng.Intn(len(msgs))]
				if rng.Intn(2) == 0 {
					w.Replace(s.from, ag(s.from), s.msg, "r")
				} else if n, err := w.ReplaceWithFiles(s.from, ag(s.from), s.msg, "r", "sha384:"+s.hash); err == nil {
					w.Decide(s.from, n, true)
				}
			}
		case 10:
			op = "advance"
			w.Advance(Time(rng.Intn(5)) * Day)
		case 11:
			op = "toggle"
			if m := w.machines[a]; m.Awake {
				w.Sleep(a)
			} else {
				w.Wake(a)
			}
		case 12:
			op = "membership"
			switch rng.Intn(4) {
			case 0:
				if w.machines["D"] == nil {
					w.Admit("D", a, rng.Intn(2) == 0, "d")
				}
			case 1:
				w.Remove(a, b)
			case 2:
				w.Learn(a)
			case 3:
				if rng.Intn(4) == 0 {
					w.DiskLost(a)
				}
			}
		case 13:
			op = "tamper"
			if rng.Intn(2) == 0 {
				bad := pick()
				w.TamperFiles(func(s MachineID, _, data string) string {
					if s == bad {
						return data[:len(data)-1] + "!"
					}
					return data
				})
			} else {
				w.TamperFiles(nil)
			}
		case 14:
			op = "crash"
			if m := w.machines[a]; m.Awake && !m.Gone {
				w.FailFiles(a, []string{"rename", "commit", "copy"}[rng.Intn(3)])
				st.crashes++
			}
		case 15:
			op = "restart"
			w.Crash(a)
		}
		if heldCount(w) < before {
			st.dropped++
		}
		if err := checkFiles(w); err != nil {
			return st, fmt.Errorf("step %d (%s %s %s): %v", step, op, a, b, err)
		}
	}
	for _, tr := range w.transfers {
		if tr.Upload {
			st.uploads++
		}
	}
	return st, nil
}

func heldCount(w *World) int {
	n := 0
	for _, m := range w.machines {
		n += len(m.st.files.held)
	}
	return n
}

func checkFiles(w *World) error {
	for i, tr := range w.transfers {
		if !tr.Permitted || !tr.Keeps || tr.Upload && !tr.ByAuthor {
			return fmt.Errorf("transfer %d %+v", i, tr)
		}
	}
	ids := append([]MachineID(nil), w.order...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		m := w.machines[id]
		if m.Gone || !m.Awake {
			continue
		}
		f := m.st.files
		for hash, x := range f.held {
			if hashBody(x.data) != hash {
				return fmt.Errorf("%s holds bytes that do not match %s", id, hash[:8])
			}
			if len(x.serve)+len(x.local) == 0 {
				return fmt.Errorf("%s holds %s for no message", id, hash[:8])
			}
			for _, set := range []map[RecordID]bool{x.serve, x.local} {
				for msg := range set {
					v, _, ok := m.referenced(msg, hash, w.Now)
					if !ok {
						dbg := ""
						if h := m.get(msg); h != nil {
							wv := m.winner(h)
							_, known := m.manifestOf(wv)
							dbg = fmt.Sprintf(" [dropped %v winner %s v%d man %q known %v keepable %v crash %v gone %v]", h.dropped, wv.rec.ID, wv.rec.Version, wv.rec.Manifest, known, m.keepable(wv, w.Now), f.crash, m.textGone(wv.rec, w.Now))
						}
						return fmt.Errorf("%s holds %s for %s, which no longer lets it keep the file%s", id, hash[:8], msg, dbg)
					}
					if !mayRead(w.admission[id], v.rec) {
						return fmt.Errorf("%s holds %s, which its true permission hides", id, hash[:8])
					}
					if m.withdrawnRef(msg, v.rec.Author) {
						return fmt.Errorf("%s holds %s of a message it holds the withdraw of", id, hash[:8])
					}
				}
			}
		}
		for k := range f.partial {
			if _, _, ok := m.referenced(k.msg, k.hash, w.Now); !ok {
				return fmt.Errorf("%s keeps part of %s that nothing lets it keep", id, k.hash[:8])
			}
		}
		for k := range f.copies {
			if _, _, ok := m.referenced(k.msg, k.hash, w.Now); !ok {
				return fmt.Errorf("%s keeps a copy of %s for %s that nothing lets it keep", id, k.hash[:8], k.agent)
			}
		}
		if f.crash {
			continue
		}
		rows := f.rowPaths()
		for p := range f.disk {
			if !rows[p] {
				return fmt.Errorf("%s has %s on disk with no row", id, p)
			}
		}
		for p := range rows {
			if !f.disk[p] {
				return fmt.Errorf("%s has a row for %s and no file", id, p)
			}
		}
	}
	return nil
}
