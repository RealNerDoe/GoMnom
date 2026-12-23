// SPDX-License-Identifier: MPL-2.0

package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/planner"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// errJobLate: the result came after the job's subject moved on.
var errJobLate = errors.New("late result")

const maxJobError = 500

func newLeaseToken() (token, hash string) {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	token = "gml_" + hex.EncodeToString(b)
	return token, leaseHash(token)
}

func leaseHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// ClaimedJob is a job with the lease token only its holder knows.
type ClaimedJob struct {
	Job        storage.AIJob
	LeaseToken string
}

// agentHousehold checks that the caller is a service account with the
// scope and returns its household.
func (s *Service) agentHousehold(ctx context.Context, a Actor, scope string) (string, error) {
	switch {
	case a.Token == nil && a.UserID == "":
		return "", ErrUnauthenticated
	case a.Token == nil:
		return "", ErrForbidden // the agent API is for service accounts and connected apps
	case !slices.Contains(a.Token.Account.Scopes, scope):
		return "", ErrInsufficientScope
	case !s.aiOn():
		return "", ErrAIDisabled
	}
	if a.Token.OnBehalfOf != "" {
		// Connected apps take jobs only while their person may manage agents.
		if _, err := s.membership(ctx, s.db.R, a.Token.Account.HouseholdID, a.Token.OnBehalfOf, household.PermManageTokens); err != nil {
			return "", err
		}
	}
	return a.Token.Account.HouseholdID, nil
}

// CheckAgent fails unless the caller may take jobs.
func (s *Service) CheckAgent(ctx context.Context, a Actor) error {
	_, err := s.agentHousehold(ctx, a, ScopeJobsClaim)
	return err
}

// ClaimJob leases the oldest open job of the agent's household.
// ErrNotFound when there is none.
func (s *Service) ClaimJob(ctx context.Context, a Actor, kinds []string) (ClaimedJob, error) {
	hh, err := s.agentHousehold(ctx, a, ScopeJobsClaim)
	if err != nil {
		return ClaimedJob{}, err
	}
	for i, k := range kinds {
		if !slices.Contains(JobKinds, k) {
			return ClaimedJob{}, invalid(fmt.Sprintf("/kinds/%d", i), "unknown job kind")
		}
	}
	now := s.now()
	token, hash := newLeaseToken()
	j, err := storage.ClaimAIJob(ctx, s.db.W, storage.ClaimFilter{HouseholdID: hh, Kinds: kinds, OptedIn: true}, a.Token.Account.ID, hash, now.Add(AgentLease), now)
	if err != nil {
		return ClaimedJob{}, err
	}
	s.aiCfg.metrics.Job(j.Kind, "claimed")
	return ClaimedJob{Job: j, LeaseToken: token}, nil
}

// AgentJob returns a job of the agent's household.
func (s *Service) AgentJob(ctx context.Context, a Actor, id string) (storage.AIJob, error) {
	hh, err := s.agentHousehold(ctx, a, ScopeJobsClaim)
	if err != nil {
		return storage.AIJob{}, err
	}
	j, err := storage.GetAIJob(ctx, s.db.R, id)
	if err != nil || j.HouseholdID != hh {
		return storage.AIJob{}, ErrNotFound
	}
	return j, nil
}

// holds reports whether token is the job's current lease.
func holds(j storage.AIJob, token string) bool {
	return token != "" && j.LeaseHash != "" && j.LeaseHash == leaseHash(token)
}

// HeartbeatJob extends the lease.
func (s *Service) HeartbeatJob(ctx context.Context, a Actor, id, token string) (storage.AIJob, error) {
	hh, err := s.agentHousehold(ctx, a, ScopeJobsClaim)
	if err != nil {
		return storage.AIJob{}, err
	}
	var j storage.AIJob
	err = s.db.WithTx(ctx, func(tx *sql.Tx) error {
		now := s.now()
		if j, err = storage.GetAIJob(ctx, tx, id); err != nil || j.HouseholdID != hh {
			return ErrNotFound
		}
		switch {
		case !holds(j, token) || j.Status != storage.JobLeased || !now.Before(*j.LeaseExpiresAt):
			return ErrLeaseLost
		case !now.Before(j.DeadlineAt):
			return ErrJobClosed
		}
		until := now.Add(AgentLease)
		j.LeaseExpiresAt = &until
		return storage.SaveAIJob(ctx, tx, &j, now)
	})
	return j, err
}

