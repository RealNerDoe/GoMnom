// SPDX-License-Identifier: MPL-2.0

package notify

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

// GenerateVAPIDKeys returns a new key pair, base64url without padding.
func GenerateVAPIDKeys() (private, public string, err error) {
	return webpush.GenerateVAPIDKeys()
}

// VAPIDPublicKey derives the public key (uncompressed point, base64url)
// from a private key.
func VAPIDPublicKey(private string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(strings.TrimSpace(private), "="))
	if err != nil {
		return "", fmt.Errorf("VAPID private key: %w", err)
	}
	k, err := ecdh.P256().NewPrivateKey(raw)
	if err != nil {
		return "", fmt.Errorf("VAPID private key: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()), nil
}

// Subscription is a browser's push endpoint.
type Subscription struct {
	Endpoint string
	P256dh   string
	Auth     string
}

// ValidateSubscription checks what a browser sent before it is stored:
// an https endpoint without credentials and keys of the right size.
func ValidateSubscription(s Subscription) error {
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(s.Endpoint) > 2048 {
		return fmt.Errorf("endpoint must be an https URL")
	}
	if b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s.P256dh, "=")); err != nil || len(b) != 65 {
		return fmt.Errorf("p256dh must be an uncompressed P-256 point")
	}
	if b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s.Auth, "=")); err != nil || len(b) != 16 {
		return fmt.Errorf("auth must be 16 bytes")
	}
	return nil
}

// PushSender delivers Web Push messages signed with the instance's VAPID
// keys. The HTTP client must refuse private addresses: endpoints come
// from browsers.
type PushSender struct {
	PublicKey  string
	PrivateKey string
	Subject    string // mailto: or https: contact for push services
	HTTP       webpush.HTTPClient
	TTL        time.Duration // how long a push service keeps an undelivered message
}

type pushPayload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url,omitempty"`
	Tag   string `json:"tag,omitempty"`
}

// Send delivers one message. 404/410 answer ErrGone.
func (p *PushSender) Send(ctx context.Context, s Subscription, m Message, tag string) error {
	body, err := json.Marshal(pushPayload{Title: m.Title, Body: m.Body, URL: m.URL, Tag: tag})
	if err != nil {
		return err
	}
	ttl := p.TTL
	if ttl == 0 {
		ttl = 24 * time.Hour
	}
	resp, err := webpush.SendNotificationWithContext(ctx, body, &webpush.Subscription{Endpoint: s.Endpoint,
		Keys: webpush.Keys{P256dh: s.P256dh, Auth: s.Auth}}, &webpush.Options{
		HTTPClient: p.HTTP, Subscriber: p.Subject, TTL: int(ttl.Seconds()), Urgency: webpush.UrgencyNormal,
		VAPIDPublicKey: p.PublicKey, VAPIDPrivateKey: p.PrivateKey,
	})
	if err != nil {
		return fmt.Errorf("push: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return ErrGone
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return fmt.Errorf("push service answered %d", resp.StatusCode)
	default:
		return permanent("push service answered %d", resp.StatusCode)
	}
}
