// Command recover prints a one time link to register a new passkey, for when
// nobody can sign in anymore. It writes to the server's database directly, so
// it works while the server is running and needs access to its host.
//
//	go run ./cmd/recover                                     # services.yml, localhost
//	go run ./cmd/recover -config /path/to/services.yml -origin https://goup.example.com
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"goUp/config"
	"goUp/store"
	"os"
)

func main() {
	configPath := flag.String("config", "services.yml", "path to the server's config file")
	origin := flag.String("origin", "http://localhost:8101", "URL the app is opened at, same as the server's -origin")
	flag.Parse()

	link, err := createLink(*configPath, *origin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Works once, valid for %s:\n%s\n", store.ReferralTTL, link)
}

func createLink(configPath, origin string) (link string, err error) {
	cfgStore := config.NewConfigStore(configPath)
	if err := cfgStore.LoadFromFile(); err != nil {
		return "", fmt.Errorf("failed to load config: %w", err)
	}
	path := cfgStore.Get().Database_Location
	if path == nil {
		return "", errors.New("config has no db_path")
	}
	// Not store.InitDB: migrating is up to the server. mode=rw fails on a wrong
	// path instead of creating a database, busy_timeout waits for its writes.
	db, err := sql.Open("sqlite", "file:"+*path+"?mode=rw&_pragma=busy_timeout(5000)")
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, db.Close()) }()

	token, err := store.CreateReferral(context.Background(), db, nil, store.ReferralTTL)
	if err != nil {
		return "", fmt.Errorf("failed to create link in %s: %w", *path, err)
	}
	return store.ReferralLink(origin, token), nil
}