// CompleteJob accepts a result. A repeated complete with the same lease
// returns the stored job; a late one is discarded and logged. A rejected
// result returns *JobRejectedError and may be corrected.
func (s *Service) CompleteJob(ctx context.Context, a Actor, id, token string, result json.RawMessage) (storage.AIJob, error) {
	hh, err := s.agentHousehold(ctx, a, ScopeJobsComplete)
	if err != nil {
		return storage.AIJob{}, err
	}
	return s.complete(ctx, hh, id, token, result, a, "agent: "+a.Token.Account.Name)
}

func (s *Service) complete(ctx context.Context, hh, id, token string, result json.RawMessage, author Actor, producedBy string) (storage.AIJob, error) {
	var j storage.AIJob
	var outcome error
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		now := s.now()
		var err error
		if j, err = storage.GetAIJob(ctx, tx, id); err != nil || j.HouseholdID != hh {
			return ErrNotFound
		}
		if !holds(j, token) {
			return ErrLeaseLost
		}
		switch j.Status {
		case storage.JobCompleted:
			return nil // idempotent repeat
		case storage.JobLeased:
		default:
			outcome = errJobLate
			return nil
		}
		if !now.Before(j.DeadlineAt) {
			outcome = errJobLate
			return nil
		}
		j.ProducedBy = producedBy
		err = s.acceptResult(ctx, tx, &j, result, author, now)
		var ve *ValidationError
		if errors.Is(err, errJobLate) || errors.As(err, &ve) {
			outcome = err
			return err // roll back whatever was written
		}
		return err
	})
	switch {
	case outcome == nil && err == nil:
		return j, nil
	case errors.Is(outcome, errJobLate):
		return s.discardLate(ctx, id)
	case outcome != nil:
		var ve *ValidationError
		errors.As(outcome, &ve)
		return s.reject(ctx, id, token, ve)
	}
	return j, err
}

// discardLate closes a job whose result came too late and logs it.
func (s *Service) discardLate(ctx context.Context, id string) (storage.AIJob, error) {
	var j storage.AIJob
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		now := s.now()
		var err error
		if j, err = storage.GetAIJob(ctx, tx, id); err != nil {
			return err
		}
		prev := j.Status
		if j.Open() {
			j.Status, j.Error, j.LeaseExpiresAt = storage.JobExpired, "late: the result arrived after the job's subject moved on", nil
			if err := storage.SaveAIJob(ctx, tx, &j, now); err != nil {
				return err
			}
		}
		s.aiCfg.metrics.Job(j.Kind, "late")
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: j.HouseholdID, Action: "ai.job_late", TargetType: "ai_job",
			TargetID: j.ID, Details: map[string]any{"kind": j.Kind, "status": prev, "leasedBy": j.LeasedBy}, CreatedAt: now})
	})
	return j, err
}

// reject counts a rejected result; after MaxCorrections the attempt ends.
func (s *Service) reject(ctx context.Context, id, token string, ve *ValidationError) (storage.AIJob, error) {
	var remaining int
	var j storage.AIJob
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		now := s.now()
		var err error
		if j, err = storage.GetAIJob(ctx, tx, id); err != nil {
			return err
		}
		if !holds(j, token) || j.Status != storage.JobLeased {
			return ErrLeaseLost
		}
		j.Corrections++
		remaining = MaxCorrections - j.Corrections
		j.Error = truncate("rejected: "+ve.Error(), maxJobError)
		if remaining <= 0 {
			s.endAttempt(&j)
		}
		if err := storage.SaveAIJob(ctx, tx, &j, now); err != nil {
			return err
		}
		return generationFailed(ctx, tx, j, now)
	})
	if err != nil {
		return j, err
	}
	s.aiCfg.metrics.Job(j.Kind, "rejected")
	return j, &JobRejectedError{ValidationError: *ve, Remaining: max(remaining, 0)}
}

