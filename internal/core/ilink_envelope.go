package core

import (
	"bufio"
	"encoding/base64"
	"errors"
	"io"
	"math"
)

// The envelope (PROTOCOL 11.3), exactly these bytes with no whitespace
// between the parts:
//
//	{"auth":AUTH,"sig":"SIG","body":BODY}            JSON routes
//	{"auth":AUTH,"sig":"SIG","body":BODY}CHUNK       file chunks
//
// The readers share the caller's *bufio.Reader and scan it by hand, byte
// by byte; none uses encoding/json's Decoder, so no byte past a boundary
// is consumed by a step that will not hand it on (second review 5.4).
// Every cap counts bytes consumed from that reader.

const (
	ilinkLitAuth = `{"auth":`
	ilinkLitSig  = `,"sig":"`
	ilinkLitBody = `","body":`
)

// ILinkHead is an envelope's head as received. Auth is the exact AUTH
// octets: the signature, `rh` and every check use them, never a
// re-serialisation. Sig is the decoded signature, nil when SIG was empty
// (allowed only on a hello request, which the caller checks).
type ILinkHead struct{ Auth, Sig []byte }

// readByte is ReadByte with an early end reported as ErrILinkTruncated;
// other read errors (a deadline, a reset) come back as they are.
func readByte(r *bufio.Reader) (byte, error) {
	c, err := r.ReadByte()
	if errors.Is(err, io.EOF) {
		return 0, ErrILinkTruncated
	}
	return c, err
}

// expect consumes lit, refusing at the first byte that differs.
func expect(r *bufio.Reader, lit string) error {
	for i := 0; i < len(lit); i++ {
		c, err := readByte(r)
		if err != nil {
			return err
		}
		if c != lit[i] {
			return ilinkBad("envelope")
		}
	}
	return nil
}

// readObject consumes one JSON object from its `{` to the matching `}`,
// tracking strings, escapes and brace depth, and returns its octets. It
// consumes at most max bytes; an object that has not closed by then is
// refused with over, and nothing more is read. The object's strictness is
// checked by its parser, not here.
func readObject(r *bufio.Reader, max int, over error) ([]byte, error) {
	buf := make([]byte, 0, 256)
	depth := 0
	inStr, esc := false, false
	for {
		if len(buf) >= max {
			return nil, over
		}
		c, err := readByte(r)
		if err != nil {
			return nil, err
		}
		buf = append(buf, c)
		switch {
		case len(buf) == 1:
			if c != '{' {
				return nil, ilinkBad("not an object")
			}
			depth = 1
		case inStr && esc:
			esc = false
		case inStr && c == '\\':
			esc = true
		case inStr && c == '"':
			inStr = false
		case inStr:
		case c == '"':
			inStr = true
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return buf, nil
			}
		}
	}
}

// ReadILinkHead reads `{"auth":AUTH,"sig":"SIG","body":` and stops at
// BODY's first byte, consuming at most ILinkHeadMax bytes: AUTH up to its
// matching `}` (at most ILinkAuthMax bytes), then SIG, empty or exactly
// ILinkSigChars of strict Base64 decoding to SignatureSize bytes. AUTH is
// not parsed here: the caller parses it for its direction
// (ParseILinkRequestAuth, ParseILinkResponseAuth).
func ReadILinkHead(r *bufio.Reader) (ILinkHead, error) {
	if err := expect(r, ilinkLitAuth); err != nil {
		return ILinkHead{}, err
	}
	auth, err := readObject(r, ILinkAuthMax, ilinkBad("auth size"))
	if err != nil {
		return ILinkHead{}, err
	}
	if err := expect(r, ilinkLitSig); err != nil {
		return ILinkHead{}, err
	}
	text := make([]byte, 0, ILinkSigChars)
	for {
		c, err := readByte(r)
		if err != nil {
			return ILinkHead{}, err
		}
		if c == '"' {
			break
		}
		if len(text) == ILinkSigChars {
			return ILinkHead{}, ilinkBad("sig size")
		}
		text = append(text, c)
	}
	var sig []byte
	if len(text) > 0 {
		s, ok := decodeBase64(text)
		if len(text) != ILinkSigChars || !ok || len(s) != SignatureSize {
			return ILinkHead{}, ilinkBad("sig")
		}
		sig = s
	}
	// The `"` that closed SIG is the first byte of ilinkLitBody.
	if err := expect(r, ilinkLitBody[1:]); err != nil {
		return ILinkHead{}, err
	}
	return ILinkHead{Auth: auth, Sig: sig}, nil
}

