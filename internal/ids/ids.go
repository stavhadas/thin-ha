// Package ids makes the prefixed ULIDs of contracts.md §1 (area_…, aut_…).
package ids

import (
	"crypto/rand"
	"encoding/binary"
	"time"
)

// Crockford's base32, as ULIDs use it.
const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// New returns prefix followed by a ULID for time t: 48 bits of Unix
// milliseconds and 80 random bits, in 26 characters.
func New(prefix string, t time.Time) string {
	var b [16]byte
	ms := uint64(t.UnixMilli()) //nolint:gosec // times before 1970 aren't used
	binary.BigEndian.PutUint64(b[:8], ms<<16)
	_, _ = rand.Read(b[6:]) // crypto/rand never fails (Go 1.24+)
	return prefix + encode(b)
}

// encode writes 128 bits as 26 base32 characters (the first carries 3 bits).
func encode(b [16]byte) string {
	hi := binary.BigEndian.Uint64(b[:8])
	lo := binary.BigEndian.Uint64(b[8:])
	var out [26]byte
	for i := 25; i >= 0; i-- {
		out[i] = alphabet[lo&31]
		lo = lo>>5 | hi<<59
		hi >>= 5
	}
	return string(out[:])
}
