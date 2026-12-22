package core

import (
	"strings"
	"testing"
)

var vSecretID = strings.Repeat("0a", SecretIDHexLen/2)

func secretBase(kind Kind) RecordFields {
	return RecordFields{Room: vRoom, Epoch: vEpoch, Seq: 1, Kind: kind, Agent: "claude", Created: vCreated, Text: "key attached"}
}

func TestASecretIdInAMessageHeaderRoundTrips(t *testing.T) {
	t.Parallel()
	f := secretBase(KindMessage)
	plain := mustRecord(keyA, f)
	f.Secret = vSecretID
	with := mustRecord(keyA, f)
	r, err := ParseRecord(with.Wire())
	if err != nil || r.Fields().Secret != vSecretID {
		t.Fatalf("parsed %+v %v", r.Fields(), err)
	}
	if strings.Contains(string(plain.Header()), "secret") || plain.ID() == with.ID() {
		t.Fatalf("a record without the field changed: %s", plain.Header())
	}
	p, err := ParseRecord(plain.Wire())
	if err != nil || p.Fields().Secret != "" {
		t.Fatalf("plain parsed %+v %v", p.Fields(), err)
	}
}

func TestAMalformedSecretFieldIsStoredAndReadAsNoSecret(t *testing.T) {
	t.Parallel()
	r := mustRecord(keyA, secretBase(KindMessage))
	for _, v := range []string{`"secret":"abc"`, `"secret":["x"]`, `"secret":1`,
		`"secret":"` + strings.ToUpper(vSecretID) + `"`, `"secret":"` + vSecretID + `0"`, `"secret":""`} {
		h := insert(r.Header(), v)
		got, err := ParseRecord([]byte(signWire(keyA, h, r.Body())))
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		if got.Fields().Secret != "" || got.ID() != RecordID(h) {
			t.Fatalf("%s: secret %q", v, got.Fields().Secret)
		}
	}
}

func TestASecretIdOnAReplaceOrAnyOtherKindIsNeverRead(t *testing.T) {
	t.Parallel()
	rep := secretBase(KindReplace)
	rep.Ref, rep.Version = fakeID("x"), 2
	r := mustRecord(keyA, rep)
	h := insert(r.Header(), `"secret":"`+vSecretID+`"`)
	got, err := ParseRecord([]byte(signWire(keyA, h, r.Body())))
	if err != nil || got.Fields().Secret != "" {
		t.Fatalf("replace carried a secret: %q %v", got.Fields().Secret, err)
	}
	rep.Secret = vSecretID
	if _, err := NewRecord(keyA, rep); RefusalCode(err) != CodeBadField {
		t.Fatalf("writer accepted a secret on a replace: %v", err)
	}
	h2 := secretBase(KindHandled)
	h2.Ref, h2.Text, h2.Secret = fakeID("x"), "", vSecretID
	if _, err := NewRecord(keyA, h2); RefusalCode(err) != CodeBadField {
		t.Fatalf("writer accepted a secret on a handled: %v", err)
	}
	bad := secretBase(KindMessage)
	bad.Secret = strings.ToUpper(vSecretID)
	if _, err := NewRecord(keyA, bad); RefusalCode(err) != CodeBadField {
		t.Fatalf("writer accepted an upper-case secret id: %v", err)
	}
}
