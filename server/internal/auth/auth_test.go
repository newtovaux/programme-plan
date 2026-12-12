package auth

import (
	"strings"
	"testing"
)

// Cheap parameters keep the tests fast; DefaultParams is exercised once below.
var fast = Params{Memory: 8, Time: 1, Threads: 1, KeyLen: 32, SaltLen: 16}

func TestCheckPassword(t *testing.T) {
	tests := []struct {
		name string
		pw   string
		want error
	}{
		{"ok", "a fine long passphrase", nil},
		{"exactly 12", "abcdefghijk1", nil},
		{"11 chars", "abcdefghij1", ErrPasswordShort},
		{"empty", "", ErrPasswordShort},
		{"12 runes of multibyte", strings.Repeat("é", 12), nil},
		{"256 ok", strings.Repeat("x1", 128), nil},
		{"257 too long", strings.Repeat("x", 257), ErrPasswordLong},
		{"common", "Password1234", ErrPasswordCommon},
		{"common upper", "QWERTYUIOP12", ErrPasswordCommon},
		{"spaces only is allowed by length", strings.Repeat(" ", 12), nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CheckPassword(tc.pw); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestHashVerify(t *testing.T) {
	h, err := Hash("correct horse", fast)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=8,t=1,p=1$") {
		t.Errorf("parameters are not in the encoded hash: %s", h)
	}
	for pw, want := range map[string]bool{"correct horse": true, "correct horse ": false, "": false} {
		got, err := Verify(pw, h)
		if err != nil || got != want {
			t.Errorf("Verify(%q) = %v, %v; want %v", pw, got, err, want)
		}
	}
	h2, _ := Hash("correct horse", fast)
	if h == h2 {
		t.Error("two hashes of the same password are identical: the salt is not random")
	}
}

func TestVerifyRejectsMalformed(t *testing.T) {
	for _, bad := range []string{"", "plain", "$argon2i$v=19$m=8,t=1,p=1$AAAA$AAAA", "$argon2id$v=19$m=8,t=1,p=1$AAAA", "$argon2id$v=19$m=0,t=1,p=1$AAAA$AAAA",
		"$argon2id$v=19$m=99999999,t=1,p=1$AAAA$AAAA", "$argon2id$v=18$m=8,t=1,p=1$AAAA$AAAA", "$argon2id$v=19$m=8,t=1,p=1$!!$AAAA"} {
		if _, err := Verify("x", bad); err != ErrBadHash {
			t.Errorf("Verify against %q: err = %v, want ErrBadHash", bad, err)
		}
	}
}

func TestNeedsRehash(t *testing.T) {
	h, _ := Hash("a long enough password", fast)
	if NeedsRehash(h, fast) {
		t.Error("same params should not need a rehash")
	}
	raised := fast
	raised.Time = 2
	if !NeedsRehash(h, raised) {
		t.Error("raised params should need a rehash")
	}
	if !NeedsRehash("garbage", fast) {
		t.Error("a malformed hash should need a rehash")
	}
}

func TestDefaultParamsWork(t *testing.T) {
	h, err := Hash("a long enough password", DefaultParams)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := Verify("a long enough password", h); !ok {
		t.Error("default params do not verify")
	}
}

func TestTokens(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		tok, err := NewToken()
		if err != nil || len(tok) != 43 { // 32 bytes -> 43 base64url chars
			t.Fatalf("token %q err %v", tok, err)
		}
		if seen[tok] {
			t.Fatal("duplicate token")
		}
		seen[tok] = true
	}
	if id, _ := NewID(); len(id) != 22 {
		t.Errorf("id %q has length %d", id, len(id))
	}
	a, b := HashToken("x"), HashToken("x")
	if string(a) != string(b) || len(a) != 32 || string(HashToken("y")) == string(a) {
		t.Error("HashToken is not a stable SHA-256")
	}
}
