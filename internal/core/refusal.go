package core

import (
	"errors"
)

const (
	CodeBadWire           = "bad_wire"
	CodeBadBase64         = "bad_base64"
	CodeTooLarge          = "too_large"
	CodeBadUTF8           = "bad_utf8"
	CodeBadJSON           = "bad_json"
	CodeBadField          = "bad_field"
	CodeBadBody           = "bad_body"
	CodeBadVersion        = "bad_version"
	CodeWrongRoom         = "wrong_room"
	CodeAuthorNotAdmitted = "author_not_admitted"
	CodeBadSignature      = "bad_signature"
	CodeSecondCreate      = "second_create"
	CodeUnknownKey        = "unknown_key"
	CodeTooManyHeads      = "too_many_heads"
)

type Refusal struct {
	Code  string
	Check string
	Field string
}

func (r *Refusal) Error() string {
	s := r.Code
	if r.Check != "" {
		s += " (" + r.Check + ")"
	}
	if r.Field != "" {
		s += ": " + r.Field
	}
	return s
}

func RefusalCode(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Code
	}
	return ""
}

var checkCode = map[string]string{
	"S1": CodeBadWire, "S2": CodeBadBase64, "S3": CodeTooLarge, "S4": CodeBadUTF8, "S5": CodeBadJSON,
	"S6": CodeBadField, "S7": CodeBadField, "S8": CodeBadBody, "S9": CodeBadBody,
	"V1": CodeBadVersion, "G1": CodeBadSignature,
}

var reasons = map[string]bool{
	"": true, "h": true, "s": true, "b": true, "json": true, "unknown key": true, "missing key": true,
	"signature": true, "header": true, "header size": true, "body": true, "not empty": true,
	"size": true, "hash": true, "content": true, "empty": true, "text": true, "choices": true,
	"key": true, "key hash": true,
}

func refuse(check, field string) *Refusal {
	return &Refusal{Code: checkCode[check], Check: check, Field: fieldName(field)}
}

func refuseWrite(code, field string) *Refusal {
	return &Refusal{Code: code, Field: fieldName(field)}
}

func fieldName(k string) string {
	switch k {
	case "v", "room", "author", "epoch", "seq", "prev", "links", "version", "kind", "agent",
		"to", "ask_handled", "ref", "parent", "thread", "created", "size",
		"parents", "target", "label", "name", "history", "from", "files", "key":
		return k
	}
	if reasons[k] {
		return k
	}
	return "unknown field"
}
