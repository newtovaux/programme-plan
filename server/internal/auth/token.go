package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
)

// NewToken returns 32 random bytes as base64url (for sessions, invites and reset tokens).
func NewToken() (string, error) { return randomString(32) }

// NewID returns a 128-bit random URL-safe identifier (plan, user and invite ids).
func NewID() (string, error) { return randomString(16) }

func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// HashToken is what gets stored: only the SHA-256 of a token, never the token. Tokens carry 256 bits of
// randomness, so a fast hash is enough, and the database lookup by hash needs no constant-time compare
// (an attacker cannot learn anything useful from timing of a lookup keyed on a hash of their guess).
func HashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}