// endAttempt releases the lease; the job is retried while attempts
// remain.
func (s *Service) endAttempt(j *storage.AIJob) {
	j.LeaseHash, j.LeaseExpiresAt, j.LeasedBy = "", nil, ""
	if j.Attempts >= j.MaxAttempts {
		j.Status = storage.JobFailed
		s.aiCfg.metrics.Job(j.Kind, "failed")
	} else {
		j.Status = storage.JobPending
	}
}

// FailJob gives a job back with a reason.
func (s *Service) FailJob(ctx context.Context, a Actor, id, token, reason string) (storage.AIJob, error) {
	hh, err := s.agentHousehold(ctx, a, ScopeJobsComplete)
	if err != nil {
		return storage.AIJob{}, err
	}
	return s.fail(ctx, hh, id, token, reason, false)
}

func (s *Service) fail(ctx context.Context, hh, id, token, reason string, final bool) (storage.AIJob, error) {
	var j storage.AIJob
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		now := s.now()
		var err error
		if j, err = storage.GetAIJob(ctx, tx, id); err != nil || j.HouseholdID != hh {
			return ErrNotFound
		}
		if !holds(j, token) || j.Status != storage.JobLeased {
			return ErrLeaseLost
		}
		j.Error = truncate(strings.TrimSpace(reason), maxJobError)
		if final {
			j.Attempts = j.MaxAttempts
		}
		s.endAttempt(&j)
		if err := storage.SaveAIJob(ctx, tx, &j, now); err != nil {
			return err
		}
		if j.Status != storage.JobFailed {
			return nil
		}
		if err := generationFailed(ctx, tx, j, now); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: j.HouseholdID, Action: "ai.job_failed", TargetType: "ai_job",
			TargetID: j.ID, Details: map[string]any{"kind": j.Kind, "error": j.Error}, CreatedAt: now})
	})
	return j, err
}

// sweepAIJobs closes jobs past their deadline and jobs whose last lease
// expired. Results arriving later are discarded.
func (s *Service) sweepAIJobs(ctx context.Context, now time.Time) error {
	stale, err := storage.StaleAIJobs(ctx, s.db.R, now)
	if err != nil {
		return err
	}
	var errs []error
	for _, j := range stale {
		err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
			if !now.Before(j.DeadlineAt) {
				j.Status, j.Error = storage.JobExpired, firstNonEmpty(j.Error, "no result before the deadline")
			} else {
				j.Status, j.Error = storage.JobFailed, firstNonEmpty(j.Error, "the last lease expired without a result")
			}
			j.LeaseExpiresAt = nil
			if err := storage.SaveAIJob(ctx, tx, &j, now); err != nil {
				return err
			}
			s.aiCfg.metrics.Job(j.Kind, j.Status)
			if err := generationFailed(ctx, tx, j, now); err != nil {
				return err
			}
			return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: j.HouseholdID, Action: "ai.job_" + j.Status, TargetType: "ai_job",
				TargetID: j.ID, Details: map[string]any{"kind": j.Kind, "error": j.Error}, CreatedAt: now})
		})
		if err != nil && !errors.Is(err, storage.ErrConflict) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// ---- accepting results ---------------------------------------------------

// decodeStrict parses untrusted JSON, rejecting unknown fields.
func decodeStrict(raw json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return invalid("", "the result does not match the schema: "+err.Error())
	}
	if dec.More() {
		return invalid("", "the result must be a single JSON object")
	}
	return nil
}

