// Package bridge is the personal Slack bridge (docs/BRIDGES.md, phase 1):
// questions this machine's agents ask the person go to the person's Slack
// DM, with the choices as buttons; the person's answer, a tap or text in
// the question's thread, goes back as a reply to the asking agent; other
// alerts go out as content-free notices. Phase 1 has one adapter, so the
// engine and Slack live together here; the platform interface is
// extracted when a second adapter lands (section 3.2).
package bridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"

	"github.com/wallter/a2p2/bridges/internal/a2p2"
	"github.com/wallter/a2p2/bridges/internal/config"
	"github.com/wallter/a2p2/bridges/internal/state"
)

const (
	// MaxAge: a question older than this takes no answers (B13), and
	// catch-up reads only younger threads (section 3.7).
	MaxAge = 7 * 24 * time.Hour
	// ReplayHorizon: a queued event older than this is reported, never
	// sent (C1 keeps client_ref 30 days).
	ReplayHorizon = 29 * 24 * time.Hour
	// MaxTyped is the most bytes of typed text taken in (B15).
	MaxTyped = 4000
	// AnswersPerMinute is the inbound rate limit (B15).
	AnswersPerMinute = 6
	// CatchUpMax is the most threads read at one reconnect (section 3.7).
	CatchUpMax = 20
	// catchUpOverlap is read again before each checkpoint (section 3.7).
	catchUpOverlap = 10 * time.Minute

	metaQuestion = "a2p2_question"
	metaNotice   = "a2p2_notice"
	viaSlack     = "[via slack]"
)

// Fixed replies; none carries a2p2 text.
const (
	textOnlyAnswers = "This bridge only takes answers to questions: reply in a question's thread, or tap a choice."
	textNoticeOnly  = "This notice takes no answers here: answer at the terminal or in a2p2 ui."
	textTooLong     = "That answer is longer than 4,000 bytes and was not sent. Answer more briefly, or at the terminal."
	textRate        = "More than 6 answers in a minute: later ones were not sent. Wait a minute and answer again."
	textInvite      = "That answer holds an a2p2 invite token, which this bridge does not relay. Nothing was sent."
	fallbackQ       = "a2p2: a question for you"
)

// Options configure an Engine. APIURL and Dialer are for tests; empty
// means Slack itself.
type Options struct {
	Config     config.Config
	Secrets    config.Secrets
	State      *state.Store
	A2P2       *a2p2.Client
	Log        *slog.Logger
	APIURL     string
	Dialer     *websocket.Dialer
	Now        func() time.Time
	Poll       time.Duration // default Config.Poll()
	RetryEvery time.Duration // inbound retry; default 5 s
	PostEvery  time.Duration // posts to the DM at most this often; default 1 s
}

// Engine runs one personal binding.
type Engine struct {
	o        Options
	log      *slog.Logger
	st       *state.Store
	a        *a2p2.Client
	api      *slack.Client
	sm       *socketmode.Client
	now      func() time.Time
	kick     chan struct{}
	catch    chan struct{}
	wrongApp chan struct{}

	agent, human, local string
	botUser, botID, dm  string

	mu       sync.Mutex
	rooms    map[string]string // room id to label
	answers  []time.Time       // B15 window
	rateSaid time.Time         // the last rate notice
	nextPost time.Time         // the DM's next posting slot
	onlySaid time.Time         // the last "only answers" reply
}

// New returns an engine; Run starts it.
func New(o Options) *Engine {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Poll == 0 {
		o.Poll = o.Config.Poll()
	}
	if o.RetryEvery == 0 {
		o.RetryEvery = 5 * time.Second
	}
	if o.PostEvery == 0 {
		o.PostEvery = time.Second
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	opts := []slack.Option{slack.OptionAppLevelToken(o.Secrets.AppToken)}
	if o.APIURL != "" {
		opts = append(opts, slack.OptionAPIURL(o.APIURL))
	}
	api := slack.New(o.Secrets.BotToken, opts...)
	var smOpts []socketmode.Option
	if o.Dialer != nil {
		smOpts = append(smOpts, socketmode.OptionDialer(o.Dialer))
	}
	return &Engine{o: o, log: o.Log, st: o.State, a: o.A2P2, api: api, sm: socketmode.New(api, smOpts...),
		now: o.Now, kick: make(chan struct{}, 1), catch: make(chan struct{}, 1), wrongApp: make(chan struct{}, 1),
		rooms: map[string]string{}}
}

// ErrCoreMissing: the daemon lacks C1 or C3, which the bridge needs.
var ErrCoreMissing = errors.New("a2p2-bridge needs a daemon with send client_ref (C1) and relay labels (C3)")

// Setup checks the daemon and Slack, registers the relay label and opens
// the DM. Run calls it.
func (e *Engine) Setup(ctx context.Context) error {
	st, err := e.a.Status(ctx)
	if err != nil {
		return fmt.Errorf("a2p2 status: %w", err)
	}
	var miss []string
	for _, f := range []string{a2p2.FeatureClientRef, a2p2.FeatureRelay} {
		if !st.Has(f) {
			miss = append(miss, f)
		}
	}
	if len(miss) > 0 {
		return fmt.Errorf("%w: daemon %s lacks %s", ErrCoreMissing, st.Version, strings.Join(miss, ", "))
	}
	e.human, e.local = st.Human, st.Local
	e.setRooms(st.Rooms)
	// C3: the daemon refuses a reserved label to any harness but relay,
	// and an unreserved one is refused here by the daemon too.
	if e.agent, err = e.a.Register(ctx, e.o.Config.LabelOrDefault()); err != nil {
		return fmt.Errorf("register the relay label %q (reserve it at a terminal with: a2p2 relay add %s): %w",
			e.o.Config.LabelOrDefault(), e.o.Config.LabelOrDefault(), err)
	}
	auth, err := e.api.AuthTestContext(ctx)
	if err != nil {
		return fmt.Errorf("slack auth.test: %s", redact(err))
	}
	if auth.TeamID != e.o.Config.Slack.TeamID {
		return fmt.Errorf("the bot token is for workspace %s, not the configured %s", auth.TeamID, e.o.Config.Slack.TeamID)
	}
	e.botUser, e.botID = auth.UserID, auth.BotID
	ch, _, _, err := e.api.OpenConversationContext(ctx, &slack.OpenConversationParameters{Users: []string{e.o.Config.Slack.Owner}})
	if err != nil {
		return fmt.Errorf("slack conversations.open with the owner: %s", redact(err))
	}
	e.dm = ch.ID
	return nil
}

func (e *Engine) setRooms(rs []a2p2.Room) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, r := range rs {
		e.rooms[r.ID] = r.Label
	}
}

