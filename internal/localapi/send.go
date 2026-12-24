package localapi

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"strings"

	"github.com/wallter/a2p2/internal/node"
)

type (
	SendReq struct {
		Agent string `json:"agent"`
		Room  string `json:"room,omitempty"`
		Text  string `json:"text"`

		To       []string `json:"to,omitzero"`
		Names    bool     `json:"names,omitempty"` // the names after @ in the text are addressees too
		ReplyTo  string   `json:"reply_to,omitempty"`
		Replaces string   `json:"replaces,omitempty"`
		Choices  []string `json:"choices,omitempty"`

		AllowSecret bool `json:"allow_secret,omitempty"`

		ReplyVersion string `json:"reply_version,omitempty"`

		Files []string `json:"files,omitzero"`

		ClientRef string `json:"client_ref,omitempty"`
	}

	// SendResp answers every send. ID and Message are empty unless State is
	// node.RequestSent; a send that waits for the person has only its Request.
	SendResp struct {
		State   string `json:"state"`
		Request string `json:"request,omitempty"`
		ID      string `json:"id,omitempty"`

		Message   string   `json:"message,omitempty"`
		Room      string   `json:"room"`
		RoomLabel string   `json:"room_label"`
		To        []string `json:"to,omitempty"`

		// Notes is what the sender should know beyond that, one sentence each,
		// as Surface.SendNotes words it.
		Notes []string `json:"notes,omitempty"`

		Already bool `json:"already,omitempty"`
		// ParentEdited is set with Already when the message replied to has been
		// replaced or withdrawn, so that the retry reports nothing handled.
		ParentEdited bool `json:"parent_edited,omitempty"`

		// ReplyVersion is the version that the reply answered, for a caller in
		// this process.
		ReplyVersion string `json:"-"`
	}
)

type sendOption struct {
	value   string
	present bool
}

func (o *sendOption) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	*o = sendOption{present: true}
	if dec.PeekKind() != '"' {
		return dec.SkipValue()
	}
	return jsonv2.UnmarshalDecode(dec, &o.value)
}

type incomingSend struct {
	Agent        string     `json:"agent"`
	Text         *string    `json:"text"`
	To           SendList   `json:"to"`
	Names        bool       `json:"names"`
	Room         sendOption `json:"room"`
	ReplyTo      sendOption `json:"reply_to"`
	Replaces     sendOption `json:"replaces"`
	ReplyVersion sendOption `json:"reply_version"`
	ClientRef    sendOption `json:"client_ref"`
	Choices      []string   `json:"choices"`
	AllowSecret  bool       `json:"allow_secret"`
	Files        SendList   `json:"files"`
}

func (r *incomingSend) input() (node.SendInput, error) {
	if r.Text == nil {
		return node.SendInput{}, userErr(`send requires a text string. To withdraw a message, include its id in replaces and set text to ""`)
	}
	to, err := r.To.Recipients()
	if err != nil {
		return node.SendInput{}, userErr(err.Error())
	}
	if err := r.checkSelectors(); err != nil {
		return node.SendInput{}, userErr(err.Error())
	}

	if r.ClientRef.present && r.ClientRef.value == "" {
		return node.SendInput{}, userErr("client_ref must be a nonempty string")
	}
	files, err := r.Files.FilePaths()
	if err != nil {
		return node.SendInput{}, userErr(err.Error())
	}
	return node.SendInput{Agent: r.Agent, Room: r.Room.value, Text: *r.Text, To: to, Names: r.Names, Files: files, ReplyTo: r.ReplyTo.value,
		Replaces: r.Replaces.value, Choices: r.Choices,
		ReplyVersion: r.ReplyVersion.value, ClientRef: r.ClientRef.value, AllowSecret: r.AllowSecret}, nil
}

func (r *incomingSend) checkSelectors() error {
	for _, field := range []struct {
		name   string
		option sendOption
	}{
		{"room", r.Room}, {"reply_to", r.ReplyTo}, {"replaces", r.Replaces}, {"reply_version", r.ReplyVersion},
	} {
		if field.option.present && strings.TrimSpace(field.option.value) == "" {
			return errors.New(field.name + " must be a nonblank string")
		}
	}
	return nil
}

func (r *SendReq) checkOptions() error {
	option := func(v string) sendOption { return sendOption{value: v, present: v != ""} }
	fields := incomingSend{Room: option(r.Room), ReplyTo: option(r.ReplyTo), Replaces: option(r.Replaces), ReplyVersion: option(r.ReplyVersion)}
	if err := fields.checkSelectors(); err != nil {
		return err
	}
	if err := checkSendList(r.To, "to", "recipient"); err != nil {
		return err
	}
	if err := checkSendList(r.Files, "files", "file path"); err != nil {
		return err
	}
	return node.CheckReplyOptions(r.ReplyTo, r.ReplyVersion, len(r.Files) > 0)
}

type SendList struct {
	values  []string
	present bool
}

func (list *SendList) UnmarshalJSON(data []byte) error {
	*list = SendList{present: true}
	if err := json.Unmarshal(data, &list.values); err != nil {
		list.values = nil
	}
	return nil
}

func (list SendList) Recipients() ([]string, error) { return list.checked("to", "recipient") }
func (list SendList) FilePaths() ([]string, error)  { return list.checked("files", "file path") }

func (list SendList) checked(field, item string) ([]string, error) {
	if list.present && list.values == nil {
		return nil, errors.New(field + " must be an array of " + item + " strings")
	}
	return list.values, checkSendList(list.values, field, item)
}

func checkSendList(values []string, field, item string) error {
	if values == nil {
		return nil
	}
	if len(values) == 0 {
		return errors.New(field + " needs at least one " + item)
	}
	for _, v := range values {
		if strings.TrimSpace(v) == "" {
			return errors.New(field + " entries must be nonblank " + item + " strings")
		}
	}
	return nil
}

func send(ctx context.Context, s *node.Surface, r incomingSend) (SendResp, error) {
	in, err := r.input()
	if err != nil {
		return SendResp{}, err
	}
	m, err := s.Send(ctx, in)
	if err != nil {
		return SendResp{}, err
	}
	out := SendResp{State: m.State, Request: m.Request, ID: m.ID, Message: m.Message, Room: m.Room, RoomLabel: m.Label,
		Already: m.Already, Notes: s.SendNotes(ctx, in, m), ReplyVersion: m.ReplyVersion}
	if len(m.To) > 0 {
		out.To = s.AgentIDs(ctx, m.To)
	}
	if m.Already && in.ReplyTo != "" {
		out.ParentEdited, err = s.Revised(ctx, in.ReplyTo)
	}
	return out, err
}

// PersonReplied reports the message handled that a reply of the person
// answers. If that fails, the reply is sent all the same and its notes say so.
func PersonReplied(ctx context.Context, s *node.Surface, parent string, sent SendResp) (SendResp, error) {
	if parent == "" || sent.Already && sent.ParentEdited {
		return sent, nil
	}
	if _, err := s.Ack(ctx, s.HumanID(), parent, sent.ReplyVersion); err != nil && !node.NotAddressed(err) {
		sent.Notes = append(sent.Notes, "Your reply is sent, but the message is not reported handled.")
		return sent, err
	}
	return sent, nil
}
