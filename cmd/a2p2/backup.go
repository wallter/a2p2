package main

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/display"
)

const onePlace = "Never run one home on two computers."

func backupCmd(c *cmd, args []string) error {
	restore := c.fs.Bool("restore", false, "fill this empty home from FILE")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil || c.fs.NArg() > 1 || *restore && c.fs.NArg() == 0 {
		return usagef("a2p2 backup [FILE], or a2p2 backup --restore FILE")
	}
	file := c.fs.Arg(0)
	if file == "" {
		file = "a2p2-backup-" + time.Now().Format("20060102-150405") + ".tar"
	}
	file, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	if *restore {
		return restoreCmd(c, file)
	}
	size, err := daemon.Backup(c.ctx, c.home, file)
	if err != nil {
		return err
	}
	if *c.json {
		return writeJSON(c.stdout(), map[string]any{"path": file, "bytes": size})
	}
	_, err = fmt.Fprintf(c.stdout(), "wrote %s: %s\nIt holds this machine's private key: keep it as you keep a password. "+
		"To restore it: a2p2 backup --restore FILE. %s\n", display.EscapeDisplay(file), sizeText(size), onePlace)
	return err
}

func restoreCmd(c *cmd, file string) error {
	node, err := daemon.Restore(c.ctx, c.home, file)
	if err != nil {
		return err
	}
	if *c.json {
		return writeJSON(c.stdout(), map[string]any{"home": c.home, "node": node})
	}
	_, err = fmt.Fprintf(c.stdout(), "restored into %s: this is now machine %s\n"+
		"%s Before a2p2 starts here, stop it for good on the computer the backup came from, and remove the home there.\n"+
		"Next: a2p2 status starts it. What this machine writes from now begins a new stream. Approve no room change "+
		"before it has caught up with another member (a2p2 confirm warns you). For each harness, run a2p2 install NAME again.\n",
		display.EscapeDisplay(c.home), short(node), onePlace)
	return err
}
