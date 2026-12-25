package links

import (
	"fmt"
	"io"
)

const (
	keyLength = 7
	alphabet  = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	// The random bytes below it fall evenly on the alphabet: it is the largest
	// multiple of its size that a byte reaches.
	evenBytes = 256 - 256%len(alphabet)
)

// newKey returns a key of 7 base62 characters drawn from random, which is
// crypto/rand outside tests. Every character has the same chance: a byte that
// would favor some of them is drawn again (AC-LNK-02).
func newKey(random io.Reader) (string, error) {
	var key [keyLength]byte
	var draw [keyLength]byte
	for filled := 0; filled < keyLength; {
		if _, err := io.ReadFull(random, draw[:keyLength-filled]); err != nil {
			return "", fmt.Errorf("draw a key: %w", err)
		}
		for _, b := range draw[:keyLength-filled] {
			if int(b) < evenBytes {
				key[filled] = alphabet[int(b)%len(alphabet)]
				filled++
			}
		}
	}
	return string(key[:]), nil
}
