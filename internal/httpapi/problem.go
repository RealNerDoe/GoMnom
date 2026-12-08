// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"encoding/json"
	"net/http"
)

// ProblemTypePrefix prefixes all problem type URIs (RFC 9457, section 3.1.1).
const ProblemTypePrefix = "urn:gomnom:problem:"

// Problem slugs used across the API.
const (
	ProblemBadRequest           = "bad-request"
	ProblemValidation           = "validation-failed"
	ProblemNotFound             = "not-found"
	ProblemMethodNotAllowed     = "method-not-allowed"
	ProblemConflict             = "conflict"
	ProblemPreconditionFailed   = "precondition-failed"
	ProblemPreconditionRequired = "precondition-required"
	ProblemPayloadTooLarge      = "payload-too-large"
	ProblemIdempotencyReused    = "idempotency-key-reused"
	ProblemIdempotencyInFlight  = "idempotency-request-in-progress"
	ProblemInternal             = "internal-error"
	ProblemUnavailable          = "service-unavailable"
	ProblemUnauthenticated      = "unauthenticated"
	ProblemInvalidCredentials   = "invalid-credentials"
	ProblemForbidden            = "forbidden"
	ProblemCSRF                 = "csrf-check-failed"
	ProblemRateLimited          = "rate-limited"
	ProblemLastOwner            = "last-owner"
	ProblemEmailTaken           = "email-taken"
	ProblemReauthRequired       = "reauthentication-required"
	ProblemPasskeyFailed        = "passkey-failed"
	ProblemPasskeyInvalid       = "passkey-invalid"
	ProblemLastCredential       = "last-credential"
	ProblemPasskeysNeedHTTPS    = "passkeys-need-https"
	ProblemInvitationInvalid    = "invitation-invalid"
	ProblemAlreadyMember        = "already-member"
	ProblemInvalidToken         = "invalid-token"
	ProblemInsufficientScope    = "insufficient-scope"
	ProblemOIDCUnavailable      = "identity-provider-unavailable"
	ProblemReadOnly             = "read-only"
	ProblemInUse                = "in-use"
	ProblemImportFailed         = "import-failed"
	ProblemVotingClosed         = "voting-closed"
	ProblemNoRunoff             = "no-runoff"
	ProblemCycleState           = "cycle-state"
	ProblemAIDisabled           = "ai-disabled"
	ProblemLeaseLost            = "lease-lost"
	ProblemJobClosed            = "job-closed"
	ProblemChannelUnavailable   = "channel-unavailable"
	ProblemNotCooked            = "not-cooked"
	ProblemQuota                = "quota-exceeded"
	ProblemSignupDisabled       = "signup-disabled"

	ProblemSecondFactorRequired      = "second-factor-required"
	ProblemSecondFactorFailed        = "second-factor-failed"
	ProblemSecondFactorExpired       = "second-factor-expired"
	ProblemSecondFactorSetupRequired = "second-factor-setup-required"

	ProblemRecipeShareInvalid = "recipe-share-invalid"
	ProblemAlreadyCopied      = "already-copied"
)

var problemTitles = map[string]string{
	ProblemBadRequest:           "Bad request",
	ProblemValidation:           "Validation failed",
	ProblemNotFound:             "Not found",
	ProblemMethodNotAllowed:     "Method not allowed",
	ProblemConflict:             "Conflict",
	ProblemPreconditionFailed:   "Precondition failed",
	ProblemPreconditionRequired: "Precondition required",
	ProblemPayloadTooLarge:      "Payload too large",
	ProblemIdempotencyReused:    "Idempotency key reused with a different request",
	ProblemIdempotencyInFlight:  "Request with this idempotency key is still in progress",
	ProblemInternal:             "Internal server error",
	ProblemUnavailable:          "Service unavailable",
	ProblemUnauthenticated:      "Not signed in",
	ProblemInvalidCredentials:   "Wrong e-mail address or password",
	ProblemForbidden:            "Not allowed",
	ProblemCSRF:                 "Request rejected (CSRF protection)",
	ProblemRateLimited:          "Too many attempts",
	ProblemLastOwner:            "A household needs at least one owner",
	ProblemEmailTaken:           "E-mail address already in use",
	ProblemReauthRequired:       "Please confirm it's you",
	ProblemPasskeyFailed:        "Passkey sign-in failed",
	ProblemPasskeyInvalid:       "Passkey could not be registered",
	ProblemLastCredential:       "This is your last way to sign in",
	ProblemPasskeysNeedHTTPS:    "Passkeys need HTTPS",
	ProblemInvitationInvalid:    "Invitation no longer valid",
	ProblemAlreadyMember:        "Already a member of this household",
	ProblemInvalidToken:         "Invalid or expired token",
	ProblemInsufficientScope:    "Token lacks the required scope",
	ProblemOIDCUnavailable:      "The identity provider cannot be reached",
	ProblemAIDisabled:           "AI is disabled on this instance",
	ProblemLeaseLost:            "The job lease is no longer held",
	ProblemJobClosed:            "The job is no longer open",
	ProblemChannelUnavailable:   "This channel is not configured on the instance",
	ProblemNotCooked:            "Not cooked yet",
	ProblemQuota:                "Limit reached",
	ProblemSignupDisabled:       "Self-registration is disabled",

	ProblemSecondFactorRequired:      "Second factor required",
	ProblemSecondFactorFailed:        "Second factor not accepted",
	ProblemSecondFactorExpired:       "Sign-in expired, enter the password again",
	ProblemSecondFactorSetupRequired: "Set up a second factor first",

	ProblemRecipeShareInvalid: "This recipe link is no longer valid",
	ProblemAlreadyCopied:      "This household already has the recipe",
}

// NewProblem builds a problem of the given slug.
func NewProblem(status int, slug, detail string, fieldErrors ...FieldError) Problem {
	title := problemTitles[slug]
	if title == "" {
		title = http.StatusText(status)
	}
	p := Problem{Type: ProblemTypePrefix + slug, Title: title, Status: status}
	if detail != "" {
		p.Detail = &detail
	}
	if len(fieldErrors) > 0 {
		p.Errors = &fieldErrors
	}
	return p
}

// WriteProblem writes p as application/problem+json, filling in the
// request ID and instance.
func WriteProblem(w http.ResponseWriter, r *http.Request, p Problem) {
	if id := RequestID(r.Context()); id != "" && p.RequestId == nil {
		p.RequestId = &id
	}
	if p.Instance == nil && r.URL != nil {
		inst := r.URL.Path
		p.Instance = &inst
	}
	h := w.Header()
	h.Set("Content-Type", "application/problem+json")
	h.Set("Cache-Control", "no-store")
	h.Del("Last-Modified")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

// writeProblem is a shorthand for WriteProblem(NewProblem(...)).
func writeProblem(w http.ResponseWriter, r *http.Request, status int, slug, detail string) {
	WriteProblem(w, r, NewProblem(status, slug, detail))
}
