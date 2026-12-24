package localapi

import (
	"context"
	"fmt"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

type (
	SecretSendReq struct {
		Agent       string   `json:"agent"`
		Room        string   `json:"room"`
		Text        string   `json:"text,omitempty"`
		ToMachines  []string `json:"to_machines,omitempty"`
		RoomMembers bool     `json:"room_members,omitempty"`
		TTLMS       int64    `json:"ttl_ms,omitempty"`
		Data        []byte   `json:"data"`
	}
	SecretSendResp struct {
		ID        string    `json:"id"`
		Room      string    `json:"room"`
		RoomLabel string    `json:"room_label,omitempty"`
		Secret    string    `json:"secret"`
		Machines  []string  `json:"machines"`
		Expires   time.Time `json:"expires"`
	}
	SecretRefReq struct {
		Agent string `json:"agent"`
		Room  string `json:"room,omitempty"`
		Ref   string `json:"ref"`
	}
	SecretTakeResp struct {
		Data []byte `json:"data"`
	}
	SecretEvent struct {
		Kind    string    `json:"kind"`
		Machine string    `json:"machine"`
		At      time.Time `json:"at"`
	}
	SecretEntry struct {
		Room      string        `json:"room"`
		RoomLabel string        `json:"room_label,omitempty"`
		Msg       string        `json:"msg"`
		Secret    string        `json:"secret"`
		Role      string        `json:"role"`
		Author    string        `json:"author"`
		Allowed   []string      `json:"allowed"`
		Expires   time.Time     `json:"expires"`
		Events    []SecretEvent `json:"events"`
	}
	SecretListResp struct {
		Secrets []SecretEntry `json:"secrets"`
	}
	SecretRevokeResp struct {
		Msg       string `json:"msg"`
		Room      string `json:"room"`
		Withdrawn bool   `json:"withdrawn"`
		Already   bool   `json:"already_withdrawn,omitempty"`
		Dropped   bool   `json:"dropped"`
	}
)

const (
	SecretRoleAuthor    = "author"
	SecretRoleRecipient = "recipient"
)

func (r SecretTakeResp) Clear() { clear(r.Data) }

func secretRoutes(calls CallTable, s *node.Surface) {
	handle(calls, "secret_send", func(ctx context.Context, r SecretSendReq) (SecretSendResp, error) {
		defer clear(r.Data)
		ttl, err := secretTTL(r.TTLMS)
		if err != nil {
			return SecretSendResp{}, err
		}
		sent, err := s.SendSecret(ctx, node.SecretSendInput{Agent: r.Agent, Room: r.Room, Text: r.Text, ToMachines: r.ToMachines,
			RoomMembers: r.RoomMembers, TTL: ttl, Data: r.Data})
		if err != nil {
			return SecretSendResp{}, err
		}
		return SecretSendResp{ID: sent.ID, Room: sent.Room, RoomLabel: sent.Label, Secret: sent.Secret, Machines: sent.Machines, Expires: sent.Expires}, nil
	})
	handle(calls, "secret_take", func(ctx context.Context, r SecretRefReq) (SecretTakeResp, error) {
		data, err := s.TakeSecret(ctx, r.Agent, r.Room, r.Ref)
		return SecretTakeResp{Data: data}, err
	})
	handle(calls, "secret_list", func(ctx context.Context, _ Empty) (SecretListResp, error) {
		vs, err := s.ListSecrets(ctx)
		out := SecretListResp{Secrets: make([]SecretEntry, 0, len(vs))}
		for _, v := range vs {
			e := SecretEntry{Room: v.Room, RoomLabel: v.RoomLabel, Msg: v.Msg, Secret: v.ID, Role: SecretRoleRecipient, Author: v.From,
				Allowed: v.Allowed, Expires: v.Expires, Events: []SecretEvent{}}
			if v.Author {
				e.Role = SecretRoleAuthor
			}
			if e.Allowed == nil {
				e.Allowed = []string{}
			}
			for _, ev := range v.Events {
				e.Events = append(e.Events, SecretEvent{Kind: ev.Kind, Machine: ev.Machine, At: ev.At})
			}
			out.Secrets = append(out.Secrets, e)
		}
		return out, err
	})
	handle(calls, "secret_revoke", func(ctx context.Context, r SecretRefReq) (SecretRevokeResp, error) {
		v, err := s.RevokeSecret(ctx, r.Agent, r.Room, r.Ref)
		return SecretRevokeResp{Msg: v.Msg, Room: v.Room, Withdrawn: v.Withdrawn, Already: v.AlreadyWithdrawn, Dropped: v.Dropped}, err
	})
}

func secretTTL(ms int64) (time.Duration, error) {
	if ms == 0 {
		return 0, nil
	}
	if ms < 0 || ms > node.SecretMaxTTL.Milliseconds() {
		return 0, &node.UserError{Code: node.ErrorInvalid, Msg: fmt.Sprintf("ttl_ms is a whole number of milliseconds from 1 to %d, or absent for the default",
			node.SecretMaxTTL.Milliseconds())}
	}
	return time.Duration(ms) * time.Millisecond, nil
}
