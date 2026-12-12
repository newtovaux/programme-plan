// Package auth holds password hashing and random-token helpers. It knows nothing about the database.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Params are the argon2id cost settings. They are stored inside every encoded hash, so they can be raised
// later: old hashes keep verifying, and NeedsRehash tells the caller to replace them after a good login.
type Params struct {
	Memory  uint32 // KiB
	Time    uint32
	Threads uint8
	KeyLen  uint32
	SaltLen uint32
}

var DefaultParams = Params{Memory: 64 * 1024, Time: 3, Threads: 4, KeyLen: 32, SaltLen: 16}

const (
	MinPasswordLen = 12
	MaxPasswordLen = 256
)

var (
	ErrPasswordShort  = errors.New("the password must be at least 12 characters")
	ErrPasswordLong   = errors.New("the password must be at most 256 characters")
	ErrPasswordCommon = errors.New("that password is too common")
	ErrBadHash        = errors.New("malformed password hash")
)

// A very small deny list of passwords that meet the length rule but sit at the top of every breach list.
var common = func() map[string]bool {
	m := map[string]bool{}
	for _, p := range []string{
		"password1234", "password12345", "123456789012", "1234567890123", "qwertyuiop12", "qwertyuiopas",
		"passwordpassword", "administrator", "letmein123456", "welcome12345", "iloveyou1234", "changeme1234",
		"abcdefghijkl", "abc123456789", "111111111111", "000000000000", "aaaaaaaaaaaa", "qazwsxedcrfv",
		"1q2w3e4r5t6y", "p@ssw0rd1234", "password!234", "trustno1trustno1", "correcthorsebatterystaple",
		"programmeplan", "programme-plan",
	} {
		m[p] = true
	}
	return m
}()

// CheckPassword applies the policy: 12 to 256 characters, no composition rules, not on the deny list.
func CheckPassword(p string) error {
	n := utf8.RuneCountInString(p)
	switch {
	case n < MinPasswordLen:
		return ErrPasswordShort
	case n > MaxPasswordLen:
		return ErrPasswordLong
	case common[strings.ToLower(p)]:
		return ErrPasswordCommon
	}
	return nil
}

// Hash returns an encoded argon2id hash: $argon2id$v=19$m=..,t=..,p=..$salt$hash
func Hash(password string, p Params) (string, error) {
	salt := make([]byte, p.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, p.Time, p.Memory, p.Threads, p.KeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.Memory, p.Time, p.Threads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

func parse(encoded string) (Params, []byte, []byte, error) {
	var p Params
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return p, nil, nil, ErrBadHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return p, nil, nil, ErrBadHash
	}
	var threads uint
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.Memory, &p.Time, &threads); err != nil || threads == 0 || threads > 255 {
		return p, nil, nil, ErrBadHash
	}
	p.Threads = uint8(threads)
	// A stored hash is trusted data, but refuse absurd costs rather than allocate gigabytes.
	if p.Memory == 0 || p.Memory > 1<<21 || p.Time == 0 || p.Time > 64 {
		return p, nil, nil, ErrBadHash
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	key, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(salt) == 0 || len(key) == 0 {
		return p, nil, nil, ErrBadHash
	}
	p.SaltLen, p.KeyLen = uint32(len(salt)), uint32(len(key))
	return p, salt, key, nil
}

// Verify checks password against an encoded hash in constant time.
func Verify(password, encoded string) (bool, error) {
	p, salt, key, err := parse(encoded)
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, p.Time, p.Memory, p.Threads, p.KeyLen)
	return subtle.ConstantTimeCompare(got, key) == 1, nil
}

// NeedsRehash reports whether encoded was made with settings other than want.
func NeedsRehash(encoded string, want Params) bool {
	p, _, _, err := parse(encoded)
	return err != nil || p != want
}