// acceptResult validates a result and applies it; it returns
// *ValidationError for results the worker should correct and errJobLate
// when the subject moved on.
func (s *Service) acceptResult(ctx context.Context, tx *sql.Tx, j *storage.AIJob, raw json.RawMessage, author Actor, now time.Time) error {
	var normalized any
	var details map[string]any
	var err error
	switch j.Kind {
	case JobRecipeGenerate:
		normalized, details, err = s.acceptGenerate(ctx, tx, *j, raw, author, now)
	case JobSuggestOrder:
		normalized, details, err = s.acceptOrder(ctx, tx, *j, raw)
	case JobSuggestMapping:
		normalized, details, err = s.acceptMapping(ctx, tx, *j, raw)
	default:
		return fmt.Errorf("unknown job kind %q", j.Kind)
	}
	if err != nil {
		return err
	}
	if j.Result, err = json.Marshal(normalized); err != nil {
		return err
	}
	j.Status, j.Error, j.CompletedAt, j.LeaseExpiresAt = storage.JobCompleted, "", &now, nil
	if err := storage.SaveAIJob(ctx, tx, j, now); err != nil {
		return err
	}
	s.aiCfg.metrics.Job(j.Kind, "completed")
	if details == nil {
		details = map[string]any{}
	}
	details["kind"], details["producedBy"] = j.Kind, j.ProducedBy
	return storage.InsertAudit(ctx, tx, author.audit(storage.AuditEvent{HouseholdID: j.HouseholdID, Action: "ai.job_completed",
		TargetType: "ai_job", TargetID: j.ID, Details: details, CreatedAt: now}))
}

func prefixed(prefix string, err error) []FieldError {
	var ve *ValidationError
	if !errors.As(toValidation(err), &ve) {
		return []FieldError{{Field: prefix, Message: err.Error()}}
	}
	out := make([]FieldError, 0, len(ve.Fields))
	for _, f := range ve.Fields {
		out = append(out, FieldError{Field: prefix + f.Field, Message: f.Message})
	}
	return out
}

