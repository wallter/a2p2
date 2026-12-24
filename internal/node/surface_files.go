package node

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

const EntryRequest = "request"

var errNoFiles = codedErr(ErrorUnavailable, "files are not available on this daemon")

func cannotAttachErr(err error, files []string) error {
	var fe *store.FileError
	var ue *UserError
	var rr recordRefusal
	switch {
	case errors.As(err, &rr):
		return rr.UserError
	case !attaches(files):
		return err
	case errors.As(err, &fe):
		slog.Debug("send with files refused", "op", fe.Op, "code", fe.Code)
	case errors.As(err, &ue):
		slog.Debug("send with files refused", "code", ue.CodeOf())
	}
	return err
}

func (s *Surface) SnapshotFile() (*os.File, error) { return s.m.st.SnapshotFile() }

type RoomFilesView struct {
	Room   string
	Mode   string
	Held   int64
	Budget int64

	Ask bool
}

func (s *Surface) RoomFiles(ctx context.Context, room, mode string) (RoomFilesView, error) {
	id, err := s.ResolveRoom(ctx, room)
	if err != nil {
		return RoomFilesView{}, err
	}
	switch mode {
	case "":
	case store.FilesOff, store.FilesCarry, store.FilesKeep:
		if s.r != nil {
			if err := s.r.setAsideErr(id); err != nil {
				return RoomFilesView{}, err
			}
		}
		if err := s.m.st.SetFileMode(ctx, id, mode, s.m.now()); err != nil {
			return RoomFilesView{}, err
		}
	default:
		return RoomFilesView{}, userErr("the files setting is off, carry or keep")
	}
	v := RoomFilesView{Room: id}
	v.Budget, _ = s.m.st.FileBudgets()
	err = s.m.st.View(ctx, func(rd *store.Reader) (err error) {
		if v.Mode, err = rd.FileMode(id); err != nil {
			return err
		}
		if v.Ask, err = rd.FilesAsk(id); err != nil {
			return err
		}
		v.Held, _, err = rd.FileUsage(id)
		return err
	})
	return v, err
}

type FilesUsage struct {
	Held   int64
	Budget int64

	Unknown int64

	UnknownBytes int64
}

func (s *Surface) filesStatus(ctx context.Context, rooms []RoomInfo) (FilesUsage, map[string]RoomFilesView, error) {
	var u FilesUsage
	rb, mb := s.m.st.FileBudgets()
	u.Budget, u.Unknown, u.UnknownBytes = mb, s.m.st.UnknownFiles(), s.m.st.UnknownBytes()
	status := make(map[string]store.RoomFileStatus, len(rooms))
	for _, r := range rooms {
		status[r.ID] = store.RoomFileStatus{}
	}
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		var err error
		u.Held, err = rd.FileStatus(status)
		return err
	})
	if err != nil {
		return FilesUsage{}, nil, err
	}
	per := make(map[string]RoomFilesView, len(status))
	for id, v := range status {
		per[id] = RoomFilesView{Room: id, Budget: rb, Mode: v.Mode, Ask: v.Ask, Held: v.Held}
	}
	return u, per, nil
}

type TraceFile struct {
	SHA384  string
	Name    string
	Size    int64
	State   string
	Holders []FetchHolder
}

func (v *roomView) traceFiles(msg string) ([]TraceFile, error) {
	rd, room := v.rd, v.room
	mf, err := rd.MessageFiles(room, msg, v.self, v.now)
	if err != nil || mf.Gone || mf.Winner == nil || !mf.Winner.Keep {
		return nil, err
	}
	var out []TraceFile
	for _, it := range mf.Winner.Items {
		tf := TraceFile{SHA384: it.SHA384, Name: it.Name, Size: it.Size, State: itemState(rd, room, msg, it.SHA384)}
		obs, err := rd.FileObs(room, msg, it.SHA384)
		if err != nil {
			return nil, err
		}
		for _, ob := range obs {
			tf.Holders = append(tf.Holders, FetchHolder{Node: ob.Peer, At: ob.At.UTC().Format(time.RFC3339), Answer: ob.Answer})
		}
		out = append(out, tf)
	}
	return out, nil
}
