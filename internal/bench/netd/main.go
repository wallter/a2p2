//go:build bench

package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/wallter/a2p2/internal/daemon"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err := daemon.RunWith(ctx, daemon.Home(), "bench-netd", daemon.RunOpts{}); err != nil {
		fmt.Fprintln(os.Stderr, "a2p2-netd:", err)
		os.Exit(1)
	}
}
