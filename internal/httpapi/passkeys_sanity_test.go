// SPDX-License-Identifier: MPL-2.0

package httpapi

import "testing"

// TestPasskeySignatureIsChecked guards the soft authenticator itself: a
// flipped signature byte must make the server reject the sign-in.
func TestPasskeySignatureIsChecked(t *testing.T) {
	e := newEnv(t)
	e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	a := newSoftAuthenticator(t)
	registerPasskey(t, c, a, "Phone")

	anon := e.client()
	rr := anon.do("POST", "/api/v1/auth/passkey-login/options", nil, nil)
	id, opts := decodeCeremony(t, rr.Body.Bytes())
	cred := a.get(opts, "http://localhost")
	resp := cred["response"].(map[string]any)
	sig, _ := b64.DecodeString(resp["signature"].(string))
	sig[len(sig)-1] ^= 0xff
	resp["signature"] = b64.EncodeToString(sig)
	if rr := anon.do("POST", "/api/v1/auth/passkey-login", map[string]any{"ceremonyId": id, "credential": cred}, nil); rr.Code != 401 {
		t.Fatalf("tampered signature accepted: %d", rr.Code)
	}
}
