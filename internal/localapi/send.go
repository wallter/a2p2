package localapi

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/wallter/a2p2/internal/node"
)

// A supplied null must not silently select the default. Reset the value
// for every occurrence since decoding null into a string leaves it alone.
type sendOption struct {
	value   string
	present bool
}

func (o *sendOption) UnmarshalJSON(data []byte) error {
	*o = sendOption{present: true}
	// Leave non-strings blank so input can name the offending field.
	if len(data) == 0 || data[0] != '"' {
		return nil
	}
	return json.Unmarshal(data, &o.value)
}

// Keep the receiving shape separate from SendReq. Clients omit zero-value
// options, but the daemon must distinguish them from explicit JSON values.
type incomingSend struct {
	Agent        string          `json:"agent"`
	Text         *string         `json:"text"`
	To           json.RawMessage `json:"to"`
	Room         sendOption      `json:"room"`
	ReplyTo      sendOption      `json:"reply_to"`
	Replaces     sendOption      `json:"replaces"`
	ReplyVersion sendOption      `json:"reply_version"`
	ClientRef    sendOption      `json:"client_ref"`
	AskHandled   bool            `json:"ask_handled"`
	Thread       bool            `json:"thread"`
	Choices      []string        `json:"choices"`
	Files        json.RawMessage `json:"files"`
}

func (r *incomingSend) input() (node.SendInput, error) {
	if r.Text == nil {
		return node.SendInput{}, userErr(`send requires a text string. To withdraw a message, include its id in replaces and set text to ""`)
	}
	to, err := ParseRecipients(r.To)
	if err != nil {
		return node.SendInput{}, userErr(err.Error())
	}
	if err := r.checkSelectors(); err != nil {
		return node.SendInput{}, userErr(err.Error())
	}
	// A space is printable ASCII and significant in a retry key (D90).
	if r.ClientRef.present && r.ClientRef.value == "" {
		return node.SendInput{}, userErr("client_ref must be a nonempty string")
	}
	return node.SendInput{Agent: r.Agent, Room: r.Room.value, Text: *r.Text, To: to, ReplyTo: r.ReplyTo.value,
		AskHandled: r.AskHandled, Replaces: r.Replaces.value, Choices: r.Choices, Thread: r.Thread,
		ReplyVersion: r.ReplyVersion.value, ClientRef: r.ClientRef.value}, nil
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

// Omitted string options in the typed client are the zero value. Check
// the values that will actually go on the wire, even with older daemons.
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

// ParseRecipients distinguishes an omitted audience from an empty one.
// Only omission may select the room, parent author or thread participants.
func ParseRecipients(raw json.RawMessage) ([]string, error) {
	return parseSendList(raw, "to", "recipient")
}

// ParseFilePaths rejects an explicit empty file list before a send or
// replacement can fall through to the text-only path.
func ParseFilePaths(raw json.RawMessage) ([]string, error) {
	return parseSendList(raw, "files", "file path")
}

func parseSendList(raw json.RawMessage, field, item string) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	var values []string
	if err := json.Unmarshal(raw, &values); err != nil || values == nil {
		return nil, errors.New(field + " must be an array of " + item + " strings")
	}
	return values, checkSendList(values, field, item)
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
