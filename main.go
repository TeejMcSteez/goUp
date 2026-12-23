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
	"goUp/share"
	"goUp/store"
	"goUp/triggers"
	"goUp/utils"
	"goUp/workers"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

func main() {
	configPath := flag.String("config", "services.yml", "path to config file")
	serveReact := flag.Bool("ui", true, "serve frontend React file, otherwise just run API server")
	getVersion := flag.Bool("version", false, "Used to display version")
	cors := flag.Bool("cors", false, "Allow CORS aside from localhost\nMainly for Swagger API")
	origin := flag.String("origin", "*", "Sets allowed origin\nDefault is \"*\"")
	endpoint := flag.String("endpoint", "1.1.1.1:53", "Endpoint used to check hosts outbound network status\nDefault uses Cloudflares public DNS resolver")
	backup := flag.Bool("backup", false, "Used to create a manual backup of the database")
	shareDB := flag.String("share-db", "", "Path to the share link database\nDefault is share.db next to the monitoring database")
	shareAddr := flag.String("share-addr", "", "Optional address (e.g. \":8102\") that serves only read-only share links\nExpose this one publicly and keep :8101 on your LAN")
	flag.Parse()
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
	// Share links get their own database so clearing or dropping the
	// monitoring database never takes them with it.
	sharePath := *shareDB
	if sharePath == "" {
		sharePath = filepath.Join(filepath.Dir(*cfgStore.Get().Database_Location), "share.db")
	}
	shares, err := share.Open(sharePath)
	if err != nil {
		log.Fatalf("failed to open share link database %s: %v", sharePath, err)
	}
	defer func() {
		if err := shares.Close(); err != nil {
			log.Printf("error closing share link database: %v", err)
		}
	}()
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
	sch := workers.NewScheduler(ctx, db, dis, cfgStore, hub, monitor.NewScanner(), *endpoint)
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
	go func() {
		// Next is set in NewServer to use the DefaultServeMux
		handler := server.GoupHandler{
			Cors:   *cors,
			Origin: origin,
		}
		if serverCreateErr := server.NewServer(db, sch, *serveReact, handler, hub, cfgStore).WithShares(shares).WithShareAddr(*shareAddr).Start(); serverCreateErr != nil {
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
