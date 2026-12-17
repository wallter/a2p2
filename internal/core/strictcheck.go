package core

import (
	"errors"
	"strings"
)

var ErrNotStrict = errors.New("not strict json")

func CheckStrictObject(b []byte, known ...string) error {
	v, err := parseStrict(b)
	if err != nil || v.kind != jObject {
		return ErrNotStrict
	}
	for _, m := range v.obj {
		isKnown := false
		for _, k := range known {
			if k == m.key {
				isKnown = true
			} else if strings.EqualFold(k, m.key) {
				return ErrNotStrict
			}
		}
		if isKnown && !m.val.present() || !m.val.noNull() {
			return ErrNotStrict
		}
	}
	return nil
}
