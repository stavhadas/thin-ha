package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"

	"golang.org/x/crypto/argon2"
)

// Params are the argon2id cost parameters.
type Params struct {
	Time      uint32
	MemoryKiB uint32
	Threads   uint8
}

// DefaultParams take about 250 ms on a Pi 4 (stack.md, BenchmarkHash).
var DefaultParams = Params{Time: 2, MemoryKiB: 32 << 10, Threads: 2}

const (
	saltLen = 16
	keyLen  = 32
)

// errBadHash is a stored password hash that can't be read.
var errBadHash = errors.New("malformed password hash")

// HashPassword returns the argon2id hash of password with a new random
// salt, as a PHC string.
func HashPassword(password string, p Params) string {
	salt := make([]byte, saltLen)
	_, _ = rand.Read(salt) // crypto/rand never fails (Go 1.24+)
	return phc(p, salt, argon2.IDKey([]byte(password), salt, p.Time, p.MemoryKiB, p.Threads, keyLen))
}

// decoyHash returns a hash that no password matches, but that takes as long
// to check as a real one. It is random instead of hashed, because hashing at
// startup would cost time and leave the core 32 MiB larger (G-01).
func decoyHash(p Params) string {
	b := make([]byte, saltLen+keyLen)
	_, _ = rand.Read(b)
	return phc(p, b[:saltLen], b[saltLen:])
}

func phc(p Params, salt, key []byte) string {
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.MemoryKiB, p.Time, p.Threads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

// verifyPassword reports whether password matches a PHC string made by
// HashPassword, with the parameters in the string.
func verifyPassword(password, phc string) (bool, error) {
	var version int
	var p Params
	var rest string
	if _, err := fmt.Sscanf(phc, "$argon2id$v=%d$m=%d,t=%d,p=%d$%s", &version, &p.MemoryKiB, &p.Time, &p.Threads, &rest); err != nil ||
		version != argon2.Version || p.Time == 0 || p.Threads == 0 {
		return false, errBadHash
	}
	const saltChars = (saltLen*8 + 5) / 6
	if len(rest) <= saltChars+1 || rest[saltChars] != '$' {
		return false, errBadHash
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(rest[:saltChars])
	want, err2 := base64.RawStdEncoding.DecodeString(rest[saltChars+1:])
	if err1 != nil || err2 != nil || len(want) != keyLen {
		return false, errBadHash
	}
	got := argon2.IDKey([]byte(password), salt, p.Time, p.MemoryKiB, p.Threads, keyLen)
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
