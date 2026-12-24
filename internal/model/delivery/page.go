package delivery

import (
	"sort"
)

// carriesText: a made-up text is not the author's, and handing it over tells nobody anything.
func (it wire) carriesText() bool { return it.hasBody && hashBody(it.body) == it.rec.BodyHash }

func (w *World) page(srv *Machine, puller MachineID, req Summary, takes map[MachineID]bool) []wire {
	adm := srv.st.view.adm[puller]
	var streams []StreamID
	for s := range srv.st.contig {
		if takes == nil || takes[s.Author] {
			streams = append(streams, s)
		}
	}
	sort.Slice(streams, func(i, j int) bool { return streams[i].less(streams[j]) })
	mk := func(h *held) wire {
		it := wire{rec: h.rec}
		if h.dropped == Live && mayRead(adm, h.rec) {
			it.body, it.hasBody = h.body, true
		}
		if w.tamper != nil {
			it = w.tamper(srv.ID, it)
		}
		return it
	}
	var out []wire
	for _, s := range streams {
		for _, n := range req[s].Want {
			if h := srv.at(Pos{s, n}); h != nil && h.dropped == Live && !srv.withhold[h.rec.ID] && mayRead(adm, h.rec) {
				out = append(out, mk(h))
			}
		}
	}
	per := map[StreamID][]wire{}
	inPage := map[RecordID]bool{}
	for _, s := range streams {
		for n := req[s].Contig + 1; n <= srv.st.contig[s]; n++ {
			id := srv.st.at[s][n]
			if srv.withhold[id] {
				break
			}
			per[s] = append(per[s], mk(srv.st.recs[id]))
			inPage[id] = true
		}
	}

	idx := map[StreamID]int{}
	emitted := map[RecordID]bool{}
	for progress := true; progress; {
		progress = false
		for _, s := range streams {
			for idx[s] < len(per[s]) {
				it := per[s][idx[s]]
				ready := true
				for _, l := range it.rec.Links {
					if !emitted[l.ID] && (inPage[l.ID] || l.At.Seq > req[l.At.Stream].Contig) {
						ready = false
					}
				}
				if !ready {
					break
				}
				out = append(out, it)
				emitted[it.rec.ID] = true
				idx[s]++
				progress = true
			}
		}
	}
	return out
}
