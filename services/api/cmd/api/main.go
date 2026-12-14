// Command api is the entry point for the Interstorm PRO API service.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	// Embed the IANA timezone database: cron schedules are evaluated in the
	// timezone their node config names (see automation.CronSchedule), and a
	// slim runtime image has no /usr/share/zoneinfo to load it from.
	_ "time/tzdata"

	"github.com/InterstormPRO/interstorm/services/api/internal/bootstrap"
	"github.com/InterstormPRO/interstorm/services/api/internal/config"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	// `api migrate-plugins [--dry-run]` copies locally installed plugins into
	// the bucket (see docs/plugins/backend-plugin-system.md) and exits.
	if len(os.Args) > 1 && os.Args[1] == "migrate-plugins" {
		fs := flag.NewFlagSet("migrate-plugins", flag.ExitOnError)
		dryRun := fs.Bool("dry-run", false, "list what would be copied without writing anything")
		_ = fs.Parse(os.Args[2:])
		if err := bootstrap.MigratePluginsToBucket(context.Background(), cfg, *dryRun, os.Stdout); err != nil {
			log.Fatalf("migrate-plugins: %v", err)
		}
		return
	}

	app, err := bootstrap.New(cfg)
	if err != nil {
		log.Fatalf("bootstrap: %v", err)
	}

	// Run server in a goroutine so we can listen for shutdown signals.
	serverErr := make(chan error, 1)
	go func() {
		serverErr <- app.Run()
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-serverErr:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server error: %v", err)
		}
	case sig := <-quit:
		log.Printf("received signal %s — shutting down", sig)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		shutdownErr := app.Shutdown(ctx)
		cancel()
		if shutdownErr != nil {
			log.Fatalf("shutdown error: %v", shutdownErr)
		}
	}
}
