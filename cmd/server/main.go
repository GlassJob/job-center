package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/GlassJob/job-center/internal/bootstrap"
	"github.com/GlassJob/job-center/internal/config"
	"github.com/GlassJob/job-center/internal/handler"
	"github.com/GlassJob/job-center/internal/pkg/auth"
	"github.com/GlassJob/job-center/internal/pkg/database"
	applog "github.com/GlassJob/job-center/internal/pkg/log"
	"github.com/GlassJob/job-center/internal/repository/mysql"
	"github.com/GlassJob/job-center/internal/scheduler"
	"github.com/GlassJob/job-center/migrations"
)

func main() {
	if len(os.Args) >= 2 && !strings.HasPrefix(os.Args[1], "-") {
		cmd := os.Args[1]
		os.Args = append([]string{os.Args[0]}, os.Args[2:]...)
		switch cmd {
		case "gen-secret":
			if err := runGenSecret(); err != nil {
				fatal(err)
			}
			return
		case "bootstrap":
			if err := runBootstrap(); err != nil {
				fatal(err)
			}
			return
		case "help":
			printUsage()
			return
		default:
			fmt.Fprintf(os.Stderr, "job-center: unknown command %q\n", cmd)
			printUsage()
			os.Exit(2)
		}
	}

	if err := runServer(); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "job-center: %v\n", err)
	os.Exit(1)
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `Usage:
  job-center -config /path/config.yaml              Run job-center server
  job-center gen-secret                             Print a random client secret (stdout)
  job-center bootstrap -config /path/config.yaml    Create bootstrap admin client; print client_id + secret
`)
}

func printBootstrapCreds(clientID, secret string) {
	fmt.Printf("client_id: %s\nsecret:    %s\n", clientID, secret)
}

func runGenSecret() error {
	s, err := auth.NewClientSecret()
	if err != nil {
		return err
	}
	fmt.Println(s)
	return nil
}

func runBootstrap() error {
	fs := flag.NewFlagSet("bootstrap", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to config file (yaml)")
	if err := fs.Parse(os.Args[1:]); err != nil {
		return err
	}
	if *cfgPath == "" {
		return fmt.Errorf("-config is required")
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	ctx := context.Background()
	if err := database.MigrateUp(cfg.Database.DSN, migrations.FS); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	db, err := database.Open(ctx, cfg.Database.DSN, database.PoolOptions{
		MaxOpenConns:    cfg.Database.MaxOpenConns,
		MaxIdleConns:    cfg.Database.MaxIdleConns,
		ConnMaxLifetime: cfg.Database.ConnMaxLifetimeDuration(),
	})
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	res, err := bootstrap.EnsureAdminClient(ctx, mysql.New(db), cfg.Security.CredentialPepper, cfg.Security.BootstrapClientSecret, cfg.Security.BootstrapClientName, log)
	if err != nil {
		return err
	}
	if !res.Created {
		fmt.Fprintln(os.Stderr, "bootstrap skipped: clients already exist or bootstrap_client_secret is empty")
		return nil
	}
	printBootstrapCreds(res.ClientID, res.Secret)
	return nil
}

func runServer() error {
	cfgPath := flag.String("config", "", "path to config file (yaml)")
	flag.Parse()
	if *cfgPath == "" {
		if _, err := os.Stat("configs/local.yaml"); err == nil {
			*cfgPath = "configs/local.yaml"
		}
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	baseLog, logCloser, err := applog.New(applog.Options{
		Level:      cfg.Log.Level,
		Format:     cfg.Log.Format,
		Dir:        cfg.Log.Dir,
		MaxAgeDays: cfg.Log.MaxAgeDays,
	})
	if err != nil {
		return err
	}
	defer logCloser.Close()
	log := baseLog.With("node_id", cfg.NodeID)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := database.MigrateUp(cfg.Database.DSN, migrations.FS); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	db, err := database.Open(ctx, cfg.Database.DSN, database.PoolOptions{
		MaxOpenConns:    cfg.Database.MaxOpenConns,
		MaxIdleConns:    cfg.Database.MaxIdleConns,
		ConnMaxLifetime: cfg.Database.ConnMaxLifetimeDuration(),
	})
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()

	store := mysql.New(db)
	res, err := bootstrap.EnsureAdminClient(ctx, store, cfg.Security.CredentialPepper, cfg.Security.BootstrapClientSecret, cfg.Security.BootstrapClientName, log)
	if err != nil {
		return fmt.Errorf("bootstrap client: %w", err)
	}
	if res.Created {
		// 仅 stdout 一次，不进应用日志文件
		printBootstrapCreds(res.ClientID, res.Secret)
	}

	app := handler.NewRouter(handler.Deps{
		Store:           store,
		Pepper:          cfg.Security.CredentialPepper,
		Skew:            cfg.Security.TimestampSkew(),
		NodeID:          cfg.NodeID,
		WebSocket:       cfg.WebSocket,
		Log:             log,
		DefaultTimezone: cfg.Scheduler.DefaultTimezone,
	})
	sch := scheduler.New(store, app.Executions, cfg.Scheduler, cfg.NodeID, log)
	app.Schedules.SetHorizonGenerator(sch)
	if app.SchedulerHandler != nil {
		app.SchedulerHandler.Scheduler = sch
	}
	if app.OverviewHandler != nil {
		app.OverviewHandler.Scheduler = sch
	}
	go sch.Start(ctx)

	srv := &http.Server{Addr: cfg.HTTP.Addr, Handler: app.Engine}

	errCh := make(chan error, 1)
	go func() {
		log.Info("http listen", "addr", cfg.HTTP.Addr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		return nil
	case err := <-errCh:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}
