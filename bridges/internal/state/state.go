// Package state is the bridge's durable state (design section 3.7): one
// file of JSON lines, state.jsonl, in the bridge home. Every change appends
// one line and syncs it before the call returns; the line holds the whole
// new value of each object it changes, so the last line for a key wins.
// Open and Compact rewrite the file with only the current values, through
// a temporary file, fsync and rename, and drop finished rows older than
// 30 days.
package state

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Keep is how long a finished row is kept: the replay horizon of C1.
const Keep = 30 * 24 * time.Hour

// Post states (B23): intent is written before a post, posted after it with
// its ts; unknown when the platform's answer was lost; lost when a second
// attempt was unknown too and the bridge stopped trying.
const (
	Intent  = "intent"
	Posted  = "posted"
	Unknown = "unknown"
	Lost    = "lost"
)

// Question is a question posted to the DM: its post, its current button
// nonce and what became of it.
type Question struct {
	ID      string    `json:"id"`      // the a2p2 message id
	Version string    `json:"version"` // the version posted (B13)
	Room    string    `json:"room"`
	Created time.Time `json:"created"` // the question's, from the alert
	Asker   string    `json:"asker"`
	Text    string    `json:"text"`
	Choices []string  `json:"choices,omitempty"`
	// Full: the question was posted with its text; otherwise a
	// content-free notice (B6) and nothing is taken in for it.
	Full     bool      `json:"full"`
	Post     string    `json:"post"` // intent, posted, unknown, lost
	Attempts int       `json:"attempts"`
	IntentAt time.Time `json:"intent_at"`
	Channel  string    `json:"channel,omitempty"`
	TS       string    `json:"ts,omitempty"`
	Nonce    string    `json:"nonce,omitempty"` // single use; empty once used or closed
	// Answered: an answer was taken in (queued); Answer is its text.
	Answered bool   `json:"answered,omitempty"`
	Answer   string `json:"answer,omitempty"`
	// Delivered: the daemon took the answer (not only queued).
	Delivered bool `json:"delivered,omitempty"`
	// Closed says why the question no longer takes answers: answered,
	// closed (answered or dismissed at the terminal), withdrawn, expired.
	Closed   string    `json:"closed,omitempty"`
	ClosedAt time.Time `json:"closed_at,omitempty"`
	// Shown: the post has been edited to show Closed (or the answer).
	Shown bool `json:"shown,omitempty"`
	// Checkpoint is the newest thread reply read by catch-up.
	Checkpoint string `json:"checkpoint,omitempty"`
}

// Notice is a content-free notice of an alert.
type Notice struct {
	Key      string    `json:"key"`
	Kind     string    `json:"kind"`
	Room     string    `json:"room,omitempty"`
	Text     string    `json:"text"`
	Post     string    `json:"post"`
	Attempts int       `json:"attempts"`
	IntentAt time.Time `json:"intent_at"`
	Channel  string    `json:"channel,omitempty"`
	TS       string    `json:"ts,omitempty"`
	Resolved bool      `json:"resolved,omitempty"`
	Shown    bool      `json:"shown,omitempty"`
	At       time.Time `json:"at"`
}

// Inbound states.
const (
	Queued  = "queued"
	Done    = "done"
	Failed  = "failed"
	Refused = "refused" // taken in, not sent: kept so catch-up does not take it again
)

// Inbound is an event taken in from the platform and acknowledged: an
// answer to send, or one refused, by its client_ref.
type Inbound struct {
	Ref      string    `json:"ref"` // the C1 client_ref; also the dedupe key
	Question string    `json:"question,omitempty"`
	Version  string    `json:"version,omitempty"`
	Text     string    `json:"text,omitempty"`
	ThreadTS string    `json:"thread_ts,omitempty"`
	At       time.Time `json:"at"`
	State    string    `json:"state"`
	Result   string    `json:"result,omitempty"` // the message id, or why it failed
	Tries    int       `json:"tries,omitempty"`
}

// Row is one line: the new value of each object it names.
type Row struct {
	Q  *Question `json:"q,omitempty"`
	N  *Notice   `json:"n,omitempty"`
	In *Inbound  `json:"in,omitempty"`
	// Skip marks an alert that came before the binding was enabled (B8).
	Skip string `json:"skip,omitempty"`
	// Binding names the Slack app, workspace and owner the state was
	// written for; state is never replayed under another binding.
	Binding string `json:"binding,omitempty"`
}