// ReadILinkJSONBody reads the rest of a JSON route's message: BODY, then
// the envelope's final `}`, which must end the message. BODY may be at
// most max bytes; at most max+2 bytes are consumed. It returns BODY's
// exact octets and their ILinkHash; BODY's shape is the caller's to check,
// after comparing the hash with `h`.
func ReadILinkJSONBody(r *bufio.Reader, max int64) (body []byte, sum string, err error) {
	if max < 0 || max > math.MaxInt64-2 {
		return nil, "", ilinkBad("body limit")
	}
	b, err := io.ReadAll(io.LimitReader(r, max+2))
	if err != nil {
		return nil, "", err
	}
	switch {
	case int64(len(b)) > max+1:
		return nil, "", ErrILinkTooLarge
	case len(b) == 0:
		return nil, "", ErrILinkTruncated
	case b[len(b)-1] != '}':
		return nil, "", ilinkBad("envelope end")
	}
	body = b[:len(b)-1]
	return body, ILinkHash(body), nil
}

// ReadILinkFileParams reads a file message's BODY up to its matching `}`
// (at most ILinkFileParamsMax bytes), then the envelope's `}`, and leaves
// r at CHUNK's first byte. It returns BODY's exact octets and their
// ILinkHash.
func ReadILinkFileParams(r *bufio.Reader) (params []byte, sum string, err error) {
	params, err = readObject(r, ILinkFileParamsMax, ErrILinkTooLarge)
	if err != nil {
		return nil, "", err
	}
	if err := expect(r, "}"); err != nil {
		return nil, "", err
	}
	return params, ILinkHash(params), nil
}

// ReadILinkChunk reads CHUNK, the rest of a file message after
// ReadILinkFileParams: at most limit bytes, limit being the signed `cl` (0 when
// the message carries no chunk), clamped to 0..ILinkChunkMax. It consumes
// at most limit+1 bytes, so a chunk past `cl` costs one byte to find. The
// caller still compares the length with `cl` and the hash with `ch`.
func ReadILinkChunk(r *bufio.Reader, limit int64) (chunk []byte, sum string, err error) {
	limit = min(max(limit, 0), ILinkChunkMax)
	chunk, err = io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(chunk)) > limit {
		return nil, "", ErrILinkTooLarge
	}
	return chunk, ILinkHash(chunk), nil
}

// WriteILinkHead writes `{"auth":AUTH,"sig":"SIG","body":` with AUTH's
// octets as given and SIG as Base64 (empty when sig is nil, for a hello
// request only).
func WriteILinkHead(w io.Writer, auth, sig []byte) error {
	if len(auth) < 2 || len(auth) > ILinkAuthMax || auth[0] != '{' || auth[len(auth)-1] != '}' {
		return ilinkBad("auth")
	}
	if sig != nil && len(sig) != SignatureSize {
		return ilinkBad("sig")
	}
	out := make([]byte, 0, len(ilinkLitAuth)+len(auth)+len(ilinkLitSig)+ILinkSigChars+len(ilinkLitBody))
	out = append(out, ilinkLitAuth...)
	out = append(out, auth...)
	out = append(out, ilinkLitSig...)
	out = base64.StdEncoding.AppendEncode(out, sig)
	out = append(out, ilinkLitBody...)
	_, err := w.Write(out)
	return err
}

// WriteILinkEnvelope writes a whole message: the head, BODY, the final
// `}` and, on a file message, CHUNK (nil when there is none).
func WriteILinkEnvelope(w io.Writer, auth, sig, body, chunk []byte) error {
	if len(chunk) > ILinkChunkMax {
		return ErrILinkTooLarge
	}
	if len(body) == 0 {
		return ilinkBad("empty body")
	}
	if err := WriteILinkHead(w, auth, sig); err != nil {
		return err
	}
	if _, err := w.Write(body); err != nil {
		return err
	}
	if _, err := w.Write([]byte{'}'}); err != nil {
		return err
	}
	if len(chunk) > 0 {
		_, err := w.Write(chunk)
		return err
	}
	return nil
}
