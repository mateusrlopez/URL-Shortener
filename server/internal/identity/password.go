package identity

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

// The Argon2id parameters of new hashes: the minimum of the OWASP Password
// Storage Cheat Sheet (19 MiB, 2 iterations, 1 thread), with a 128-bit salt and
// a 256-bit key. Each hash records its own, so they can change later.
// https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html
const (
	argonMemoryKiB = 19 * 1024
	argonTime      = 2
	argonThreads   = 1
	saltBytes      = 16
	keyBytes       = 32
)

const (
	// maxHashing is how many computations run at the same time in one
	// instance, so that passwords do not take the CPU of the redirect.
	maxHashing = 2
	// hashingWait is how long a request waits for its turn.
	hashingWait = 2 * time.Second
)

// errBusy is a request that gave up waiting for its turn to hash.
var errBusy = errors.New("too many password computations at the same time")

// hasher computes Argon2id, a limited number at a time.
type hasher struct {
	slots chan struct{}
	wait  time.Duration
}

func newHasher() *hasher {
	return &hasher{slots: make(chan struct{}, maxHashing), wait: hashingWait}
}

// key waits for a turn and computes the Argon2id key.
func (h *hasher) key(ctx context.Context, password string, salt []byte, p argonParams, length uint32) ([]byte, error) {
	timer := time.NewTimer(h.wait)
	defer timer.Stop()
	select {
	case h.slots <- struct{}{}:
	case <-timer.C:
		return nil, errBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-h.slots }()
	return argon2.IDKey([]byte(password), salt, p.time, p.memory, p.threads, length), nil
}

type argonParams struct {
	memory, time uint32
	threads      uint8
}

// hash returns the password hashed with a new salt, in the PHC string format:
// $argon2id$v=19$m=19456,t=2,p=1$<salt>$<key>
func (h *hasher) hash(ctx context.Context, password string) (string, error) {
	salt := make([]byte, saltBytes)
	// Never fails: it ends the program instead.
	_, _ = rand.Read(salt)
	p := argonParams{memory: argonMemoryKiB, time: argonTime, threads: argonThreads}
	key, err := h.key(ctx, password, salt, p, keyBytes)
	if err != nil {
		return "", err
	}
	return encodeHash(p, salt, key), nil
}

// newDummyHash is a hash that no password has, with the parameters of new ones,
// so that checking it costs what checking a real one does. It costs nothing to
// make: its salt and key are random.
func newDummyHash() string {
	salt, key := make([]byte, saltBytes), make([]byte, keyBytes)
	// Never fails: it ends the program instead.
	_, _ = rand.Read(salt)
	_, _ = rand.Read(key)
	return encodeHash(argonParams{memory: argonMemoryKiB, time: argonTime, threads: argonThreads}, salt, key)
}

func encodeHash(p argonParams, salt, key []byte) string {
	encoding := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version,
		p.memory, p.time, p.threads, encoding.EncodeToString(salt), encoding.EncodeToString(key))
}

var errBadHash = errors.New("the stored password hash cannot be read")

// verify reports whether password is the one that encoded was made from, with
// the parameters that encoded records.
func (h *hasher) verify(ctx context.Context, encoded, password string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return false, errBadHash
	}
	var version int
	var p argonParams
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errBadHash
	}
	// Argon2 panics without an iteration or a thread.
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memory, &p.time, &p.threads); err != nil ||
		p.time == 0 || p.threads == 0 {
		return false, errBadHash
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return false, errBadHash
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) < 16 || len(want) > 64 {
		return false, errBadHash
	}
	got, err := h.key(ctx, password, salt, p, uint32(len(want)))
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