func (e *Engine) roomLabel(id string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if l, ok := e.rooms[id]; ok {
		return l
	}
	return "a room"
}

// Run sets up, recovers and runs until ctx ends or Slack refuses the tokens.
func (e *Engine) Run(ctx context.Context) error {
	if err := e.Setup(ctx); err != nil {
		return err
	}
	// After a crash, an intent may have been posted: reconcile, never
	// post blind (B23).
	var pending []string
	e.st.View(func(s *state.Store) {
		for id, q := range s.Qs {
			if q.Post == state.Intent {
				pending = append(pending, id)
			}
		}
		for k, n := range s.Ns {
			if n.Post == state.Intent {
				pending = append(pending, "n:"+k)
			}
		}
	})
	for _, k := range pending {
		e.markUnknown(k)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	fatal := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); e.socketLoop(ctx, fatal) }()
	go func() { defer wg.Done(); e.eventLoop(ctx) }()
	go func() { defer wg.Done(); e.inboundLoop(ctx) }()
	e.kickInbound()
	t := time.NewTicker(e.o.Poll)
	defer t.Stop()
	compact := time.NewTicker(time.Hour)
	defer compact.Stop()
	var err error
	for {
		e.pollOnce(ctx)
		select {
		case <-ctx.Done():
		case err = <-fatal:
		case <-e.wrongApp:
			err = errors.New("the app-level token is for another Slack app than the configured app_id")
		case <-t.C:
			continue
		case <-compact.C:
			if err := e.st.Compact(); err != nil {
				e.log.Error("compact state", "err", err)
			}
			continue
		}
		break
	}
	cancel()
	wg.Wait()
	return err
}

func (e *Engine) markUnknown(k string) {
	if strings.HasPrefix(k, "n:") {
		e.st.Update(func(s *state.Store) (state.Row, error) {
			n := s.Ns[k[2:]]
			n.Post = state.Unknown
			return state.Row{N: &n}, nil
		})
		return
	}
	e.st.Update(func(s *state.Store) (state.Row, error) {
		q := s.Qs[k]
		q.Post = state.Unknown
		return state.Row{Q: &q}, nil
	})
}

// socketLoop keeps Socket Mode connected. A refused token ends the bridge.
func (e *Engine) socketLoop(ctx context.Context, fatal chan<- error) {
	back := time.Second
	for ctx.Err() == nil {
		err := e.sm.RunContext(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			switch err.Error() {
			case "invalid_auth", "account_inactive", "not_authed", "token_revoked":
				fatal <- fmt.Errorf("slack refused the app-level token: %s", err)
				return
			}
			e.log.Warn("socket mode", "err", redact(err))
		}
		select {
		case <-ctx.Done():
		case <-time.After(back):
		}
		if back < time.Minute {
			back *= 2
		}
	}
}

// eventLoop takes Socket Mode events: each envelope is written to the
// durable state and then acknowledged, within Slack's 3 seconds, and the
// work that needs the network happens after the ack (B19).
func (e *Engine) eventLoop(ctx context.Context) {
	for {
		var evt socketmode.Event
		select {
		case <-ctx.Done():
			return
		case evt = <-e.sm.Events:
		}
		var after []func(context.Context)
		ack := true
		switch evt.Type {
		case socketmode.EventTypeHello:
			// The app-level token's app must be the configured one.
			if evt.Request != nil && evt.Request.ConnectionInfo.AppID != "" &&
				evt.Request.ConnectionInfo.AppID != e.o.Config.Slack.AppID {
				e.log.Error("the app-level token is for another Slack app", "app", evt.Request.ConnectionInfo.AppID)
				select {
				case e.wrongApp <- struct{}{}:
				default:
				}
			}
		case socketmode.EventTypeConnected:
			select {
			case e.catch <- struct{}{}:
			default:
			}
			go e.catchUp(ctx)
		case socketmode.EventTypeInvalidAuth:
			e.log.Error("slack refused the app-level token")
		case socketmode.EventTypeEventsAPI:
			if ev, ok := evt.Data.(slackevents.EventsAPIEvent); ok {
				after, ack = e.onEvent(ev)
			}
		case socketmode.EventTypeInteractive:
			if cb, ok := evt.Data.(slack.InteractionCallback); ok {
				after, ack = e.onInteraction(cb)
			}
		}
		// An envelope whose answer could not be written is not acked:
		// Slack sends it again (B19).
		if ack && evt.Request != nil && evt.Request.EnvelopeID != "" {
			if err := e.sm.AckCtx(ctx, evt.Request.EnvelopeID, nil); err != nil {
				e.log.Warn("ack", "err", redact(err))
			}
		}
		if len(after) > 0 {
			e.kickInbound()
			go func() {
				for _, f := range after {
					f(ctx)
				}
			}()
		}
	}
}

func (e *Engine) kickInbound() {
	select {
	case e.kick <- struct{}{}:
	default:
	}
}

// ---- a2p2 to Slack ----

