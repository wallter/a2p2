package core

import (
	"encoding/base64"
	"strconv"
)

const maxInt = 1<<53 - 1

func (v jvalue) integer() (int64, bool) {
	if v.kind != jNumber || v.str == "" || len(v.str) > 16 {
		return 0, false
	}
	if v.str[0] == '0' && len(v.str) > 1 {
		return 0, false
	}
	for i := 0; i < len(v.str); i++ {
		if v.str[i] < '0' || v.str[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(v.str, 10, 64)
	if err != nil || n > maxInt {
		return 0, false
	}
	return n, true
}

func (v jvalue) present() bool {
	switch v.kind {
	case jNull, jFalse:
		return false
	case jNumber:
		n, ok := v.integer()
		return ok && n != 0
	case jString:
		return v.str != ""
	case jArray:
		if len(v.arr) == 0 {
			return false
		}
		for _, e := range v.arr {
			if !e.present() {
				return false
			}
		}
	case jObject:
		if len(v.obj) == 0 {
			return false
		}
		for _, m := range v.obj {
			if !m.val.present() {
				return false
			}
		}
	}
	return true
}

func (v jvalue) noNull() bool {
	switch v.kind {
	case jNull:
		return false
	case jArray:
		for _, e := range v.arr {
			if !e.noNull() {
				return false
			}
		}
	case jObject:
		for _, m := range v.obj {
			if !m.val.noNull() {
				return false
			}
		}
	}
	return true
}

func base64Len(s []byte) (int, bool) {
	if len(s)%4 != 0 {
		return 0, false
	}
	pad := 0
	for i, c := range s {
		if c == '=' {
			if i < len(s)-2 {
				return 0, false
			}
			pad++
			continue
		}
		if pad > 0 || b64Value(c) < 0 {
			return 0, false
		}
	}
	if pad > 0 {
		last := b64Value(s[len(s)-pad-1])
		if pad == 2 && last&0x0f != 0 || pad == 1 && last&0x03 != 0 {
			return 0, false
		}
	}
	return len(s)/4*3 - pad, true
}

func b64Value(c byte) int {
	switch {
	case c >= 'A' && c <= 'Z':
		return int(c - 'A')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 26
	case c >= '0' && c <= '9':
		return int(c-'0') + 52
	case c == '+':
		return 62
	case c == '/':
		return 63
	}
	return -1
}

func decodeBase64(s []byte) ([]byte, bool) {
	n, ok := base64Len(s)
	if !ok {
		return nil, false
	}
	out := make([]byte, n)
	m, err := base64.StdEncoding.Decode(out, s)
	return out[:m], err == nil && m == n
}
