// Package main is the entry point for the goUp service uptime monitor.
//
// @title goUp API
// @version 1.0
// @description REST API for monitoring service uptime, response times, and managing configuration.
// @host localhost:8101
// @BasePath /
// @schemes http
package main

import (
	"context"
	"flag"
	"goUp/config"
	"goUp/monitor"
	"goUp/server"
	"goUp/store"
	"goUp/triggers"
	"goUp/utils"
	"goUp/workers"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	configPath := flag.String("config", "services.yml", "path to config file")
	serveReact := flag.Bool("ui", true, "serve frontend React file, otherwise just run API server")
	serveAuth := flag.Bool("auth", true, "require passkey (WebAuthn) authentication, set to false to run the server without auth")
	getVersion := flag.Bool("version", false, "Used to display version")
	cors := flag.Bool("cors", false, "Allow CORS aside from localhost\nMainly for Swagger API")
	origin := flag.String("origin", "*", "Sets allowed origin\nDefault is \"*\"")
	endpoint := flag.String("endpoint", "1.1.1.1:53", "Endpoint used to check hosts outbound network status\nDefault uses Cloudflares public DNS resolver")
	backup := flag.Bool("backup", false, "Used to create a manual backup of the database")
	httpTimeout := flag.Duration("httpTimeout", monitor.DefaultHTTPTimeout, "Total timeout for each service HTTP request (e.g. 30s)")
	tlsTimeout := flag.Duration("tlsTimeout", monitor.DefaultTLSTimeout, "Timeout for the TLS handshake of each service request (e.g. 10s)")
	flag.Parse()
	if *httpTimeout <= 0 || *tlsTimeout <= 0 {
		log.Fatalf("httpTimeout and tlsTimeout must be positive (got %s, %s)", *httpTimeout, *tlsTimeout)
	}
	if *tlsTimeout >= *httpTimeout {
		log.Fatalf("tlsTimeout (%s) must be shorter than httpTimeout (%s)", *tlsTimeout, *httpTimeout)
	}
	if *getVersion {
		log.Print("Build Version: " + utils.Version)
		return
	}
	cfgStore := config.NewConfigStore(*configPath)
	err := cfgStore.LoadFromFile()
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}
	db, err := store.InitDB(cfgStore.Get())
	if err != nil {
		log.Print("Error initializing database")
		panic(err)
	}
	if *backup {
		if _, err := store.CreateDatabaseBackup(db); err != nil {
			log.Fatalf("failed to create database backup: %v", err)
		}
		return
	}
	dis := triggers.NewDispatcher(cfgStore)
	// listening for SIGINT (Ctrl+C) and SIGTERM
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Starts all background workers
	hub := server.NewHub()
	go hub.Run()
	// NewScheduler subscribes itself to schedule changes. The scanner reads
	// endpoints from each cycle's config snapshot, so service changes need
	// no subscriber.
	sch := workers.NewScheduler(ctx, db, dis, cfgStore, hub, monitor.NewScanner(*httpTimeout, *tlsTimeout), *endpoint)
	// notify websocket client configuration has been updated
	cfgStore.Subscribe(func(_, new *config.Config) {
		hub.Broadcast([]byte(`{"message": "configuration updated"}`))
	})
	// move renamed / drop removed services in the database on configuration change
	cfgStore.Subscribe(func(old, new *config.Config) {
		store.DbSyncServices(db, old, new)
	})
	defer sch.Stop()
	if garabgeCollectErr := store.DbGarbageCollect(db, cfgStore.Get()); garabgeCollectErr != nil {
		log.Printf("Startup GC failed: %v", garabgeCollectErr)
	}
	go workers.StartHotReloader(ctx, cfgStore)
	go workers.StartMemoryWatcher(ctx, db, cfgStore)
	go workers.StartReferralPurger(ctx, db)
	go func() {
		// Next is set in NewServer to use the DefaultServeMux
		handler := server.GoupHandler{
			Cors:   *cors,
			Origin: origin,
		}
		if serverCreateErr := server.NewServer(db, sch, *serveAuth, *serveReact, handler, hub, cfgStore).Start(); serverCreateErr != nil {
			log.Fatalf("Server failed to start: %v", serverCreateErr)
		}
		log.Println("Server started")
	}()

	// Block until a signal is received
	<-ctx.Done()
	log.Printf("Caught stop signal, starting workers graceful shutdown")
	log.Printf("Loading fresh configuration file before stoppping services")
	err = cfgStore.LoadFromFile()
	if err != nil {
		log.Fatalf("Failed to load fresh config on shutdown: %v", err)
	}
	if err := db.Close(); err != nil {
		log.Fatalf("error closing database: %s", err)
	} else {
		log.Println("Database connection closed")
	}
	cfg := cfgStore.Get()
	if (cfg.Persist_db != nil && !*cfg.Persist_db) || cfg.Persist_db == nil {
		if err := store.CleanupDbFiles(cfg); err != nil {
			log.Printf("Error occured cleaning up the database: %v", err)
		}
	} else {
		log.Printf("Database persistence is set to true, skipping database cleanup")
	}
}