// pollOnce reads alerts once and brings the posts in line with them.
func (e *Engine) pollOnce(ctx context.Context) {
	alerts, err := e.a.Alerts(ctx)
	if err != nil {
		e.log.Warn("a2p2 alerts", "err", err)
		return
	}
	if st, err := e.a.Status(ctx); err == nil {
		e.setRooms(st.Rooms)
	}
	openQ := map[string]bool{}
	openN := map[string]bool{}
	for _, al := range alerts {
		if al.Kind == "question" {
			openQ[al.ID] = true
			e.question(ctx, al)
			continue
		}
		k := noticeKey(al)
		openN[k] = true
		e.notice(ctx, k, al)
	}
	now := e.now()
	var gone, stale, retry, unshown []state.Question
	var nGone, nRetry []state.Notice
	e.st.View(func(s *state.Store) {
		for _, q := range s.Qs {
			switch {
			case q.Post == state.Unknown || q.Post == "failed":
				retry = append(retry, q)
			case q.Closed == "" && !openQ[q.ID]:
				gone = append(gone, q)
			case q.Closed == "" && now.Sub(q.Created) > MaxAge:
				stale = append(stale, q)
			case q.Closed != "" && !q.Shown && q.Post == state.Posted:
				unshown = append(unshown, q)
			}
		}
		for _, n := range s.Ns {
			switch {
			case n.Post == state.Unknown || n.Post == "failed":
				nRetry = append(nRetry, n)
			case !n.Resolved && !openN[n.Key]:
				nGone = append(nGone, n)
			case n.Resolved && !n.Shown && n.Post == state.Posted:
				nGone = append(nGone, n)
			}
		}
	})
	for _, q := range retry {
		e.retryQuestion(ctx, q, openQ[q.ID])
	}
	for _, q := range gone {
		e.closeGone(ctx, q)
	}
	for _, q := range stale {
		e.close(ctx, q.ID, "expired")
	}
	for _, q := range unshown {
		e.show(ctx, q.ID)
	}
	for _, n := range nRetry {
		if !openN[n.Key] && n.Post == "failed" {
			n.Resolved, n.Post = true, state.Lost // never posted, no longer waiting
			e.st.Put(state.Row{N: &n})
			continue
		}
		e.retryNotice(ctx, n)
	}
	for _, n := range nGone {
		e.resolveNotice(ctx, n)
	}
}

func noticeKey(a a2p2.Alert) string {
	return a.Kind + ":" + a.Room + ":" + a.ID + ":" + a.Node
}

// question handles one open question alert.
func (e *Engine) question(ctx context.Context, al a2p2.Alert) {
	var q state.Question
	var known, skip bool
	e.st.View(func(s *state.Store) { q, known = s.Qs[al.ID]; skip = s.Skip[al.ID] })
	if skip || (known && (q.Closed != "" || q.Post != state.Posted)) {
		return
	}
	since, _ := time.Parse(time.RFC3339Nano, al.Since)
	if !known && (since.Before(e.o.Config.EnabledAt) || e.now().Sub(since) > MaxAge) {
		e.st.Put(state.Row{Skip: al.ID}) // B8: no backfill
		return
	}
	entry, ok, err := e.entry(ctx, al.ID)
	if err != nil {
		e.log.Warn("a2p2 thread", "err", err)
		return
	}
	if !ok {
		return
	}
	if known {
		if q.Full && entry.Version != q.Version {
			e.replaced(ctx, q, entry)
		}
		return
	}
	asker := entry.From
	if entry.Here {
		asker += " [this machine]"
	}
	// B6: only the person's own local questions carry their text.
	full := entry.Room == e.local && contains(entry.To, e.human) &&
		!hasInvite(entry.Text) && !hasInvite(strings.Join(entry.Choices, "\n"))
	q = state.Question{ID: al.ID, Version: entry.Version, Room: entry.Room, Created: since, Asker: asker,
		Full: full, Post: state.Intent, Attempts: 1, IntentAt: e.now()}
	if full {
		q.Text, q.Choices, q.Nonce = entry.Text, entry.Choices, nonce()
	}
	if err := e.st.Put(state.Row{Q: &q}); err != nil {
		e.log.Error("state", "err", err)
		return
	}
	e.postQuestion(ctx, q)
}

// entry reads the question itself from its thread, by id.
func (e *Engine) entry(ctx context.Context, id string) (a2p2.Entry, bool, error) {
	es, err := e.a.Thread(ctx, e.agent, id)
	if err != nil {
		if a2p2.Code(err) == "not_found" {
			return a2p2.Entry{}, false, nil
		}
		return a2p2.Entry{}, false, err
	}
	for _, x := range es {
		if x.ID == id {
			return x, true, nil
		}
	}
	return a2p2.Entry{}, false, nil
}

func (e *Engine) questionBlocks(q state.Question, footer string) []slack.Block {
	if !q.Full {
		line := "A question waits for you in room " + name(e.roomLabel(q.Room)) + ": answer at the terminal or in a2p2 ui."
		if footer != "" {
			line = "A question in room " + name(e.roomLabel(q.Room)) + " is no longer waiting."
		}
		return noticeBlocks(line)
	}
	if q.Closed == "withdrawn" {
		return noticeBlocks("This question was withdrawn by the agent that asked it.")
	}
	return questionBlocks(q.Asker, q.Text, q.Choices, q.ID, q.Version, q.Nonce, footer)
}

func (e *Engine) postQuestion(ctx context.Context, q state.Question) {
	ch, ts, err := e.post(ctx, e.questionBlocks(q, ""), fallbackQ, metaQuestion, q.ID)
	e.st.Update(func(s *state.Store) (state.Row, error) {
		cur := s.Qs[q.ID]
		cur.Post, cur.Channel, cur.TS = outcome(err), ch, ts
		return state.Row{Q: &cur}, nil
	})
	if err != nil {
		e.log.Warn("slack post", "question", short(q.ID), "outcome", outcome(err), "err", redact(err))
	}
}

