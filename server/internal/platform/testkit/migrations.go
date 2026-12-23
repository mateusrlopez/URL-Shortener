package testkit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	_ "github.com/jackc/pgx/v5/stdlib" // the "pgx" driver for database/sql
	"github.com/pressly/goose/v3"
)

// startDir is the directory of the package under test, read before any test
// has a chance to change it.
var startDir, startDirErr = os.Getwd()

// serverDir finds the root of the Go module from any of its packages.
func serverDir() (string, error) {
	if startDirErr != nil {
		return "", startDirErr
	}
	for dir := startDir; ; dir = filepath.Dir(dir) {
		_, err := os.Stat(filepath.Join(dir, "go.mod"))
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if dir == filepath.Dir(dir) {
			return "", fmt.Errorf("no go.mod above %s", startDir)
		}
	}
}

// applyMigrations does what `goose up` does in the migration image, with the
// same version of goose.
func applyMigrations(ctx context.Context, dsn, dir string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS(dir))
	if err != nil {
		return fmt.Errorf("read the migrations in %s: %w", dir, err)
	}
	if _, err := provider.Up(ctx); err != nil {
		// goose names the version that failed, not the file.
		var partial *goose.PartialError
		if errors.As(err, &partial) {
			return fmt.Errorf("apply the migrations in %s, file %s: %w",
				dir, filepath.Base(partial.Failed.Source.Path), err)
		}
		return fmt.Errorf("apply the migrations in %s: %w", dir, err)
	}
	return nil
}
