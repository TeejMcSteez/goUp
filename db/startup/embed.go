// Package startup holds goose scripts that run on every server start, after
// the migrations in db/migrations. They aren't versioned, so they must be safe
// to repeat.
package startup

import "embed"

//go:embed *.sql
var FS embed.FS
