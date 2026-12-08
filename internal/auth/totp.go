// SPDX-License-Identifier: MPL-2.0

package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 default; authenticator apps expect SHA-1
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"net/url"
	"strings"
	"time"
)

// TOTP parameters (ADR 0016): RFC 6238 with the defaults every
// authenticator app supports.
const (
	TOTPDigits    = 6
	TOTPPeriod    = 30 * time.Second
	totpSecretLen = 20 // 160 bits, as recommended by RFC 4226
)

var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a random secret.
func NewTOTPSecret() []byte {
	b := make([]byte, totpSecretLen)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// TOTPSecretText is the secret as authenticator apps expect it for
// manual entry (base32 without padding).
func TOTPSecretText(secret []byte) string { return totpEncoding.EncodeToString(secret) }

// TOTPStep returns the time step of t.
func TOTPStep(t time.Time) int64 { return t.Unix() / int64(TOTPPeriod/time.Second) }

// TOTPCode computes the code of one time step (RFC 4226 dynamic truncation).
func TOTPCode(secret []byte, step int64, digits int) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step)) //nolint:gosec // steps are positive
	mac := hmac.New(sha1.New, secret)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	mod := uint32(1)
	for range digits {
		mod *= 10
	}
	s := make([]byte, digits)
	v %= mod
	for i := digits - 1; i >= 0; i-- {
		s[i] = byte('0' + v%10)
		v /= 10
	}
	return string(s)
}

// NormalizeTOTPCode removes spaces and dashes that apps show for
// readability.
func NormalizeTOTPCode(code string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '\t' {
			return -1
		}
		return r
	}, code)
}

// VerifyTOTP checks code against the steps before, at and after now. A
// step at or before lastStep is never accepted again, so a code cannot be
// replayed. It returns the matching step.
func VerifyTOTP(secret []byte, code string, now time.Time, lastStep int64) (int64, bool) {
	code = NormalizeTOTPCode(code)
	if len(code) != TOTPDigits {
		return 0, false
	}
	current := TOTPStep(now)
	var found int64
	ok := 0
	for step := current - 1; step <= current+1; step++ {
		// Compare all candidates in constant time; take the first match.
		match := subtle.ConstantTimeCompare([]byte(TOTPCode(secret, step, TOTPDigits)), []byte(code))
		if match == 1 && ok == 0 && step > lastStep {
			found, ok = step, 1
		}
	}
	return found, ok == 1
}

// TOTPURI builds the otpauth:// URI for QR codes
// (https://github.com/google/google-authenticator/wiki/Key-Uri-Format).
func TOTPURI(secret []byte, issuer, account string) string {
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	q := url.Values{}
	q.Set("secret", TOTPSecretText(secret))
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return "otpauth://totp/" + label + "?" + q.Encode()
}
