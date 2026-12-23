// Command seed fills the database with 100,000 links, for the load tests. make
// seed runs it in the environment, with the settings of an instance. Running it
// again creates nothing.
//
// The links are numbered from 0 to 99,999. Link i has
//
//	key          base62, 7 characters, of ((i+1) * 69,000,000,001) mod 62^7
//	destination  https://example.com/seed/i
//
// The base62 digits are 0-9, A-Z, a-z, in this order, most significant first.
// The multiplier shares no factor with 62^7, so no two links get the same key,
// and it scatters them as random keys are. Every product is below 2^53, so
// JavaScript computes the same keys with plain numbers.
package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/observability"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/postgres"
)

const (
	linkCount = 100_000
	// batchSize keeps each insert far below the time limit of the pool.
	batchSize = 5_000

	alphabet   = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	keyLength  = 7
	keySpace   = 62 * 62 * 62 * 62 * 62 * 62 * 62
	multiplier = 69_000_000_001
)

// owner of the seeded links. No account has this ID: PostgreSQL would have to
// generate it at the start of 1970.
var owner = links.ID{6: 0x70, 8: 0x80, 14: 0x5e, 15: 0xed}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop)
	code := run(ctx, os.LookupEnv, os.Stdout)
	stop()
	os.Exit(code)
}

// run seeds the database and returns the exit code.
func run(ctx context.Context, lookup func(string) (string, bool), out io.Writer) int {
	logger := observability.NewLogger(out, slog.LevelInfo)
	cfg, err := config.Load(lookup)
	if err != nil {
		var invalid *config.Error
		if errors.As(err, &invalid) {
			logger.Error("invalid configuration", "problems", invalid.Problems)
		} else {
			logger.Error("invalid configuration", "error", err)
		}
		return 1
	}
	pool, err := postgres.NewPool(ctx, cfg.Database.URL, cfg.Database.Management)
	if err != nil {
		logger.Error("seed failed", "error", err)
		return 1
	}
	defer pool.Close()

	start := time.Now()
	created, err := seed(ctx, links.NewStore(pool))
	if err != nil {
		logger.Error("seed failed", "error", err)
		return 1
	}
	logger.Info("seeded", "links", linkCount, "created", created,
		"duration_ms", time.Since(start).Milliseconds())
	return 0
}

// seed creates the links that are missing and returns how many it created.
func seed(ctx context.Context, store *links.Store) (int64, error) {
	var created int64
	batch := make([]links.KeyLink, 0, batchSize)
	for i := range linkCount {
		batch = append(batch, link(i))
		if len(batch) == batchSize || i == linkCount-1 {
			n, err := store.InsertMissingKeyLinks(ctx, owner, batch)
			if err != nil {
				return created, err
			}
			created += n
			batch = batch[:0]
		}
	}
	return created, nil
}

// link returns the link number i, by the rule of the package comment.
func link(i int) links.KeyLink {
	n := uint64(i+1) * multiplier % keySpace
	var key [keyLength]byte
	for position := keyLength - 1; position >= 0; position-- {
		key[position] = alphabet[n%62]
		n /= 62
	}
	return links.KeyLink{Key: string(key[:]), Destination: "https://example.com/seed/" + strconv.Itoa(i)}
}