// Store is the state in memory and its file.
type Store struct {
	mu   sync.Mutex
	path string
	f    *os.File
	Qs   map[string]Question
	Ns   map[string]Notice
	In   map[string]Inbound
	Skip map[string]bool
	// Binding is the binding the state belongs to (Row.Binding).
	Binding string
	now     func() time.Time
}

// Open reads path (creating it, mode 0600) and compacts it.
func Open(path string, now func() time.Time) (*Store, error) {
	if now == nil {
		now = time.Now
	}
	s := &Store{path: path, Qs: map[string]Question{}, Ns: map[string]Notice{}, In: map[string]Inbound{}, Skip: map[string]bool{}, now: now}
	f, err := os.Open(path)
	switch {
	case os.IsNotExist(err):
	case err != nil:
		return nil, err
	default:
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		for n := 1; sc.Scan(); n++ {
			var r Row
			if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
				// A torn last line from a crash mid-write is dropped;
				// any other bad line is an error.
				if !sc.Scan() {
					break
				}
				f.Close()
				return nil, fmt.Errorf("%s line %d: %w", path, n, err)
			}
			s.apply(r)
		}
		f.Close()
		if err := sc.Err(); err != nil {
			return nil, err
		}
	}
	if err := s.Compact(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) apply(r Row) {
	if r.Q != nil {
		s.Qs[r.Q.ID] = *r.Q
	}
	if r.N != nil {
		s.Ns[r.N.Key] = *r.N
	}
	if r.In != nil {
		s.In[r.In.Ref] = *r.In
	}
	if r.Skip != "" {
		s.Skip[r.Skip] = true
	}
	if r.Binding != "" {
		s.Binding = r.Binding
	}
}

// Put appends r, syncs it and applies it. Nil means the row is on disk.
func (s *Store) Put(r Row) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.put(r)
}

func (s *Store) put(r Row) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if s.f == nil {
		return os.ErrClosed
	}
	off, err := s.f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if _, err := s.f.Write(append(b, '\n')); err != nil {
		// A torn row in the middle would make the file unreadable
		// after later rows: cut it off again.
		s.f.Truncate(off)
		return err
	}
	if err := s.f.Sync(); err != nil {
		return err
	}
	s.apply(r)
	return nil
}

// Update reads the current values under the store's lock, lets fn decide a
// row, and writes it, so that a check and its write are one step (a nonce
// is used once). fn returns a zero Row to write nothing.
func (s *Store) Update(fn func(s *Store) (Row, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := fn(s)
	if err != nil {
		return err
	}
	if r.Q == nil && r.N == nil && r.In == nil && r.Skip == "" && r.Binding == "" {
		return nil
	}
	return s.put(r)
}

// View runs fn under the lock, to read several values at once.
func (s *Store) View(fn func(s *Store)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
}

// Compact rewrites the file with the current values, dropping finished
// rows older than Keep.
func (s *Store) Compact() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cut := s.now().Add(-Keep)
	for k, q := range s.Qs {
		if q.Closed != "" && q.Shown && q.ClosedAt.Before(cut) {
			delete(s.Qs, k)
		}
	}
	for k, n := range s.Ns {
		if n.Resolved && n.At.Before(cut) {
			delete(s.Ns, k)
		}
	}
	for k, in := range s.In {
		if in.State != Queued && in.At.Before(cut) {
			delete(s.In, k)
		}
	}
	tmp := s.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	enc := json.NewEncoder(w)
	for _, k := range sortedKeys(s.Qs) {
		q := s.Qs[k]
		enc.Encode(Row{Q: &q})
	}
	for _, k := range sortedKeys(s.Ns) {
		n := s.Ns[k]
		enc.Encode(Row{N: &n})
	}
	for _, k := range sortedKeys(s.In) {
		in := s.In[k]
		enc.Encode(Row{In: &in})
	}
	for _, k := range sortedKeys(s.Skip) {
		enc.Encode(Row{Skip: k})
	}
	if s.Binding != "" {
		enc.Encode(Row{Binding: s.Binding})
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	f.Close()
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(s.path)); err == nil {
		d.Sync()
		d.Close()
	}
	if s.f != nil {
		s.f.Close()
	}
	s.f, err = os.OpenFile(s.path, os.O_APPEND|os.O_WRONLY, 0o600)
	return err
}

// Close closes the file.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return nil
	}
	err := s.f.Close()
	s.f = nil
	return err
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
