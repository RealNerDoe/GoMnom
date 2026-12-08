// SPDX-License-Identifier: MPL-2.0

package auth

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

// RFC 6238, appendix B (SHA-1 rows).
func TestTOTPCodeRFC6238Vectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	for _, tc := range []struct {
		unix int64
		code string
	}{
		{59, "94287082"},
		{1111111109, "07081804"},
		{1111111111, "14050471"},
		{1234567890, "89005924"},
		{2000000000, "69279037"},
		{20000000000, "65353130"},
	} {
		step := TOTPStep(time.Unix(tc.unix, 0))
		if got := TOTPCode(secret, step, 8); got != tc.code {
			t.Errorf("T=%d: got %s, want %s", tc.unix, got, tc.code)
		}
		if got := TOTPCode(secret, step, 6); got != tc.code[2:] {
			t.Errorf("T=%d (6 digits): got %s, want %s", tc.unix, got, tc.code[2:])
		}
	}
}

func TestVerifyTOTPWindowAndReplay(t *testing.T) {
	secret := NewTOTPSecret()
	now := time.Unix(1_800_000_000, 0)
	step := TOTPStep(now)
	code := func(s int64) string { return TOTPCode(secret, s, TOTPDigits) }

	for _, d := range []int64{-1, 0, 1} {
		got, ok := VerifyTOTP(secret, code(step+d), now, 0)
		if !ok || got != step+d {
			t.Errorf("offset %d: ok=%v step=%d", d, ok, got)
		}
	}
	for _, d := range []int64{-2, 2} {
		if _, ok := VerifyTOTP(secret, code(step+d), now, 0); ok {
			t.Errorf("offset %d accepted", d)
		}
	}
	// The same step is never accepted twice, nor an older one.
	if _, ok := VerifyTOTP(secret, code(step), now, step); ok {
		t.Error("replayed code accepted")
	}
	if _, ok := VerifyTOTP(secret, code(step-1), now, step); ok {
		t.Error("older code accepted after a newer one")
	}
	if _, ok := VerifyTOTP(secret, code(step+1), now, step); !ok {
		t.Error("next step rejected")
	}
	// Formatting is tolerated, wrong lengths are not.
	c := code(step)
	if _, ok := VerifyTOTP(secret, c[:3]+" "+c[3:], now, 0); !ok {
		t.Error("code with space rejected")
	}
	if _, ok := VerifyTOTP(secret, c[:5], now, 0); ok {
		t.Error("short code accepted")
	}
	if _, ok := VerifyTOTP(secret, "", now, 0); ok {
		t.Error("empty code accepted")
	}
}

func TestTOTPURI(t *testing.T) {
	secret := []byte("12345678901234567890")
	u, err := url.Parse(TOTPURI(secret, "GoMnom", "ana@example.org"))
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "otpauth" || u.Host != "totp" || u.Path != "/GoMnom:ana@example.org" {
		t.Fatalf("uri %s", u)
	}
	q := u.Query()
	if q.Get("secret") != "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ" || q.Get("issuer") != "GoMnom" || q.Get("digits") != "6" {
		t.Fatalf("query %v", q)
	}
}

func TestSealer(t *testing.T) {
	key, err := ParseKey(NewKey())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSealer(key)
	if err != nil {
		t.Fatal(err)
	}
	sealed := s.Seal([]byte("secret"), "user-1")
	if strings.Contains(sealed, "secret") {
		t.Fatal("plaintext visible")
	}
	if got, err := s.Open(sealed, "user-1"); err != nil || string(got) != "secret" {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := s.Open(sealed, "user-2"); !errors.Is(err, ErrSealedData) {
		t.Fatalf("other owner: %v", err)
	}
	other, _ := NewSealer(make([]byte, 32))
	if _, err := other.Open(sealed, "user-1"); !errors.Is(err, ErrSealedData) {
		t.Fatalf("other key: %v", err)
	}
	if _, err := s.Open("not base64!", "user-1"); !errors.Is(err, ErrSealedData) {
		t.Fatalf("garbage: %v", err)
	}
}

func TestParseKey(t *testing.T) {
	if _, err := ParseKey(strings.Repeat("ab", 32)); err != nil {
		t.Errorf("hex: %v", err)
	}
	if _, err := ParseKey("dG9vIHNob3J0"); err == nil {
		t.Error("short key accepted")
	}
}

func TestQRCodeSVG(t *testing.T) {
	svg, err := QRCodeSVG(TOTPURI([]byte("12345678901234567890"), "GoMnom", "ana@example.org"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(svg, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 `) || !strings.Contains(svg, `<path fill="#000" d="M`) {
		t.Fatalf("svg %.120s", svg)
	}
}
