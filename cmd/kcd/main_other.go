//go:build !darwin

package main

import (
	"context"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/daemon"
	"github.com/urfave/cli/v3"
)

func runDaemon(ctx context.Context, cfg *config.Config) error { return daemon.Run(ctx, cfg) }

func runApp(app *cli.Command, args []string) error { return app.Run(context.Background(), args) }
