package links_test

import (
	"bytes"
	"crypto/rand"
	"strings"
	"testing"

	"github.com/mateusrlopez/URL-Shortener/server/internal/links"
)

const base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// AC-LNK-02: every byte value in turn gives each character the same number of
// times, so no character is favored. A plain modulo would give the first eight
// one time more.
func TestKeyHasNoModuloBias(t *testing.T) {
	t.Parallel()
	all := make([]byte, 256*7)
	for i := range all {
		all[i] = byte(i)
	}
	random := bytes.NewReader(all)
	seen := map[byte]int{}
	// 248 of the 256 values are used, seven times over: 248 keys.
	for range 248 {
		key, err := links.NewKey(random)
		if err != nil {
			t.Fatal(err)
		}
		for i := range len(key) {
			seen[key[i]]++
		}
	}
	for i := range len(base62) {
		if got := seen[base62[i]]; got != 4*7 {
			t.Errorf("%c drawn %d times, want %d", base62[i], got, 4*7)
		}
	}
	if len(seen) != len(base62) {
		t.Errorf("characters = %d, want %d", len(seen), len(base62))
	}
}

// AC-LNK-02: with the real source, keys are 7 base62 characters and every
// character shows up about as often as the others at every position.
func TestKeyDistribution(t *testing.T) {
	t.Parallel()
	const keys = 62_000
	var counts [7][128]int
	for range keys {
		key, err := links.NewKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		if len(key) != 7 || strings.Trim(key, base62) != "" {
			t.Fatalf("key %q is not 7 base62 characters", key)
		}
		for i := range len(key) {
			counts[i][key[i]]++
		}
	}
	// 1,000 of each are expected, with a standard deviation near 31: the bounds
	// are more than 6 away, so a fair source practically never crosses them.
	for position := range counts {
		for i := range len(base62) {
			if n := counts[position][base62[i]]; n < 800 || n > 1200 {
				t.Errorf("position %d, %c: %d of %d keys", position, base62[i], n, keys)
			}
		}
	}
}

func TestKeyFailsWithItsSource(t *testing.T) {
	t.Parallel()
	if key, err := links.NewKey(bytes.NewReader([]byte{1, 2, 3})); err == nil {
		t.Errorf("key = %q, want an error", key)
	}
}
