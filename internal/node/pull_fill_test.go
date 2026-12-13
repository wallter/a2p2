package node

// Synthetic writers and a fast fill of a room, for the page bound test
// and the benchmark (pull_bench_test.go).

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// benchAuthors are the synthetic writers of the room.
type benchAuthors struct {
	keys  []*core.PrivateKey
	ids   []string
	epoch []string
	last  []*core.VerifiedRecord
	seq   []int64
}

func newBenchAuthors(n int) *benchAuthors {
	b := &benchAuthors{}
	for i := 0; i < n; i++ {
		seed := sha256.Sum256([]byte(fmt.Sprintf("bench author %d", i)))
		k := derive(seed[:])
		b.keys = append(b.keys, k)
		b.ids = append(b.ids, k.NodeID())
		b.epoch = append(b.epoch, fmt.Sprintf("%016x", 0xbe00+i))
		b.last = append(b.last, nil)
		b.seq = append(b.seq, 0)
	}
	return b
}

// next is author i's next record in room, dated at.
func (b *benchAuthors) next(t testing.TB, room string, i int, at time.Time) *core.VerifiedRecord {
	b.seq[i]++
	f := core.RecordFields{Room: room, Epoch: b.epoch[i], Seq: b.seq[i], Kind: core.KindMessage, Agent: "agent",
		Text: strings.Repeat("x", 200), Created: at}
	if b.last[i] != nil {
		f.Prev = b.last[i].ID()
	}
	r, err := core.NewRecord(b.keys[i], f)
	if err != nil {
		t.Fatal(err)
	}
	v, err := r.Verified(testKeys)
	if err != nil {
		t.Fatal(err)
	}
	b.last[i] = v
	return v
}

// benchBulkFill grows the stream of tmpl — already placed at its own
// position — to total records, without signing each one: every header is
// the template's with its own seq and prev set, every signature and body
// the template's, and the rows go in through the store's own database, a
// second connection to it, in batches. The tests that fill a stream this
// way read the stream, not the signatures: what bounds their reads is the
// length of the stream, and a stream is positions whose ids chain. It
// returns the id of every record of the stream from the template on, in
// position order.
func benchBulkFill(t *testing.T, path, room string, tmpl *core.VerifiedRecord, total int) []string {
	t.Helper()
	if total < 1 {
		t.Fatalf("bulk fill: %d records", total)
	}
	hdr0, sig, body := tmpl.Header(), tmpl.Sig(), tmpl.Body()
	f := tmpl.Fields()
	// The template's own seq, and its prev where it has one: jwriter writes
	// prev right after seq, so the two are replaced together.
	marker := []byte(fmt.Sprintf(`"seq":%d,`, f.Seq))
	if f.Prev != "" {
		marker = []byte(fmt.Sprintf(`"seq":%d,"prev":%q,`, f.Seq, f.Prev))
	}
	if i := bytes.Index(hdr0, marker); i < 0 || bytes.Contains(hdr0[i+len(marker):], marker) {
		t.Fatal("bulk fill: the template header does not hold its seq and prev")
	}
	// The path is the machine's own, in a test temp dir: plain characters a
	// file URI needs no escaping of. WAL is the database's own mode; the
	// fill's commits need no fsync and no checkpoint while it runs — the
	// rows are read from the WAL either way, and the file is the test's.
	db, err := sql.Open("sqlite", "file://"+path+"?_pragma=busy_timeout(5000)&_pragma=synchronous(OFF)&_pragma=wal_autocheckpoint(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const ins = "INSERT INTO records (room, id, author, epoch, seq, kind, ref, parent, thread, agent, created, hdr, sig, body, reason, effect) VALUES "
	ids := []string{tmpl.ID()}
	const batch = 500 // rows per statement, well under the variable limit
	args := make([]any, 0, batch*16)
	// The statement is prepared once and stepped per batch: preparing it per
	// batch would parse thousands of placeholders again every time.
	prep, err := db.Prepare(ins + strings.Repeat("(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?),", batch-1) + "(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)")
	if err != nil {
		t.Fatal(err)
	}
	defer prep.Close()
	flush := func() {
		if len(args) == 0 {
			return
		}
		if len(args) == batch*16 {
			if _, err := prep.Exec(args...); err != nil {
				t.Fatal(err)
			}
		} else { // the last, shorter batch: its own statement, prepared once
			q := ins
			for i := 0; i < len(args)/16; i++ {
				if i > 0 {
					q += ","
				}
				q += "(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)"
			}
			if _, err := db.Exec(q, args...); err != nil {
				t.Fatal(err)
			}
		}
		args = args[:0]
	}
	prev := ids[0]
	for i := f.Seq + 1; i <= int64(total); i++ {
		hdr := bytes.Replace(hdr0, marker, []byte(fmt.Sprintf(`"seq":%d,"prev":%q,`, i, prev)), 1)
		id := core.RecordID(hdr)
		if i == f.Seq+1 { // the first crafted row must parse as the store reads rows
			if h, err := core.RecordFromParts(hdr, sig, body); err != nil || h.ID() != id {
				t.Fatalf("bulk fill: crafted record does not parse: %v", err)
			}
		}
		ids = append(ids, id)
		args = append(args, room, id, tmpl.Author(), f.Epoch, i, string(f.Kind), f.Ref, f.Parent, f.Thread, f.Agent,
			f.Created.UnixMilli(), hdr, sig, body, store.ReasonLive, store.EffectOK)
		prev = id
		if len(args) == batch*16 {
			flush()
		}
	}
	flush()
	if _, err := db.Exec(`UPDATE streams SET contig = ? WHERE room = ? AND author = ? AND epoch = ?`,
		total, room, tmpl.Author(), f.Epoch); err != nil {
		t.Fatal(err)
	}
	return ids
}

// benchFill places recs on n in transactions of up to 1,000.
func benchFill(t testing.TB, n *lnode, room string, recs []*core.VerifiedRecord) {
	ctx := context.Background()
	for len(recs) > 0 {
		k := min(len(recs), 1000)
		batch := recs[:k]
		recs = recs[k:]
		n.r.mu.Lock()
		rl := n.r.rooms[room]
		now := n.m.now()
		_, err := n.st.Exchange(ctx, room, 0, func(tx *store.Tx) error {
			for _, v := range batch {
				out, err := tx.PutRecordPlanned(v, 0, n.r.recordPlan(rl.st, rl.lookup(nil), v, now))
				if err != nil {
					return err
				}
				if out != store.OutcomeStored {
					return fmt.Errorf("fill: %s", out)
				}
			}
			return nil
		})
		n.r.mu.Unlock()
		n.m.wakes.touch(room)
		if err != nil {
			t.Fatal(err)
		}
	}
}
