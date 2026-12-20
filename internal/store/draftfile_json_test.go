package store

import (
	"encoding/json"
	"testing"
)

func TestDraftFileJSONGoldenFlatFormat(t *testing.T) {
	t.Parallel()
	in := DraftFile{
		StagedFile: StagedFile{N: 1, SHA384: "abcd", Size: 42, Kept: true},
		Path:       "/tmp/a.txt",
		Name:       "a.txt",
		Type:       "text/plain",
		Links:      2,
	}
	got, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"n":1,"sha384":"abcd","size":42,"kept":true,"path":"/tmp/a.txt","name":"a.txt","type":"text/plain","links":2}`
	if string(got) != want {
		t.Fatalf("Marshal(DraftFile) = %s, want %s", got, want)
	}
	var out DraftFile
	if err := json.Unmarshal(got, &out); err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("Unmarshal(DraftFile) = %+v, want %+v", out, in)
	}
	const legacy = `{"n":0,"sha384":"ab","size":1,"name":"x.txt"}`
	var old DraftFile
	if err := json.Unmarshal([]byte(legacy), &old); err != nil {
		t.Fatal(err)
	}
	if old.SHA384 != "ab" || old.Size != 1 || old.Name != "x.txt" || old.Kept || old.Links != 0 {
		t.Fatalf("legacy decode = %+v", old)
	}
}
