package core

import (
	"bytes"
	"encoding/json"
	"io"
)

func NewJSONEncoder(w io.Writer) *json.Encoder {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc
}

func MarshalJSONIndentNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := NewJSONEncoder(&buf)
	enc.SetIndent("", "  ")
	err := enc.Encode(v)
	return buf.Bytes(), err
}
