package main

import (
	"context"
	"github.com/cuihairu/croupier/internal/analytics/worker"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	w, err := worker.NewWorker()
	if err != nil {
		slog.Error("init worker", "err", err)
		os.Exit(1)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		if err := w.Run(ctx); err != nil {
			slog.Error("run", "err", err)
		}
	}()
	slog.Info("analytics-worker started")
	<-ctx.Done()
	// Run already stops its child goroutines in DATA-015 order and performs a
	// final flush with a deadline; main only needs to wait for Run to return
	// fully instead of guessing when the flush ends with a fixed 200ms.
	<-runDone
}
