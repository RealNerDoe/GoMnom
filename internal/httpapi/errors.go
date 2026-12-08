// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/service"
)

// rateLimitedError makes a handler answer 429 with Retry-After.
type rateLimitedError struct{ wait time.Duration }

func (e rateLimitedError) Error() string { return "rate limited" }

// preconditionError carries a CheckIfMatch failure.
type preconditionError struct{ err error }

func (e preconditionError) Error() string { return e.err.Error() }

// writeServiceError maps service errors to problem details. Unknown errors
// are logged and become 500 without details.
func writeServiceError(logger *slog.Logger) func(http.ResponseWriter, *http.Request, error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		var validation *service.ValidationError
		var limited rateLimitedError
		var precond preconditionError
		var svcLimited *service.RateLimitedError
		var importErr *service.ImportError
		if errors.As(err, &svcLimited) {
			limited = rateLimitedError{svcLimited.Wait}
		}
		var rejected *service.JobRejectedError
		var quota *service.QuotaError
		var challenge *service.SecondFactorChallenge
		var copied *service.AlreadyCopiedError
		switch {
		case errors.As(err, &challenge):
			p := NewProblem(http.StatusUnauthorized, ProblemSecondFactorRequired, "Enter a code from your authenticator app, use a passkey or a recovery code.")
			p.SecondFactor = toChallenge(challenge)
			w.Header().Set("Cache-Control", "no-store")
			WriteProblem(w, r, p)
		case errors.Is(err, service.ErrShareInvalid):
			writeProblem(w, r, http.StatusGone, ProblemRecipeShareInvalid, "Ask for a new link.")
		case errors.As(err, &copied):
			writeProblem(w, r, http.StatusConflict, ProblemAlreadyCopied, "Open the existing copy instead (recipe "+copied.RecipeID+").")
		case errors.Is(err, service.ErrShareOwnHousehold):
			writeProblem(w, r, http.StatusConflict, ProblemConflict, "The recipe comes from this household.")
		case errors.Is(err, service.ErrSecondFactorFailed):
			writeProblem(w, r, http.StatusUnauthorized, ProblemSecondFactorFailed, "")
		case errors.Is(err, service.ErrSecondFactorExpired):
			writeProblem(w, r, http.StatusUnauthorized, ProblemSecondFactorExpired, "")
		case errors.As(err, &quota):
			writeProblem(w, r, http.StatusConflict, ProblemQuota, quota.Error())
		case errors.Is(err, service.ErrSignupDisabled):
			writeProblem(w, r, http.StatusForbidden, ProblemSignupDisabled, "Ask a member for an invitation.")
		case errors.As(err, &rejected):
			fields := make([]FieldError, 0, len(rejected.Fields))
			for _, f := range rejected.Fields {
				fields = append(fields, FieldError{Field: f.Field, Message: f.Message})
			}
			p := NewProblem(http.StatusUnprocessableEntity, ProblemValidation, "The result was rejected; correct it and complete again.", fields...)
			p.RemainingCorrections = &rejected.Remaining
			WriteProblem(w, r, p)
		case errors.Is(err, service.ErrAIDisabled):
			writeProblem(w, r, http.StatusForbidden, ProblemAIDisabled, "Set GOMNOM_AI_MODE to external_agent or internal_provider.")
		case errors.Is(err, service.ErrNoPublicURL):
			writeProblem(w, r, http.StatusConflict, ProblemChannelUnavailable, "Mails with links need GOMNOM_PUBLIC_BASE_URL.")
		case errors.Is(err, service.ErrNotCooked):
			writeProblem(w, r, http.StatusConflict, ProblemNotCooked, "Mark the dish as cooked first.")
		case errors.Is(err, service.ErrChannelUnavailable):
			writeProblem(w, r, http.StatusConflict, ProblemChannelUnavailable, "Ask the operator to configure it.")
		case errors.Is(err, service.ErrLeaseLost):
			writeProblem(w, r, http.StatusConflict, ProblemLeaseLost, "The lease expired or was taken over; claim a new job.")
		case errors.Is(err, service.ErrJobClosed):
			writeProblem(w, r, http.StatusConflict, ProblemJobClosed, "")
		case errors.As(err, &importErr):
			// Logged with the cause; the client gets a reason without
			// addresses, so imports cannot probe the server's network.
			logger.InfoContext(r.Context(), "url import failed", slog.String("reason", importErr.Reason), slog.Any("error", err))
			writeProblem(w, r, http.StatusUnprocessableEntity, ProblemImportFailed, importReasons[importErr.Reason])
		case errors.As(err, &validation):
			fields := make([]FieldError, 0, len(validation.Fields))
			for _, f := range validation.Fields {
				fields = append(fields, FieldError{Field: f.Field, Message: f.Message})
			}
			WriteProblem(w, r, NewProblem(http.StatusUnprocessableEntity, ProblemValidation, "", fields...))
		case limited.wait > 0 || errors.As(err, &limited):
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(limited.wait.Seconds()))))
			writeProblem(w, r, http.StatusTooManyRequests, ProblemRateLimited, "Please wait before trying again.")
		case errors.As(err, &precond):
			if errors.Is(precond.err, ErrPreconditionRequired) {
				writeProblem(w, r, http.StatusPreconditionRequired, ProblemPreconditionRequired, "Send If-Match with the ETag of the version you want to change.")
			} else {
				writeProblem(w, r, http.StatusPreconditionFailed, ProblemPreconditionFailed, "The resource was changed by someone else. Reload and try again.")
			}
		case errors.Is(err, service.ErrPreconditionNeeded):
			writeProblem(w, r, http.StatusPreconditionRequired, ProblemPreconditionRequired, "Send If-Match with the ETag of the version you want to change.")
		case errors.Is(err, service.ErrVersionMismatch):
			writeProblem(w, r, http.StatusPreconditionFailed, ProblemPreconditionFailed, "The resource was changed by someone else. Reload and try again.")
		case errors.Is(err, service.ErrUnauthenticated):
			writeProblem(w, r, http.StatusUnauthorized, ProblemUnauthenticated, "")
		case errors.Is(err, service.ErrInvalidCredentials):
			writeProblem(w, r, http.StatusUnauthorized, ProblemInvalidCredentials, "")
		case errors.Is(err, service.ErrForbidden):
			writeProblem(w, r, http.StatusForbidden, ProblemForbidden, "")
		case errors.Is(err, service.ErrNotFound):
			writeProblem(w, r, http.StatusNotFound, ProblemNotFound, "")
		case errors.Is(err, service.ErrLastOwner):
			writeProblem(w, r, http.StatusConflict, ProblemLastOwner, "Make another member owner first.")
		case errors.Is(err, service.ErrEmailTaken):
			writeProblem(w, r, http.StatusConflict, ProblemEmailTaken, "")
		case errors.Is(err, service.ErrReauthRequired):
			writeProblem(w, r, http.StatusForbidden, ProblemReauthRequired, "Confirm your password or a passkey first.")
		case errors.Is(err, service.ErrPasskeyFailed):
			writeProblem(w, r, http.StatusUnauthorized, ProblemPasskeyFailed, "")
		case errors.Is(err, service.ErrPasskeyInvalid):
			writeProblem(w, r, http.StatusUnprocessableEntity, ProblemPasskeyInvalid, "")
		case errors.Is(err, service.ErrLastCredential):
			writeProblem(w, r, http.StatusConflict, ProblemLastCredential, "Add another passkey or a password first.")
		case errors.Is(err, errPasskeysNeedHTTPS):
			writeProblem(w, r, http.StatusBadRequest, ProblemPasskeysNeedHTTPS, "Passkeys need HTTPS and a host name (localhost works for testing, IP addresses do not). Open GoMnom via its domain or set GOMNOM_PUBLIC_BASE_URL.")
		case errors.Is(err, service.ErrInvitationInvalid):
			writeProblem(w, r, http.StatusGone, ProblemInvitationInvalid, "This invitation link is no longer valid. Ask for a new one.")
		case errors.Is(err, service.ErrAlreadyMember):
			writeProblem(w, r, http.StatusConflict, ProblemAlreadyMember, "")
		case errors.Is(err, service.ErrInsufficientScope):
			w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope"`)
			writeProblem(w, r, http.StatusForbidden, ProblemInsufficientScope, "")
		case errors.Is(err, service.ErrOIDCDisabled):
			writeProblem(w, r, http.StatusNotFound, ProblemNotFound, "OpenID Connect sign-in is not configured.")
		case errors.Is(err, service.ErrOIDCUnavailable):
			writeProblem(w, r, http.StatusBadGateway, ProblemOIDCUnavailable, "")
		case errors.Is(err, service.ErrVotingClosed):
			writeProblem(w, r, http.StatusConflict, ProblemVotingClosed, "The vote is not open (not yet, or already closed).")
		case errors.Is(err, service.ErrCycleState):
			writeProblem(w, r, http.StatusConflict, ProblemCycleState, "This action is not possible in the cycle's current state.")
		case errors.Is(err, service.ErrNotInRunoff):
			writeProblem(w, r, http.StatusConflict, ProblemNoRunoff, "No runoff is open.")
		case errors.Is(err, service.ErrURLImportDisabled):
			writeProblem(w, r, http.StatusNotFound, ProblemNotFound, "Importing from web pages is disabled on this instance.")
		case errors.Is(err, service.ErrRecipeExists):
			writeProblem(w, r, http.StatusConflict, ProblemConflict, "This page was already imported.")
		case errors.Is(err, service.ErrBuiltinReadOnly):
			writeProblem(w, r, http.StatusConflict, ProblemReadOnly, "Built-in ingredients cannot be changed. Create your own ingredient instead.")
		case errors.Is(err, service.ErrIngredientInUse):
			writeProblem(w, r, http.StatusConflict, ProblemInUse, "Recipes still use this ingredient. Change them first.")
		case errors.Is(err, service.ErrConflict):
			writeProblem(w, r, http.StatusConflict, ProblemConflict, "")
		default:
			logger.ErrorContext(r.Context(), "handler failed", slog.Any("error", err), slog.String("request_id", RequestID(r.Context())))
			writeProblem(w, r, http.StatusInternalServerError, ProblemInternal, "")
		}
	}
}

// importReasons are the client-facing explanations of failed imports.
var importReasons = map[string]string{
	"not-allowed": "This address cannot be used for imports. Only public http(s) pages on the standard ports work.",
	"unreachable": "The page could not be loaded.",
	"too-large":   "The page is too large to import.",
	"not-html":    "The address does not point to a web page.",
	"no-recipe":   "The page contains no recipe data (schema.org Recipe).",
}
