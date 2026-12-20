package main

import (
	"bytes"
	"io"
	"slices"
)

const secretMask = "[secret]"

var secretMaskFallbacks = []string{"[masked]", "<secret>", "\x00"}

type scrubber struct {
	w     io.Writer
	forms [][]byte
	buf   []byte
	mask  string
}

func newScrubber(w io.Writer, forms [][]byte) *scrubber {
	return &scrubber{w: w, forms: forms, mask: chooseMask(forms)}
}

func chooseMask(forms [][]byte) string {
	cands := append([]string{secretMask}, secretMaskFallbacks...)
	for _, c := range cands {
		if slices.ContainsFunc(forms, func(f []byte) bool { return bytes.Contains([]byte(c), f) }) {
			continue
		}
		for i := 0; i < len(c); i++ {
			if !slices.ContainsFunc(forms, func(f []byte) bool { return bytes.IndexByte(f, c[i]) >= 0 }) {
				return c
			}
		}
	}
	return cands[len(cands)-1]
}

func (s *scrubber) Write(p []byte) (int, error) {
	s.buf = append(s.buf, p...)
	return len(p), s.drain(false)
}

func (s *scrubber) Close() error {
	err := s.drain(true)
	clear(s.buf)
	s.buf = nil
	return err
}

func (s *scrubber) drain(final bool) error {
	var out []byte
	i := 0
	for i < len(s.buf) {
		if !final && s.couldBegin(s.buf[i:]) {
			break
		}
		if f := s.matchAt(i); f > 0 {
			out = append(out, s.mask...)
			i += f
			continue
		}
		out = append(out, s.buf[i])
		i++
	}
	rest := copy(s.buf, s.buf[i:])
	clear(s.buf[rest:])
	s.buf = s.buf[:rest]
	if len(out) == 0 {
		return nil
	}
	_, err := s.w.Write(out)
	return err
}

func (s *scrubber) matchAt(i int) int {
	for _, f := range s.forms {
		if bytes.HasPrefix(s.buf[i:], f) {
			return len(f)
		}
	}
	return 0
}

func (s *scrubber) couldBegin(tail []byte) bool {
	return slices.ContainsFunc(s.forms, func(f []byte) bool { return len(tail) < len(f) && bytes.HasPrefix(f, tail) })
}
