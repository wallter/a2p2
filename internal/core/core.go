package core

import (
	"regexp"
	"strings"
)

const (
	MaxBodyBytes = maxBody
	MaxLabel     = 64
)

type Kind string

const KindMessage Kind = "message"

var (
	nodeRe  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	roomRe  = regexp.MustCompile(`^(local|r_[0-9a-f]{32})$`)
	labelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

func ShortNode(node string) string {
	if len(node) < 8 {
		return node
	}
	return node[:8]
}

func AgentID(label, node string) string { return label + "@" + ShortNode(node) }

func ValidNode(s string) bool  { return nodeRe.MatchString(s) }
func ValidRoom(s string) bool  { return roomRe.MatchString(s) }
func ValidLabel(s string) bool { return labelRe.MatchString(s) }

func ValidSecretID(s string) bool { return isSecretID(s) }

func CleanLabel(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-._")
	if len(out) > MaxLabel-8 {
		out = out[:MaxLabel-8]
	}
	if out == "" {
		out = "agent"
	}
	return out
}