// outcome is the state a post's error leaves: posted, failed (Slack said
// no, so nothing was posted) or unknown (the answer was lost).
func outcome(err error) string {
	if err == nil {
		return state.Posted
	}
	var se slack.SlackErrorResponse
	var rl *slack.RateLimitedError
	var sc slack.StatusCodeError
	switch {
	case errors.As(err, &se) && (se.Err == "internal_error" || se.Err == "fatal_error"):
		return state.Unknown // Slack says these can follow a post that was made
	case errors.As(err, &se), errors.As(err, &rl):
		return "failed"
	case errors.As(err, &sc) && sc.Code >= 400 && sc.Code < 500:
		return "failed"
	}
	return state.Unknown
}

// post makes one post with its metadata, so that a post whose answer was
// lost can be found again (B23).
func (e *Engine) post(ctx context.Context, blocks []slack.Block, fallback, meta, key string) (string, string, error) {
	if err := e.pace(ctx); err != nil {
		return "", "", err
	}
	ch, ts, err := e.api.PostMessageContext(ctx, e.dm,
		slack.MsgOptionBlocks(blocks...),
		slack.MsgOptionText(fallback, false),
		slack.MsgOptionLinkNames(false),
		slack.MsgOptionDisableLinkUnfurl(),
		slack.MsgOptionDisableMediaUnfurl(),
		slack.MsgOptionMetadata(slack.SlackMetadata{EventType: meta, EventPayload: map[string]any{"key": key}}))
	e.paced(err)
	return ch, ts, err
}

// pace waits for the DM's next posting slot: about one post a second, and
// none before a Retry-After Slack gave has passed (section 4.8).
func (e *Engine) pace(ctx context.Context) error {
	e.mu.Lock()
	wait := time.Until(e.nextPost)
	if wait < 0 {
		wait = 0
	}
	e.nextPost = time.Now().Add(wait + e.o.PostEvery)
	e.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(wait):
		return nil
	}
}

func (e *Engine) paced(err error) {
	var rl *slack.RateLimitedError
	if errors.As(err, &rl) {
		e.mu.Lock()
		if t := time.Now().Add(rl.RetryAfter); t.After(e.nextPost) {
			e.nextPost = t
		}
		e.mu.Unlock()
	}
}

func (e *Engine) update(ctx context.Context, ts string, blocks []slack.Block, fallback string) error {
	_, _, _, err := e.api.UpdateMessageContext(ctx, e.dm, ts,
		slack.MsgOptionBlocks(blocks...), slack.MsgOptionText(fallback, false), slack.MsgOptionLinkNames(false))
	return err
}

// reply posts a fixed line, in a thread when ts is set. At most once.
func (e *Engine) reply(ctx context.Context, threadTS, text string) {
	opts := []slack.MsgOption{slack.MsgOptionText(text, false), slack.MsgOptionLinkNames(false),
		slack.MsgOptionDisableLinkUnfurl(), slack.MsgOptionDisableMediaUnfurl()}
	if threadTS != "" {
		opts = append(opts, slack.MsgOptionTS(threadTS))
	}
	if _, _, err := e.api.PostMessageContext(ctx, e.dm, opts...); err != nil {
		e.log.Warn("slack reply", "err", redact(err))
	}
}

// find looks in the DM, from just before since, for the bridge's own post
// with this metadata.
func (e *Engine) find(ctx context.Context, meta, key string, since time.Time) (string, bool, error) {
	p := &slack.GetConversationHistoryParameters{ChannelID: e.dm, IncludeAllMetadata: true, Limit: 200,
		Oldest: fmt.Sprintf("%d.000000", since.Add(-time.Minute).Unix())}
	for {
		h, err := e.api.GetConversationHistoryContext(ctx, p)
		if err != nil {
			return "", false, err
		}
		for _, m := range h.Messages {
			if (m.User == e.botUser || (e.botID != "" && m.BotID == e.botID)) && m.Metadata.EventType == meta &&
				fmt.Sprint(m.Metadata.EventPayload["key"]) == key {
				return m.Timestamp, true, nil
			}
		}
		if !h.HasMore || h.ResponseMetaData.NextCursor == "" {
			return "", false, nil
		}
		p.Cursor = h.ResponseMetaData.NextCursor
	}
}

// retryQuestion settles a post that failed or whose outcome is unknown:
// a failed post is made again; an unknown one is looked for first, and
// made once more only if it is not there. A second unknown is reported
// and left (B23).
func (e *Engine) retryQuestion(ctx context.Context, q state.Question, open bool) {
	if q.Post == state.Unknown {
		ts, ok, err := e.find(ctx, metaQuestion, q.ID, q.IntentAt)
		if err != nil {
			return // try again at the next poll
		}
		if ok {
			e.st.Update(func(s *state.Store) (state.Row, error) {
				cur := s.Qs[q.ID]
				cur.Post, cur.Channel, cur.TS = state.Posted, e.dm, ts
				return state.Row{Q: &cur}, nil
			})
			if q.Closed != "" {
				e.show(ctx, q.ID)
			}
			return
		}
		if q.Attempts >= 2 {
			e.log.Error("a question's post is still unknown after two attempts; it is not posted again: see a2p2 ui", "question", short(q.ID))
			e.st.Update(func(s *state.Store) (state.Row, error) {
				cur := s.Qs[q.ID]
				cur.Post = state.Lost
				return state.Row{Q: &cur}, nil
			})
			return
		}
		q.Attempts++
	}
	if q.Closed != "" {
		return // nothing to ask any more
	}
	if !open {
		// Withdrawn or answered at the terminal before it was ever
		// posted: never post it now.
		q.Closed, q.ClosedAt, q.Nonce, q.Post = "closed", e.now(), "", state.Lost
		e.st.Put(state.Row{Q: &q})
		return
	}
	entry, ok, err := e.entry(ctx, q.ID)
	if err != nil || !ok {
		return
	}
	if q.Full && entry.Version != q.Version { // post what is asked now
		q.Version, q.Text, q.Choices, q.Nonce = entry.Version, entry.Text, entry.Choices, nonce()
		if hasInvite(q.Text) || hasInvite(strings.Join(q.Choices, "\n")) {
			q.Full, q.Text, q.Choices, q.Nonce = false, "", nil, ""
		}
	}
	q.Post, q.IntentAt = state.Intent, e.now()
	if err := e.st.Put(state.Row{Q: &q}); err != nil {
		return
	}
	e.postQuestion(ctx, q)
}

