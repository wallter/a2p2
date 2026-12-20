package node

import (
	"errors"
	"time"
)

const (
	SecretMaxBytes   = 64 << 10
	secretRAMBudget  = 1 << 20
	secretMaxTTL     = 24 * time.Hour
	secretDefaultTTL = 30 * time.Minute
	secretMaxEntries = 256
	secretMaxEvents  = 64
	secretMaxTombs   = 1024

	secretMaxRecipients = 64
)

var (
	errSecretEmpty      = errors.New("secret is empty")
	errSecretTooLarge   = errors.New("secret is too large")
	errSecretBudget     = errors.New("secret memory is full")
	errSecretEntries    = errors.New("too many secrets held")
	errSecretRevoked    = errors.New("secret was withdrawn")
	errSecretExpired    = errors.New("secret has expired")
	errSecretTombsFull  = errors.New("too many withdrawn secrets remembered; try later")
	errSecretRecipients = errors.New("too many recipients for a secret")
	errSecretConflict   = errors.New("secret is already held from another machine")
)

type secretKey struct {
	Room string
	Msg  string
	ID   string
}

type secretMsg struct {
	Room string
	Msg  string
}

type secretRole uint8

const (
	secretAuthor secretRole = iota + 1
	secretRecipient
)

type secretEventKind string

const (
	secretPutAttempted secretEventKind = "put_attempted"
	secretPutAcked     secretEventKind = "put_acked"
	secretGetServed    secretEventKind = "get_served"
)

type secretEvent struct {
	Kind    secretEventKind
	Machine string
	At      time.Time
}

type secretInfo struct {
	Key     secretKey
	Role    secretRole
	Author  string
	Allowed []string
	Expires time.Time
	Held    time.Time
	Events  []secretEvent
}

type secretEntry struct {
	role    secretRole
	author  string
	allowed []string
	data    []byte
	expires time.Time
	held    time.Time
	events  []secretEvent
}
