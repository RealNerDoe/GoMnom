// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
)

var b64 = base64.RawURLEncoding

// softAuthenticator is a minimal WebAuthn authenticator for tests: one ES256
// key, "none" attestation, user verification always performed.
type softAuthenticator struct {
	t      *testing.T
	key    *ecdsa.PrivateKey
	credID []byte
	user   []byte // user handle given at registration
	count  uint32
}

func newSoftAuthenticator(t *testing.T) *softAuthenticator {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &softAuthenticator{t: t, key: key, credID: id}
}

func (a *softAuthenticator) authData(rpID string, flags byte, attested []byte) []byte {
	h := sha256.Sum256([]byte(rpID))
	out := append([]byte{}, h[:]...)
	out = append(out, flags)
	a.count++
	out = binary.BigEndian.AppendUint32(out, a.count)
	return append(out, attested...)
}

func clientData(typ, challenge, origin string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": origin, "crossOrigin": false})
	return b
}

// create answers navigator.credentials.create() options.
func (a *softAuthenticator) create(options map[string]any, origin string) map[string]any {
	a.t.Helper()
	rp := options["rp"].(map[string]any)
	user := options["user"].(map[string]any)
	a.user, _ = b64.DecodeString(user["id"].(string))
	x, y := a.key.X.FillBytes(make([]byte, 32)), a.key.Y.FillBytes(make([]byte, 32))
	cose, err := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: x, -3: y})
	if err != nil {
		a.t.Fatal(err)
	}
	attested := make([]byte, 16) // AAGUID
	attested = binary.BigEndian.AppendUint16(attested, uint16(len(a.credID)))
	attested = append(attested, a.credID...)
	attested = append(attested, cose...)
	// UP (0x01) | UV (0x04) | BE (0x08) | BS (0x10) | AT (0x40)
	auth := a.authData(rp["id"].(string), 0x01|0x04|0x08|0x10|0x40, attested)
	attObj, err := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": auth})
	if err != nil {
		a.t.Fatal(err)
	}
	return map[string]any{
		"id": b64.EncodeToString(a.credID), "rawId": b64.EncodeToString(a.credID), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(clientData("webauthn.create", options["challenge"].(string), origin)),
			"attestationObject": b64.EncodeToString(attObj),
			"transports":        []string{"internal"},
		},
		"clientExtensionResults": map[string]any{},
	}
}

// get answers navigator.credentials.get() options.
func (a *softAuthenticator) get(options map[string]any, origin string) map[string]any {
	a.t.Helper()
	cd := clientData("webauthn.get", options["challenge"].(string), origin)
	auth := a.authData(options["rpId"].(string), 0x01|0x04|0x08|0x10, nil)
	hash := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, auth...), hash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		a.t.Fatal(err)
	}
	return map[string]any{
		"id": b64.EncodeToString(a.credID), "rawId": b64.EncodeToString(a.credID), "type": "public-key",
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(cd),
			"authenticatorData": b64.EncodeToString(auth),
			"signature":         b64.EncodeToString(sig),
			"userHandle":        b64.EncodeToString(a.user),
		},
		"clientExtensionResults": map[string]any{},
	}
}

func decodeCeremony(t *testing.T, body []byte) (string, map[string]any) {
	t.Helper()
	var c WebAuthnCeremony
	if err := json.Unmarshal(body, &c); err != nil {
		t.Fatal(err)
	}
	return c.CeremonyId, c.Options
}

// registerPasskey adds a passkey for the signed-in client.
func registerPasskey(t *testing.T, c *client, a *softAuthenticator, name string) Passkey {
	t.Helper()
	rr := c.do("POST", "/api/v1/me/passkeys/options", nil, nil)
	if rr.Code != 200 {
		t.Fatalf("registration options: %d %s", rr.Code, rr.Body)
	}
	id, opts := decodeCeremony(t, rr.Body.Bytes())
	sel := opts["authenticatorSelection"].(map[string]any)
	if sel["residentKey"] != "required" || sel["userVerification"] != "required" {
		t.Fatalf("authenticator selection = %v", sel)
	}
	rr = c.do("POST", "/api/v1/me/passkeys", map[string]any{"ceremonyId": id, "name": name, "credential": a.create(opts, "http://localhost")}, nil)
	if rr.Code != 201 {
		t.Fatalf("add passkey: %d %s", rr.Code, rr.Body)
	}
	var p Passkey
	_ = json.Unmarshal(rr.Body.Bytes(), &p)
	return p
}

