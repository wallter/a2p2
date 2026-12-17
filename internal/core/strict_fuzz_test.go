package core

import "testing"

func FuzzStrictJSON(f *testing.F) {
	f.Add([]byte(`{"a":1,"b":"ok"}`))
	f.Add([]byte(`{"a":1,"A":2}`))
	f.Add([]byte(`{"a":null,"b":[1,2,3]}`))
	f.Add([]byte(`{"a":"\u0061"}`))
	f.Add([]byte(`[]`))
	f.Add([]byte(`{"a":1}{"b":2}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		_ = CheckStrictObject(data, "a", "b", "c")
	})
}