// replaced edits an open question's post to its new text, with a new
// nonce: taps on the old buttons are refused (B13).
//
// The post is edited first and the new version saved only after: while
// the post still shows the old text, an answer carries the old version and
// the daemon refuses it (reply_version), which reopens the question. The
// row is saved only if no answer was taken meanwhile.
func (e *Engine) replaced(ctx context.Context, old state.Question, entry a2p2.Entry) {
	q := old
	q.Version, q.Text, q.Choices, q.Nonce = entry.Version, entry.Text, entry.Choices, nonce()
	if hasInvite(q.Text) || hasInvite(strings.Join(q.Choices, "\n")) {
		q.Full, q.Text, q.Choices, q.Nonce = false, "", nil, ""
	}
	if err := e.update(ctx, q.TS, e.questionBlocks(q, ""), fallbackQ); err != nil {
		e.log.Warn("slack update", "question", short(q.ID), "err", redact(err))
		return // tried again at the next poll
	}
	e.st.Update(func(s *state.Store) (state.Row, error) {
		cur := s.Qs[q.ID]
		if cur.Version != old.Version || cur.Nonce != old.Nonce || cur.Closed != "" {
			return state.Row{}, nil // an answer was taken meanwhile; it is checked by version
		}
		return state.Row{Q: &q}, nil
	})
}

// closeGone closes a question whose alert is gone: withdrawn by its
// asker, or answered or dismissed at the terminal.
func (e *Engine) closeGone(ctx context.Context, q state.Question) {
	entry, ok, err := e.entry(ctx, q.ID)
	if err != nil {
		return
	}
	why := "closed"
	if !ok || entry.Kind != "message" {
		why = "withdrawn"
	}
	e.close(ctx, q.ID, why)
}

func (e *Engine) close(ctx context.Context, id, why string) {
	e.st.Update(func(s *state.Store) (state.Row, error) {
		q := s.Qs[id]
		if q.Closed != "" {
			return state.Row{}, nil
		}
		q.Closed, q.ClosedAt, q.Nonce, q.Shown = why, e.now(), "", false
		return state.Row{Q: &q}, nil
	})
	e.show(ctx, id)
}

var footers = map[string]string{
	"closed":   "Closed at the terminal (answered or dismissed there). Nothing more is taken here.",
	"expired":  "Older than 7 days: answer at the terminal or in a2p2 ui.",
	"answered": "Answered from Slack: ",
	"pending":  "Answer taken, being sent to the agent: ",
}

// show edits a closed question's post to say what became of it and
// removes its buttons (B13).
func (e *Engine) show(ctx context.Context, id string) {
	var q state.Question
	e.st.View(func(s *state.Store) { q = s.Qs[id] })
	if q.Post != state.Posted || q.Closed == "" {
		return
	}
	f := footers[q.Closed]
	if q.Closed == "answered" {
		if !q.Delivered {
			f = footers["pending"]
		}
		f += cut(escape(q.Answer, false), 200)
	}
	if err := e.update(ctx, q.TS, e.questionBlocks(q, f), fallbackQ); err != nil {
		e.log.Warn("slack update", "question", short(id), "err", redact(err))
		return
	}
	e.st.Update(func(s *state.Store) (state.Row, error) {
		cur := s.Qs[id]
		// What was just shown may be older than what another show wrote
		// before it: then the next poll shows the post again.
		cur.Shown = cur.Closed == q.Closed && cur.Delivered == q.Delivered
		return state.Row{Q: &cur}, nil
	})
}

// notice posts a content-free notice of an alert once (B6, U2).
func (e *Engine) notice(ctx context.Context, key string, al a2p2.Alert) {
	var known bool
	e.st.View(func(s *state.Store) { _, known = s.Ns[key] })
	if known {
		return
	}
	since, _ := time.Parse(time.RFC3339Nano, al.Since)
	if !since.IsZero() && since.Before(e.o.Config.EnabledAt) {
		return
	}
	n := state.Notice{Key: key, Kind: al.Kind, Room: al.Room, Text: noticeText(al.Kind, e.roomLabel(al.Room)),
		Post: state.Intent, Attempts: 1, IntentAt: e.now(), At: e.now()}
	if err := e.st.Put(state.Row{N: &n}); err != nil {
		return
	}
	e.postNotice(ctx, n)
}

func noticeText(kind, room string) string {
	room = name(room)
	switch kind {
	case "request":
		return "a2p2: a request waits for your decision at the terminal (room " + room + "). Approvals stay at the terminal."
	case "fork":
		return "a2p2: conflicting copies of a message were found in room " + room + ": see a2p2 status at the terminal."
	case "missing":
		return "a2p2: a message's text has not arrived in room " + room + " for a day: see a2p2 status at the terminal."
	case "removed":
		return "a2p2: the other members of room " + room + " may have removed this machine: see a2p2 status."
	case "network":
		return "a2p2: networking needs a look: see a2p2 status at the terminal."
	}
	return "a2p2: something waits for you at the terminal: see a2p2 status."
}

func (e *Engine) postNotice(ctx context.Context, n state.Notice) {
	ch, ts, err := e.post(ctx, noticeBlocks(n.Text), n.Text, metaNotice, n.Key)
	e.st.Update(func(s *state.Store) (state.Row, error) {
		cur := s.Ns[n.Key]
		cur.Post, cur.Channel, cur.TS = outcome(err), ch, ts
		return state.Row{N: &cur}, nil
	})
	if err != nil {
		e.log.Warn("slack post notice", "kind", n.Kind, "outcome", outcome(err), "err", redact(err))
	}
}

