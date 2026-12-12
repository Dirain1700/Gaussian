package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gaussian/internal/config"
	"gaussian/internal/execution"
	"gaussian/internal/httpui"
	"gaussian/internal/input"
	"gaussian/internal/storage"
)

func webCommand(name string, args []string) error {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	addr := flags.String("listen", "127.0.0.1:8080", "HTTP listen address")
	limit := flags.Int64("max-upload-bytes", input.DefaultMaxBytes, "maximum GJF size in bytes")
	ttl := flags.Duration("draft-ttl", 24*time.Hour, "unsubmitted draft lifetime")
	settingsPath := flags.String("config", "worker.json", "resource policy and worker paths")
	once := flags.Bool("once", false, "worker: process one job and exit")
	envFile := flags.String("env-file", ".env", "environment file (empty disables file loading)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *limit <= 0 || *limit > 1<<30 || *ttl <= 0 {
		return errors.New("invalid server arguments")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	databaseURL, err := config.DatabaseURL(*envFile)
	if err != nil {
		return err
	}
	store, err := storage.Open(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer func() { stop(); store.Close() }()
	if name == "migrate" {
		if err := store.Migrate(ctx); err != nil {
			return errors.New("could not apply database schema; check the connection and DDL privileges")
		}
		return nil
	}
	settings, err := config.ReadWorker(*settingsPath)
	if err != nil {
		return err
	}
	if name == "worker" {
		return execution.Run(ctx, store, settings, *once)
	}
	srv := &http.Server{Addr: *addr, Handler: httpui.New(store, *limit, *ttl, settings), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 60 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := store.Purge(ctx); err != nil && ctx.Err() == nil {
					log.Print("expired draft cleanup failed")
				}
			}
		}
	}()
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	log.Printf("Gaussian web: http://%s", *addr)
	select {
	case err := <-done:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(drain)
	}
}
