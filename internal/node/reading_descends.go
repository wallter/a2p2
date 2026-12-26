// Whether one record of an author comes after another one, also when the author
// has started a new stream in between.

package node

func (v *roomView) descends(a, b *rec) bool {
	if a.author != b.author || a.id == b.id {
		return false
	}
	if a.f.Epoch == b.f.Epoch {
		return b.f.Seq < a.f.Seq
	}
	first := v.first[a.stream()]
	if first == nil || len(first.Links) == 0 {
		return false
	}

	for _, link := range first.Links {
		if link.Epoch == b.f.Epoch && link.Seq >= b.f.Seq {
			return true
		}
	}
	positions := make(map[string]int64)
	v.includeHistory(positions, a)
	return b.f.Seq <= positions[b.f.Epoch]
}

func (v *roomView) includeHistory(positions map[string]int64, h *rec) {
	if positions[h.f.Epoch] > 0 {
		positions[h.f.Epoch] = max(positions[h.f.Epoch], h.f.Seq)
		return
	}
	positions[h.f.Epoch] = h.f.Seq
	todo := []string{h.f.Epoch}
	for len(todo) > 0 {
		epoch := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		first := v.first[streamKey{h.author, epoch}]
		if first == nil {
			continue
		}
		for _, link := range first.Links {
			if positions[link.Epoch] == 0 {
				todo = append(todo, link.Epoch)
			}
			positions[link.Epoch] = max(positions[link.Epoch], link.Seq)
		}
	}
}