func passkeyLogin(t *testing.T, c *client, a *softAuthenticator, origin string) int {
	t.Helper()
	rr := c.do("POST", "/api/v1/auth/passkey-login/options", nil, nil)
	if rr.Code != 200 {
		t.Fatalf("login options: %d %s", rr.Code, rr.Body)
	}
	id, opts := decodeCeremony(t, rr.Body.Bytes())
	rr = c.do("POST", "/api/v1/auth/passkey-login", map[string]any{"ceremonyId": id, "credential": a.get(opts, origin)}, nil)
	if rr.Code == 200 {
		var me Me
		_ = json.Unmarshal(rr.Body.Bytes(), &me)
		c.csrf = me.CsrfToken
	}
	return rr.Code
}

func TestPasskeyRegistrationAndLogin(t *testing.T) {
	e := newEnv(t)
	e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	a := newSoftAuthenticator(t)

	p := registerPasskey(t, c, a, "Phone")
	if p.Name != "Phone" || !p.BackedUp {
		t.Fatalf("passkey = %+v", p)
	}

	anon := e.client()
	if code := passkeyLogin(t, anon, a, "http://localhost"); code != 200 {
		t.Fatalf("passkey login: %d", code)
	}
	rr := anon.do("GET", "/api/v1/me", nil, nil)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "anna@example.org") {
		t.Fatalf("/me after passkey login: %d %s", rr.Code, rr.Body)
	}
	rr = anon.do("GET", "/api/v1/me/passkeys", nil, nil)
	var list PasskeyList
	_ = json.Unmarshal(rr.Body.Bytes(), &list)
	if len(list.Items) != 1 || list.Items[0].LastUsedAt == nil || !list.HasPassword {
		t.Fatalf("passkey list: %s", rr.Body)
	}
}

func TestPasskeyLoginRejectsWrongOriginReplayAndUnknownKeys(t *testing.T) {
	e := newEnv(t)
	e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	a := newSoftAuthenticator(t)
	registerPasskey(t, c, a, "Phone")

	if code := passkeyLogin(t, e.client(), a, "https://evil.example"); code != 401 {
		t.Fatalf("phishing origin accepted: %d", code)
	}
	stranger := newSoftAuthenticator(t)
	stranger.user = a.user // claims to be Anna, but with an unknown key
	if code := passkeyLogin(t, e.client(), stranger, "http://localhost"); code != 401 {
		t.Fatalf("unknown credential accepted: %d", code)
	}

	// A ceremony can only be completed once.
	anon := e.client()
	rr := anon.do("POST", "/api/v1/auth/passkey-login/options", nil, nil)
	id, opts := decodeCeremony(t, rr.Body.Bytes())
	cred := a.get(opts, "http://localhost")
	if rr := anon.do("POST", "/api/v1/auth/passkey-login", map[string]any{"ceremonyId": id, "credential": cred}, nil); rr.Code != 200 {
		t.Fatalf("first use: %d %s", rr.Code, rr.Body)
	}
	if rr := e.client().do("POST", "/api/v1/auth/passkey-login", map[string]any{"ceremonyId": id, "credential": cred}, nil); rr.Code != 401 {
		t.Fatalf("replayed ceremony: %d", rr.Code)
	}
}

func TestPasskeysNeedSecureContextAndHostName(t *testing.T) {
	e := newEnv(t)
	// Plain HTTP on a LAN name, and loopback by IP: both cannot use passkeys.
	for _, host := range []string{"meals.lan:8080", "127.0.0.1:8080", "[::1]:8080"} {
		c := e.client()
		c.host = host
		rr := c.do("POST", "/api/v1/auth/passkey-login/options", nil, nil)
		if rr.Code != 400 || problemType(t, rr) != ProblemPasskeysNeedHTTPS {
			t.Fatalf("%s: %d %s", host, rr.Code, rr.Body)
		}
	}
}