func (s *Service) acceptGenerate(ctx context.Context, tx *sql.Tx, j storage.AIJob, raw json.RawMessage, author Actor, now time.Time) (any, map[string]any, error) {
	c, err := storage.GetCycleByID(ctx, tx, j.Subject)
	if err != nil {
		return nil, nil, err
	}
	if c.Status != storage.CycleGenerating || !now.Before(c.VotingOpensAt) {
		return nil, nil, errJobLate
	}
	var in GenerateInput
	if err := json.Unmarshal(j.Input, &in); err != nil {
		return nil, nil, err
	}
	var res GenerateResult
	if err := decodeStrict(raw, &res); err != nil {
		return nil, nil, err
	}
	h, _, err := s.loadHousehold(ctx, tx, c.HouseholdID)
	if err != nil {
		return nil, nil, err
	}
	// Current rules, not the snapshot: a member may have added one.
	rules, err := householdRules(ctx, tx, c.HouseholdID)
	if err != nil {
		return nil, nil, err
	}
	lookup, err := lookupFor(ctx, tx, c.HouseholdID)
	if err != nil {
		return nil, nil, err
	}
	proposals, err := storage.ListProposals(ctx, tx, c.ID)
	if err != nil {
		return nil, nil, err
	}
	proposed := map[string]bool{}
	nextPos := map[string]int{}
	for _, p := range proposals {
		proposed[p.RecipeID] = true
		nextPos[p.Class] = max(nextPos[p.Class], p.Position+1)
	}
	archive, err := storage.ArchiveRecipes(ctx, tx, c.HouseholdID)
	if err != nil {
		return nil, nil, err
	}
	byID := map[string]storage.ArchiveRecipe{}
	for _, a := range archive {
		byID[a.ID] = a
	}

	var e ValidationError
	count := map[string]int{}
	check := func(field, class string, content *recipe.Content) {
		if in.Want[class] == 0 {
			e.Fields = append(e.Fields, FieldError{field + "/class", "must be one of the classes in want"})
			return
		}
		count[class]++
		if class == "batch" && !content.BatchSuitable {
			e.Fields = append(e.Fields, FieldError{field, "a batch recipe must be batchSuitable"})
		}
		for _, reason := range ineligibility(*content, recipe.Derive(*content, lookup), h.Profile, rules) {
			e.Fields = append(e.Fields, FieldError{field, reason})
		}
	}
	for i := range res.Recipes {
		field := fmt.Sprintf("/recipes/%d", i)
		r := &res.Recipes[i]
		if err := recipe.Validate(&r.Recipe, lookup); err != nil {
			e.Fields = append(e.Fields, prefixed(field+"/recipe", err)...)
			continue
		}
		missing := false
		for n, l := range r.Recipe.Ingredients {
			if l.IngredientID == "" {
				e.Fields = append(e.Fields, FieldError{fmt.Sprintf("%s/recipe/ingredients/%d/ingredientId", field, n), "required: use an id from the catalog"})
				missing = true
			}
		}
		if !missing {
			check(field+"/recipe", r.Class, &r.Recipe)
		}
	}
	seen := map[string]bool{}
	for i, r := range res.Reuse {
		field := fmt.Sprintf("/reuse/%d", i)
		a, ok := byID[r.RecipeID]
		var content recipe.Content
		switch {
		case !ok:
			e.Fields = append(e.Fields, FieldError{field + "/recipeId", "not a recipe of the household; pick one of reuseCandidates"})
			continue
		case proposed[r.RecipeID] || seen[r.RecipeID]:
			e.Fields = append(e.Fields, FieldError{field + "/recipeId", "already proposed"})
			continue
		case !a.InVotes:
			e.Fields = append(e.Fields, FieldError{field + "/recipeId", "the household keeps this recipe out of votes; pick one of reuseCandidates"})
			continue
		case json.Unmarshal(a.Content, &content) != nil:
			e.Fields = append(e.Fields, FieldError{field + "/recipeId", "unreadable recipe"})
			continue
		}
		seen[r.RecipeID] = true
		check(field, r.Class, &content)
	}
	for class, n := range count {
		if n > in.Want[class] {
			e.Fields = append(e.Fields, FieldError{"", fmt.Sprintf("at most %d %s recipes were asked for, got %d", in.Want[class], class, n)})
		}
	}
	if len(res.Recipes)+len(res.Reuse) == 0 {
		e.Fields = append(e.Fields, FieldError{"", "propose at least one recipe"})
	}
	if len(e.Fields) > 0 {
		return nil, nil, &e
	}

	propose := func(class, recipeID string, version int) error {
		pos := nextPos[class]
		nextPos[class]++
		return storage.InsertProposal(ctx, tx, storage.Proposal{ID: storage.NewID(), CycleID: c.ID, Class: class, RecipeID: recipeID,
			RecipeVersion: version, Source: "agent", Position: pos, CreatedAt: now})
	}
	created := []string{}
	for _, r := range res.Recipes {
		var view RecipeView
		if err := s.createRecipeTx(ctx, tx, author, c.HouseholdID, r.Recipe, OriginAgent, truncate("KI: "+j.ProducedBy, maxVersionNote), now, &view); err != nil {
			return nil, nil, err
		}
		if err := propose(r.Class, view.Recipe.ID, view.Version.Number); err != nil {
			return nil, nil, err
		}
		created = append(created, view.Recipe.ID)
	}
	for _, r := range res.Reuse {
		if err := propose(r.Class, r.RecipeID, byID[r.RecipeID].Version); err != nil {
			return nil, nil, err
		}
	}
	return map[string]any{"recipeIds": created, "reuse": res.Reuse}, map[string]any{"created": len(created), "reused": len(res.Reuse)}, nil
}