func (e *Engine) retryNotice(ctx context.Context, n state.Notice) {
	if n.Post == state.Unknown {
		ts, ok, err := e.find(ctx, metaNotice, n.Key, n.IntentAt)
		if err != nil {
			return
		}
		if ok {
			e.st.Update(func(s *state.Store) (state.Row, error) {
				cur := s.Ns[n.Key]
				cur.Post, cur.Channel, cur.TS = state.Posted, e.dm, ts
				return state.Row{N: &cur}, nil
			})
			return
		}
		if n.Attempts >= 2 {
			e.log.Error("a notice's post is still unknown after two attempts; it is not posted again", "kind", n.Kind)
			n.Post = state.Lost
			e.st.Put(state.Row{N: &n})
			return
		}
		n.Attempts++
	}
	if n.Resolved {
		return
	}
	n.Post, n.IntentAt = state.Intent, e.now()
	if err := e.st.Put(state.Row{N: &n}); err != nil {
		return
	}
	e.postNotice(ctx, n)
}

func (e *Engine) resolveNotice(ctx context.Context, n state.Notice) {
	n.Resolved = true
	if n.Post == state.Posted {
		if err := e.update(ctx, n.TS, noticeBlocks(n.Text+" (no longer waiting)"), n.Text); err != nil {
			e.log.Warn("slack update notice", "err", redact(err))
			e.st.Put(state.Row{N: &n})
			return
		}
		n.Shown = true
	}
	e.st.Put(state.Row{N: &n})
}

// ---- Slack to a2p2 ----

// fromOwner checks an event against the configured installation, DM and
// person, by their ids (B12).
func (e *Engine) installation(app, team string) bool {
	return app == e.o.Config.Slack.AppID && team == e.o.Config.Slack.TeamID
}

