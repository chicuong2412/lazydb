package main

import (
	"errors"
	"flag"
	"log/slog"
	"os"

	tea "charm.land/bubbletea/v2"
	"github.com/yourname/lazydb/internal/config"
	"github.com/yourname/lazydb/internal/connection"
	"github.com/yourname/lazydb/internal/provider"
	"github.com/yourname/lazydb/internal/provider/mongodb"
	"github.com/yourname/lazydb/internal/provider/postgres"
	"github.com/yourname/lazydb/internal/tui"
)

func main() {
	limit := flag.Int("rows", provider.DefaultRows, "rows or documents shown per query")
	maxRows := flag.Int("max-rows", provider.DefaultMaxRows, "maximum allowed result limit")
	flag.Parse()
	if err := run(*limit, *maxRows); err != nil {
		slog.Error("lazydb", "error", err)
		os.Exit(1)
	}
}

func run(limit, maxRows int) error {
	if limit <= 0 || maxRows <= 0 || limit > maxRows || maxRows >= 1<<31-1 {
		return errors.New("require 1 <= -rows <= -max-rows < 2147483647")
	}
	store, err := config.DefaultStore()
	if err != nil {
		return err
	}
	profiles, err := store.Load()
	if err != nil {
		return err
	}
	registry := provider.NewRegistry()
	registry.Register(postgres.New())
	registry.Register(mongodb.New())
	manager := connection.Manager{Providers: registry, Store: store, Secrets: config.Secrets{}}
	model := tui.New(manager, profiles, limit, maxRows)
	model.RecordEditor = store.RecordEditor
	model.PostgresLanguageServer = store.PostgresLanguageServer
	defer model.Close()
	_, err = tea.NewProgram(model).Run()
	return err
}