func (s *Service) acceptOrder(ctx context.Context, tx *sql.Tx, j storage.AIJob, raw json.RawMessage) (any, map[string]any, error) {
	var in OrderInput
	if err := json.Unmarshal(j.Input, &in); err != nil {
		return nil, nil, err
	}
	cur, err := storage.GetMealPlan(ctx, tx, j.HouseholdID, in.Week, 0)
	if err != nil {
		return nil, nil, err
	}
	if cur.Version != in.PlanVersion {
		return nil, nil, errJobLate
	}
	var res OrderResult
	if err := decodeStrict(raw, &res); err != nil {
		return nil, nil, err
	}
	res.Reason = truncate(strings.Join(strings.Fields(res.Reason), " "), 500)
	assignment, err := checkAssignment(in, res.Assignment)
	if err != nil {
		return nil, nil, err
	}
	c, err := storage.GetCycle(ctx, tx, j.HouseholdID, in.Week)
	if err != nil {
		return nil, nil, err
	}
	var sp StoredPlan
	if err := json.Unmarshal(cur.Plan, &sp); err != nil {
		return nil, nil, err
	}
	winners, err := s.winnersOf(ctx, tx, c.ID)
	if err != nil {
		return nil, nil, err
	}
	pin, _, err := s.planInput(ctx, tx, c, sp.Settings, winners, assignment, sp.Canceled)
	if err != nil {
		return nil, nil, err
	}
	if _, err := planner.Place(pin); err != nil {
		var u *planner.UnsolvableError
		if errors.As(err, &u) {
			return nil, nil, invalid("/assignment", "breaks the planner's hard rules: "+u.Error())
		}
		return nil, nil, err
	}
	return res, nil, nil
}

// checkAssignment requires every slot to get a dish of its class, each
// dish exactly once.
func checkAssignment(in OrderInput, got map[string]string) (map[int]string, error) {
	var e ValidationError
	dishes := map[string]OrderDish{}
	for _, d := range in.Dishes {
		dishes[d.ID] = d
	}
	used := map[string]bool{}
	out := map[int]string{}
	for _, sl := range in.Slots {
		key := strconv.Itoa(sl.Index)
		id, ok := got[key]
		d, known := dishes[id]
		switch {
		case !ok:
			e.Fields = append(e.Fields, FieldError{"/assignment/" + key, "missing: every slot needs a dish"})
		case !known:
			e.Fields = append(e.Fields, FieldError{"/assignment/" + key, "unknown dish id"})
		case d.Class != sl.Class:
			e.Fields = append(e.Fields, FieldError{"/assignment/" + key, "the dish's class does not match the slot"})
		case used[id]:
			e.Fields = append(e.Fields, FieldError{"/assignment/" + key, "each dish must be used exactly once"})
		default:
			used[id] = true
			out[sl.Index] = id
		}
	}
	if len(got) != len(in.Slots) {
		e.Fields = append(e.Fields, FieldError{"/assignment", fmt.Sprintf("expected exactly %d slots", len(in.Slots))})
	}
	if len(e.Fields) > 0 {
		return nil, &e
	}
	return out, nil
}

func (s *Service) acceptMapping(ctx context.Context, tx *sql.Tx, j storage.AIJob, raw json.RawMessage) (any, map[string]any, error) {
	var in MappingInput
	if err := json.Unmarshal(j.Input, &in); err != nil {
		return nil, nil, err
	}
	r, err := storage.GetRecipe(ctx, tx, j.HouseholdID, in.RecipeID, "")
	if errors.Is(err, storage.ErrNotFound) {
		return nil, nil, errJobLate
	}
	if err != nil {
		return nil, nil, err
	}
	if r.CurrentVersion != in.Version {
		return nil, nil, errJobLate
	}
	var res MappingResult
	if err := decodeStrict(raw, &res); err != nil {
		return nil, nil, err
	}
	lookup, err := lookupFor(ctx, tx, j.HouseholdID)
	if err != nil {
		return nil, nil, err
	}
	lines := map[int]bool{}
	for _, l := range in.Lines {
		lines[l.Index] = true
	}
	var e ValidationError
	seen := map[int]bool{}
	for i, m := range res.Mappings {
		field := fmt.Sprintf("/mappings/%d", i)
		ing, ok := lookup(m.IngredientID)
		switch {
		case !lines[m.Index]:
			e.Fields = append(e.Fields, FieldError{field + "/index", "not one of the unmapped lines"})
		case seen[m.Index]:
			e.Fields = append(e.Fields, FieldError{field + "/index", "mapped twice"})
		case !ok || ing.Retired:
			e.Fields = append(e.Fields, FieldError{field + "/ingredientId", "unknown ingredient; use an id from the catalog"})
		}
		seen[m.Index] = true
	}
	if len(e.Fields) > 0 {
		return nil, nil, &e
	}
	res.Mappings = nonNil(res.Mappings)
	return res, map[string]any{"mapped": len(res.Mappings)}, nil
}