// allow reports whether one more answer fits the rate (B15), and whether
// the person should be told it does not (once a window).
func (e *Engine) allow() (ok, tell bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	keep := e.answers[:0]
	for _, t := range e.answers {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	e.answers = keep
	if len(e.answers) >= AnswersPerMinute {
		tell = now.Sub(e.rateSaid) >= time.Minute
		if tell {
			e.rateSaid = now
		}
		return false, tell
	}
	e.answers = append(e.answers, now)
	return true, false
}

// onInteraction takes a button tap. It runs before the ack, so it only
// writes the state; replies and edits come back as functions to run after.
func (e *Engine) onInteraction(cb slack.InteractionCallback) ([]func(context.Context), bool) {
	if cb.Type != slack.InteractionTypeBlockActions {
		return nil, true
	}
	ch := cb.Channel.ID
	if ch == "" {
		ch = cb.Container.ChannelID
	}
	msgTS := cb.Container.MessageTs
	if msgTS == "" {
		msgTS = cb.Message.Timestamp
	}
	if !e.installation(cb.APIAppID, cb.Team.ID) || ch != e.dm || cb.User.ID != e.o.Config.Slack.Owner {
		e.log.Warn("ignored a tap from outside the binding", "user", cb.User.ID, "team", cb.Team.ID, "app", cb.APIAppID)
		return nil, true
	}
	var after []func(context.Context)
	for _, act := range cb.ActionCallback.BlockActions {
		t, ok := parseButton(act.Value)
		if !ok {
			continue
		}
		ref := fmt.Sprintf("slack:%s:%s:%s:button:%s", cb.Team.ID, ch, msgTS, t.Nonce)
		var refused, qid string
		var rateTell bool
		err := e.st.Update(func(s *state.Store) (state.Row, error) {
			if _, dup := s.In[ref]; dup {
				return state.Row{}, nil // the same tap again
			}
			q, ok := s.Qs[t.ID]
			in := state.Inbound{Ref: ref, Question: t.ID, Version: t.Version, ThreadTS: msgTS, At: e.now()}
			switch {
			case !ok || !q.Full || q.TS != msgTS || t.Index >= len(q.Choices):
				refused = "unknown"
			case q.Closed != "":
				refused = q.Closed
			case q.Nonce == "" || q.Nonce != t.Nonce || q.Version != t.Version:
				refused = "changed"
			case e.now().Sub(q.Created) > MaxAge:
				refused = "expired"
			}
			if refused == "" {
				if ok, tell := e.allow(); !ok {
					refused, rateTell = "rate", tell
				}
			}
			if refused != "" {
				// Keyed by this tap, so a later tap on the same button
				// (after the rate window, say) is still taken.
				in.Ref = ref + ":refused:" + cb.ActionTs
				if _, dup := s.In[in.Ref]; dup {
					refused = "dup"
					return state.Row{}, nil
				}
				in.State, in.Result = state.Refused, refused
				return state.Row{In: &in}, nil
			}
			qid = q.ID
			q.Answered, q.Answer, q.Closed, q.ClosedAt, q.Nonce, q.Shown = true, q.Choices[t.Index], "answered", e.now(), "", false
			in.State, in.Text = state.Queued, q.Choices[t.Index] // a button sends the choice's exact text
			return state.Row{Q: &q, In: &in}, nil
		})
		if err != nil {
			e.log.Error("state: the tap is not acked", "err", err)
			return nil, false
		}
		switch {
		case qid != "":
			e.log.Info("answer queued", "question", short(qid), "by", "button")
			after = append(after, func(context.Context) {}) // wakes the sender now
		case refused == "unknown" || refused == "" || refused == "dup":
		case refused == "rate":
			if rateTell {
				after = append(after, func(ctx context.Context) { e.reply(ctx, msgTS, textRate) })
			}
		case refused == "changed":
			// Show the post as it is now: current text and buttons.
			id := t.ID
			after = append(after, func(ctx context.Context) {
				var q state.Question
				e.st.View(func(s *state.Store) { q = s.Qs[id] })
				if q.Closed == "" && q.Post == state.Posted {
					e.update(ctx, q.TS, e.questionBlocks(q, ""), fallbackQ)
				}
			})
		default:
			id := t.ID
			after = append(after, func(ctx context.Context) { e.show(ctx, id) })
		}
	}
	return after, true
}

// onEvent takes a message event: typed text in a question's thread.
func (e *Engine) onEvent(ev slackevents.EventsAPIEvent) ([]func(context.Context), bool) {
	if ev.Type != slackevents.CallbackEvent {
		return nil, true
	}
	m, ok := ev.InnerEvent.Data.(*slackevents.MessageEvent)
	if !ok {
		return nil, true
	}
	if !e.installation(ev.APIAppID, ev.TeamID) {
		e.log.Warn("ignored an event from another installation", "team", ev.TeamID, "app", ev.APIAppID)
		return nil, true
	}
	return e.typed(ev.TeamID, m.Channel, m.User, m.SubType, botOf(m), m.TimeStamp, m.ThreadTimeStamp, m.Text, false)
}

func botOf(m *slackevents.MessageEvent) string {
	if m.Message != nil {
		return m.Message.BotID
	}
	return ""
}

// typed takes one message from the DM, live or from catch-up (history).
// It reports false when the answer could not be written.
func (e *Engine) typed(team, ch, user, subtype, botID, ts, threadTS, text string, history bool) ([]func(context.Context), bool) {
	// Loops: the bridge's own posts by its ids, never by text (3.6).
	if ch != e.dm || subtype != "" || botID != "" || user == e.botUser {
		return nil, true
	}
	if user != e.o.Config.Slack.Owner {
		e.log.Warn("ignored a message from another user", "user", user)
		return nil, true
	}
	ref := fmt.Sprintf("slack:%s:%s:%s:answer", team, ch, ts)
	text = unescapeSlack(text)
	var refused, qid string
	var rateTell bool
	err := e.st.Update(func(s *state.Store) (state.Row, error) {
		if _, dup := s.In[ref]; dup {
			return state.Row{}, nil
		}
		var q state.Question
		found := false
		if threadTS != "" {
			for _, x := range s.Qs {
				if x.TS == threadTS && x.Post == state.Posted {
					q, found = x, true
					break
				}
			}
		}
		in := state.Inbound{Ref: ref, ThreadTS: threadTS, At: e.now()}
		switch {
		case !found:
			refused = "only_answers"
		case !q.Full:
			refused = "notice"
		case q.Closed != "":
			refused = q.Closed
		case e.now().Sub(q.Created) > MaxAge:
			refused = "expired"
		case len(text) > MaxTyped:
			refused = "too_long"
		case hasInvite(text):
			refused = "invite"
		case strings.TrimSpace(text) == "":
			refused = "empty"
		}
		if refused == "" {
			if ok, tell := e.allow(); !ok {
				refused, rateTell = "rate", tell
			}
		}
		if history && found && ts > q.Checkpoint {
			q.Checkpoint = ts // live traffic never moves it past unread history
		}
		if refused != "" {
			in.State, in.Result = state.Refused, refused
			if found {
				in.Question = q.ID
				return state.Row{Q: &q, In: &in}, nil
			}
			return state.Row{In: &in}, nil
		}
		qid = q.ID
		answer := viaSlack + "\n" + text
		q.Answered, q.Answer, q.Closed, q.ClosedAt, q.Nonce, q.Shown = true, text, "answered", e.now(), "", false
		in.Question, in.Version, in.Text, in.State = q.ID, q.Version, answer, state.Queued
		return state.Row{Q: &q, In: &in}, nil
	})
	if err != nil {
		e.log.Error("state: the message is not acked", "err", err)
		return nil, false
	}
	if qid != "" {
		e.log.Info("answer queued", "question", short(qid), "by", "thread")
		return []func(context.Context){func(context.Context) {}}, true
	}
	var line string
	where := threadTS
	switch refused {
	case "":
		return nil, true
	case "only_answers":
		e.mu.Lock()
		tell := e.now().Sub(e.onlySaid) >= time.Minute
		if tell {
			e.onlySaid = e.now()
		}
		e.mu.Unlock()
		if !tell {
			return nil, true
		}
		line, where = textOnlyAnswers, ""
	case "notice":
		line = textNoticeOnly
	case "too_long":
		line = textTooLong
	case "invite":
		line = textInvite
	case "rate":
		if !rateTell {
			return nil, true
		}
		line = textRate
	case "empty":
		return nil, true
	default:
		line = "This question is " + map[string]string{"answered": "already answered", "closed": "closed at the terminal",
			"withdrawn": "withdrawn", "expired": "older than 7 days"}[refused] + ": nothing was sent."
	}
	return []func(context.Context){func(ctx context.Context) { e.reply(ctx, where, line) }}, true
}

// unescapeSlack turns Slack's escaped text back into what was typed.
func unescapeSlack(s string) string {
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&").Replace(s)
}

// catchUp reads the threads of open questions after a (re)connect, for
// typed answers sent while the bridge was away (section 3.7). Taps made
// then are lost; Slack showed the person an error (B20).
func (e *Engine) catchUp(ctx context.Context) {
	select {
	case <-e.catch:
	default:
		return // another catch-up took the signal
	}
	var open []state.Question
	now := e.now()
	e.st.View(func(s *state.Store) {
		for _, q := range s.Qs {
			if q.Full && q.Post == state.Posted && q.Closed == "" && now.Sub(q.Created) <= MaxAge {
				open = append(open, q)
			}
		}
	})
	sort.Slice(open, func(i, j int) bool { return open[i].Created.After(open[j].Created) })
	if len(open) > CatchUpMax {
		open = open[:CatchUpMax]
	}
	var after []func(context.Context)
	for _, q := range open {
		oldest := q.TS
		if q.Checkpoint != "" {
			oldest = tsMinus(q.Checkpoint, catchUpOverlap)
		}
		p := &slack.GetConversationRepliesParameters{ChannelID: e.dm, Timestamp: q.TS, Oldest: oldest, Limit: 200}
		for {
			msgs, more, cursor, err := e.api.GetConversationRepliesContext(ctx, p)
			if err != nil {
				e.log.Warn("slack catch-up", "question", short(q.ID), "err", redact(err))
				break
			}
			for _, m := range msgs {
				if m.Timestamp == q.TS {
					continue
				}
				fs, _ := e.typed(e.o.Config.Slack.TeamID, e.dm, m.User, m.SubType, m.BotID, m.Timestamp, q.TS, m.Text, true)
				after = append(after, fs...)
			}
			if !more || cursor == "" {
				break
			}
			p.Cursor = cursor
		}
	}
	e.kickInbound()
	for _, f := range after {
		f(ctx)
	}
}

// tsMinus is a Slack ts moved back by d.
func tsMinus(ts string, d time.Duration) string {
	var sec, frac int64
	fmt.Sscanf(ts, "%d.%d", &sec, &frac)
	return fmt.Sprintf("%d.%06d", sec-int64(d/time.Second), frac)
}

// inboundLoop sends queued answers to a2p2, each once by its client_ref
// (C1), retrying while the daemon is unavailable (B23).
func (e *Engine) inboundLoop(ctx context.Context) {
	t := time.NewTicker(e.o.RetryEvery)
	defer t.Stop()
	for {
		e.sendQueued(ctx)
		select {
		case <-ctx.Done():
			return
		case <-e.kick:
		case <-t.C:
		}
	}
}

func (e *Engine) sendQueued(ctx context.Context) {
	var queued []state.Inbound
	e.st.View(func(s *state.Store) {
		for _, in := range s.In {
			if in.State == state.Queued {
				queued = append(queued, in)
			}
		}
	})
	sort.Slice(queued, func(i, j int) bool { return queued[i].At.Before(queued[j].At) })
	for _, in := range queued {
		if ctx.Err() != nil {
			return
		}
		if e.now().Sub(in.At) > ReplayHorizon {
			in.State, in.Result = state.Failed, "older than the replay horizon"
			e.st.Put(state.Row{In: &in})
			e.log.Error("a queued answer is older than 29 days and was not sent", "question", short(in.Question))
			e.reopen(ctx, in, &a2p2.Error{Code: "too_old"})
			continue
		}
		resp, err := e.a.Send(ctx, a2p2.SendReq{Agent: e.agent, Text: in.Text, ReplyTo: in.Question,
			ReplyVersion: in.Version, ClientRef: in.Ref})
		if err != nil && a2p2.Retryable(err) {
			e.log.Warn("a2p2 send, will retry", "question", short(in.Question), "err", err)
			continue
		}
		if err != nil {
			in.State, in.Result = state.Failed, a2p2.Code(err)
			e.st.Put(state.Row{In: &in})
			e.log.Warn("a2p2 refused an answer", "question", short(in.Question), "code", a2p2.Code(err))
			e.reopen(ctx, in, err)
			continue
		}
		in.State, in.Result = state.Done, resp.ID
		e.st.Update(func(s *state.Store) (state.Row, error) {
			q := s.Qs[in.Question]
			if q.Closed != "answered" {
				return state.Row{In: &in}, nil
			}
			q.Delivered, q.Shown = true, false
			return state.Row{Q: &q, In: &in}, nil
		})
		e.log.Info("answer sent", "question", short(in.Question), "message", short(resp.ID), "already", resp.Already)
		e.show(ctx, in.Question)
	}
}

// reopen is what follows an answer a2p2 refused: the question is read
// again; if it is still open, its post shows it as it is now with new
// buttons and the person is told the answer was not sent.
func (e *Engine) reopen(ctx context.Context, in state.Inbound, why error) {
	entry, ok, err := e.entry(ctx, in.Question)
	if err != nil {
		return
	}
	var q state.Question
	e.st.Update(func(s *state.Store) (state.Row, error) {
		q = s.Qs[in.Question]
		if !ok || entry.Kind != "message" {
			q.Closed, q.Answered, q.Answer, q.Shown = "withdrawn", false, "", false
			return state.Row{Q: &q}, nil
		}
		q.Version, q.Text, q.Choices = entry.Version, entry.Text, entry.Choices
		q.Answered, q.Answer, q.Closed, q.Shown, q.Nonce = false, "", "", false, nonce()
		if hasInvite(q.Text) || hasInvite(strings.Join(q.Choices, "\n")) { // B10, as at the first post
			q.Full, q.Text, q.Choices, q.Nonce = false, "", nil, ""
		}
		return state.Row{Q: &q}, nil
	})
	line := "Your answer was not sent: the question changed. Read it again above and answer."
	if q.Closed == "withdrawn" {
		line = "Your answer was not sent: the question was withdrawn."
		e.show(ctx, q.ID)
	} else if q.Post == state.Posted {
		e.update(ctx, q.TS, e.questionBlocks(q, ""), fallbackQ)
	}
	if a2p2.Code(why) != "not_shown" && q.Closed != "withdrawn" {
		line = "Your answer was not sent (a2p2 said " + a2p2.Code(why) + "). Answer again, or at the terminal."
	}
	e.reply(ctx, q.TS, line)
}

// ---- helpers ----

func nonce() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

var tokenRE = regexp.MustCompile(`x(ox[a-z]|app)-[A-Za-z0-9-]+`)

// redact is an error as the bridge logs it: no URL, query or token (B25).
func redact(err error) string {
	if err == nil {
		return ""
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		msg := ue.Op + ": " + ue.Err.Error()
		var oe *net.OpError
		if errors.As(ue.Err, &oe) {
			msg = ue.Op + ": " + oe.Op + ": " + oe.Err.Error()
		}
		return tokenRE.ReplaceAllString(msg, "[token]")
	}
	return tokenRE.ReplaceAllString(err.Error(), "[token]")
}
