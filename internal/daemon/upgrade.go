package daemon

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// UpgradeCopy says where the copy of the database from before the last upgrade
// is, and how to go back to it; ok is false when the home keeps none.
func UpgradeCopy(home string) (says string, ok bool) {
	c, ok := store.LatestUpgradeCopy(home)
	if !ok {
		return "", false
	}
	return fmt.Sprintf("the database from before the upgrade (schema %d) is at %s until %s. To go back: install the a2p2 "+
		"you had, run a2p2 stop, delete %s-wal and -shm if they are there, and copy this file over %s",
		c.Version, c.Path, c.Made.Add(store.UpgradeCopyKeep).Format(time.DateOnly), databasePath(home), databaseFile), true
}

func dropOldUpgradeCopy(home string) {
	if err := store.DropOldUpgradeCopy(home, time.Now()); err != nil {
		slog.Warn("the old copy from before an upgrade could not be removed", "err", err)
	}
}

// tendUpgradeCopy runs after a good start: an old copy goes, and the log says
// where a kept one is.
func tendUpgradeCopy(home string) {
	dropOldUpgradeCopy(home)
	if says, ok := UpgradeCopy(home); ok {
		slog.Info(says)
	}
}