// ---- suggestions -------------------------------------------------------

// ApplySuggestion applies a completed suggestion: a new plan order (owners
// and admins) or ingredient mappings (members) as a new recipe version.
func (s *Service) ApplySuggestion(ctx context.Context, userID, hh, id string) (storage.AIJob, error) {
	j, err := s.openSuggestion(ctx, userID, hh, id)
	if err != nil {
		return j, err
	}
	switch j.Kind {
	case JobSuggestOrder:
		var in OrderInput
		var res OrderResult
		if err := errors.Join(json.Unmarshal(j.Input, &in), json.Unmarshal(j.Result, &res)); err != nil {
			return j, err
		}
		assignment := map[int]string{}
		for k, v := range res.Assignment {
			n, _ := strconv.Atoi(k)
			assignment[n] = v
		}
		if _, err := s.ChangePlan(ctx, userID, hh, in.Week, Precondition{Version: int64(in.PlanVersion)}, assignment); err != nil {
			return j, err
		}
	case JobSuggestMapping:
		var in MappingInput
		var res MappingResult
		if err := errors.Join(json.Unmarshal(j.Input, &in), json.Unmarshal(j.Result, &res)); err != nil {
			return j, err
		}
		v, err := storage.GetRecipeVersion(ctx, s.db.R, in.RecipeID, in.Version)
		if err != nil {
			return j, err
		}
		var content recipe.Content
		if err := json.Unmarshal(v.Content, &content); err != nil {
			return j, err
		}
		for _, m := range res.Mappings {
			if m.Index < len(content.Ingredients) && content.Ingredients[m.Index].IngredientID == "" {
				content.Ingredients[m.Index].IngredientID = m.IngredientID
			}
		}
		if _, err := s.UpdateRecipe(ctx, UserActor(userID), hh, in.RecipeID, Precondition{Version: int64(in.Version)}, content,
			"Zutaten per KI-Vorschlag zugeordnet"); err != nil {
			return j, err
		}
	}
	return s.resolve(ctx, userID, j, "applied")
}

// DismissSuggestion hides a suggestion.
func (s *Service) DismissSuggestion(ctx context.Context, userID, hh, id string) (storage.AIJob, error) {
	j, err := s.openSuggestion(ctx, userID, hh, id)
	if err != nil {
		return j, err
	}
	return s.resolve(ctx, userID, j, "dismissed")
}

func (s *Service) openSuggestion(ctx context.Context, userID, hh, id string) (storage.AIJob, error) {
	need := household.PermRead
	j, err := storage.GetAIJob(ctx, s.db.R, id)
	if err == nil && j.HouseholdID == hh && j.Kind == JobSuggestOrder {
		need = household.PermUpdateProfile
	}
	if _, err := s.membership(ctx, s.db.R, hh, userID, need); err != nil {
		return j, err
	}
	switch {
	case err != nil || j.HouseholdID != hh:
		return j, ErrNotFound
	case j.Kind == JobRecipeGenerate:
		return j, invalid("", "only suggestions can be applied or dismissed")
	case j.Status != storage.JobCompleted || j.Resolution != "":
		return j, ErrJobClosed
	}
	return j, nil
}

func (s *Service) resolve(ctx context.Context, userID string, j storage.AIJob, resolution string) (storage.AIJob, error) {
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		now := s.now()
		cur, err := storage.GetAIJob(ctx, tx, j.ID)
		if err != nil {
			return err
		}
		if cur.Resolution != "" {
			return ErrJobClosed
		}
		cur.Resolution, cur.ResolvedBy = resolution, userID
		if err := storage.SaveAIJob(ctx, tx, &cur, now); err != nil {
			return err
		}
		j = cur
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: j.HouseholdID, ActorUserID: userID, Action: "ai.suggestion_" + resolution,
			TargetType: "ai_job", TargetID: j.ID, Details: map[string]any{"kind": j.Kind}, CreatedAt: now})
	})
	return j, err
}
