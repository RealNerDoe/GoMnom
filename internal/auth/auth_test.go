// SPDX-License-Identifier: MPL-2.0

package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

var fastParams = Argon2Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, SaltLen: 16, KeyLen: 32}

func TestHashAndVerify(t *testing.T) {
	ctx := context.Background()
	h := NewHasher(fastParams, 2)
	enc, err := h.Hash(ctx, "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "$argon2id$v=19$m=64,t=1,p=1$") {
		t.Fatalf("encoding %q", enc)
	}
	if rehash, err := h.Verify(ctx, "correct horse battery staple", enc); err != nil || rehash {
		t.Fatalf("verify: %v %v", rehash, err)
	}
	if _, err := h.Verify(ctx, "wrong", enc); !errors.Is(err, ErrMismatch) {
		t.Fatalf("wrong password: %v", err)
	}
	stronger := NewHasher(Argon2Params{MemoryKiB: 128, Iterations: 1, Parallelism: 1, SaltLen: 16, KeyLen: 32}, 1)
	if rehash, err := stronger.Verify(ctx, "correct horse battery staple", enc); err != nil || !rehash {
		t.Fatalf("expected rehash with new parameters: %v %v", rehash, err)
	}
	if _, err := h.Verify(ctx, "x", "$bcrypt$whatever"); err == nil {
		t.Fatal("foreign format accepted")
	}
}

func TestHasherRespectsContext(t *testing.T) {
	h := NewHasher(fastParams, 1)
	h.slots <- struct{}{} // occupy the only slot
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.Hash(ctx, "whatever password"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestPolicy(t *testing.T) {
	if CheckPolicy("short") == nil || CheckPolicy(strings.Repeat("a", 257)) == nil {
		t.Fatal("policy too lax")
	}
	if CheckPolicy("twelve chars") != nil || CheckPolicy("äöüäöüäöüäöü") != nil {
		t.Fatal("policy too strict")
	}
}

func TestTokens(t *testing.T) {
	a, b := NewToken("gmn_"), NewToken("gmn_")
	if a == b || !strings.HasPrefix(a, "gmn_") || len(a) != 4+43 {
		t.Fatalf("tokens %q %q", a, b)
	}
	if HashToken(a) == HashToken(b) || len(HashToken(a)) != 64 {
		t.Fatal("hash")
	}
	if !Equal("x", "x") || Equal("x", "y") {
		t.Fatal("Equal")
	}
}

func TestLimiter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := NewLimiter(3, time.Minute, func() time.Time { return now })
	for i := 0; i < 3; i++ {
		if ok, _ := l.Allow("ip"); !ok {
			t.Fatalf("attempt %d denied", i)
		}
	}
	ok, wait := l.Allow("ip")
	if ok || wait <= 0 || wait > time.Minute {
		t.Fatalf("4th attempt: %v %v", ok, wait)
	}
	if ok, _ := l.Allow("other"); !ok {
		t.Fatal("keys must be independent")
	}
	now = now.Add(time.Minute)
	if ok, _ := l.Allow("ip"); !ok {
		t.Fatal("token not refilled")
	}
	l.Reset("ip")
	if ok, _ := l.Peek("ip"); !ok {
		t.Fatal("reset")
	}
}
