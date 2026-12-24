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
	Room         sendOption `json:"room"`
	ReplyTo      sendOption `json:"reply_to"`
	Replaces     sendOption `json:"replaces"`
	ReplyVersion sendOption `json:"reply_version"`
	ClientRef    sendOption `json:"client_ref"`
	Thread       bool       `json:"thread"`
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
	return node.SendInput{Agent: r.Agent, Room: r.Room.value, Text: *r.Text, To: to, Files: files, ReplyTo: r.ReplyTo.value,
		Replaces: r.Replaces.value, Choices: r.Choices, Thread: r.Thread,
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
	return node.CheckReplyOptions(r.ReplyTo, r.ReplyVersion, r.Thread, len(r.Files) > 0)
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
	// A send still waiting for the person settles in Surface.Confirm.
	if m.State == node.RequestSent && in.ReplyTo != "" && m.ReplyVersion != "" {
		s.Answered(ctx, in.Agent, in.ReplyTo, m.ReplyVersion)
	}
	out := SendResp{State: m.State, Request: m.Request, ID: m.ID, Message: m.Message, Room: m.Room, RoomLabel: m.Label,
		Already: m.Already, Notes: s.SendNotes(ctx, in, m)}
	if len(m.To) > 0 {
		out.To = s.AgentIDs(ctx, m.To)
	}
	if m.Already && in.ReplyTo != "" {
		out.ParentEdited, err = s.Revised(ctx, in.ReplyTo)
	}
	return out, err
}
