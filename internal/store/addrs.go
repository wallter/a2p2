package store

import (
	"context"
	"database/sql"
	"time"
)

const (
	AddrSelf = "self"
	AddrPeer = "peer"
)

type PeerAddr struct {
	Node, Addr, Source string
	Seen               time.Time
	Failed             time.Time
	Fails              int
	Good               bool

	MismatchKind, MismatchIssuer string
	MismatchAt                   time.Time
}

func (s *Store) PeerAddrs(ctx context.Context) ([]PeerAddr, error) {
	return queryAllCtx(ctx, s.db, `SELECT node, addr, source, seen_at, failed_at, fails, good FROM peer_addrs
		ORDER BY node, rowid`, func(rows *sql.Rows) (PeerAddr, error) {
		var a PeerAddr
		var seen, failed int64
		if err := rows.Scan(&a.Node, &a.Addr, &a.Source, &seen, &failed, &a.Fails, &a.Good); err != nil {
			return PeerAddr{}, err
		}
		a.Seen = fromMS(seen)
		if failed != 0 {
			a.Failed = fromMS(failed)
		}
		return a, nil
	})
}

func (s *Store) SetPeerAddrs(ctx context.Context, node string, addrs []PeerAddr) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM peer_addrs WHERE node = ?`, node); err != nil {
			return err
		}
		for _, a := range addrs {
			var failed int64
			if !a.Failed.IsZero() {
				failed = ms(a.Failed)
			}
			if _, err := tx.Exec(`INSERT INTO peer_addrs (node, addr, source, seen_at, failed_at, fails, good)
				VALUES (?,?,?,?,?,?,?)`, node, a.Addr, a.Source, ms(a.Seen), failed, a.Fails, a.Good); err != nil {
				return err
			}
		}
		return nil
	})
}