func TestReauthenticationAndLastCredential(t *testing.T) {
	e := newEnv(t)
	anna, _ := e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	a := newSoftAuthenticator(t)
	p := registerPasskey(t, c, a, "Phone")

	// Make the sign-in old: sensitive actions now need a confirmation.
	if _, err := e.db.W.Exec(`UPDATE sessions SET authenticated_at = ?`, time.Now().Add(-time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	for _, req := range [][2]string{{"POST", "/api/v1/me/passkeys/options"}, {"DELETE", "/api/v1/me/passkeys/" + p.Id}, {"POST", "/api/v1/me/recovery-codes"}} {
		if rr := c.do(req[0], req[1], nil, nil); rr.Code != 403 || problemType(t, rr) != ProblemReauthRequired {
			t.Fatalf("%s %s without recent sign-in: %d", req[0], req[1], rr.Code)
		}
	}
	if rr := c.do("POST", "/api/v1/auth/reauthenticate", map[string]string{"password": "nope"}, nil); rr.Code != 422 {
		t.Fatalf("wrong password: %d", rr.Code)
	}
	if rr := c.do("POST", "/api/v1/auth/reauthenticate", map[string]string{"password": testPassword}, nil); rr.Code != 204 {
		t.Fatalf("reauthenticate: %d", rr.Code)
	}

	// Passkey-only account: the last passkey cannot be removed.
	if _, err := e.db.W.Exec(`DELETE FROM password_credentials WHERE user_id = ?`, anna.ID); err != nil {
		t.Fatal(err)
	}
	if rr := c.do("DELETE", "/api/v1/me/passkeys/"+p.Id, nil, nil); rr.Code != 409 || problemType(t, rr) != ProblemLastCredential {
		t.Fatalf("deleting last credential: %d %s", rr.Code, rr.Body)
	}
	second := registerPasskey(t, c, newSoftAuthenticator(t), "Laptop")
	if rr := c.do("PATCH", "/api/v1/me/passkeys/"+second.Id, map[string]string{"name": "Work laptop"}, nil); rr.Code != 200 || !strings.Contains(rr.Body.String(), "Work laptop") {
		t.Fatalf("rename: %d %s", rr.Code, rr.Body)
	}
	if rr := c.do("DELETE", "/api/v1/me/passkeys/"+p.Id, nil, nil); rr.Code != 204 {
		t.Fatalf("delete with another passkey left: %d", rr.Code)
	}
	// Re-registering the same authenticator is refused (excludeCredentials).
	rr := c.do("POST", "/api/v1/me/passkeys/options", nil, nil)
	_, opts := decodeCeremony(t, rr.Body.Bytes())
	if ex, _ := opts["excludeCredentials"].([]any); len(ex) != 1 {
		t.Fatalf("excludeCredentials = %v", opts["excludeCredentials"])
	}
}

func TestRecoveryCodes(t *testing.T) {
	e := newEnv(t)
	e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")

	rr := c.do("POST", "/api/v1/me/recovery-codes", nil, nil)
	var codes RecoveryCodes
	_ = json.Unmarshal(rr.Body.Bytes(), &codes)
	if rr.Code != 201 || len(codes.Codes) != 10 || len(codes.Codes[0]) != 19 {
		t.Fatalf("create: %d %s", rr.Code, rr.Body)
	}
	rr = c.do("GET", "/api/v1/me/recovery-codes", nil, nil)
	if !strings.Contains(rr.Body.String(), `"remaining":10`) {
		t.Fatalf("status: %s", rr.Body)
	}

	login := func(code string) int {
		return e.client().do("POST", "/api/v1/auth/recovery-login", map[string]string{"email": "anna@example.org", "code": code}, nil).Code
	}
	if code := login("0000-0000-0000-0000"); code != 401 {
		t.Fatalf("wrong code: %d", code)
	}
	// Codes may be typed in lower case and without dashes.
	typed := strings.ToLower(strings.ReplaceAll(codes.Codes[3], "-", " "))
	if code := login(typed); code != 200 {
		t.Fatalf("recovery login: %d", code)
	}
	if code := login(codes.Codes[3]); code != 401 {
		t.Fatalf("code reused: %d", code)
	}
	rr = c.do("GET", "/api/v1/me/recovery-codes", nil, nil)
	if !strings.Contains(rr.Body.String(), `"remaining":9`) {
		t.Fatalf("status after use: %s", rr.Body)
	}
	// New codes replace the old ones.
	c.do("POST", "/api/v1/me/recovery-codes", nil, nil)
	if code := login(codes.Codes[4]); code != 401 {
		t.Fatalf("old code still valid after renewal: %d", code)
	}
}

func TestNormalizeRecoveryCodeAmbiguousCharacters(t *testing.T) {
	// O→0 and I/L→1 (Crockford) – checked through the login path.
	e := newEnv(t)
	e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	rr := c.do("POST", "/api/v1/me/recovery-codes", nil, nil)
	var codes RecoveryCodes
	_ = json.Unmarshal(rr.Body.Bytes(), &codes)
	for _, code := range codes.Codes {
		if !strings.ContainsAny(code, "01") {
			continue
		}
		typed := strings.NewReplacer("0", "O", "1", "l").Replace(code)
		if rr := e.client().do("POST", "/api/v1/auth/recovery-login", map[string]string{"email": "anna@example.org", "code": typed}, nil); rr.Code != 200 {
			t.Fatalf("ambiguous characters not normalized: %d", rr.Code)
		}
		return
	}
	t.Skip("no code with 0 or 1 generated this time")
}
