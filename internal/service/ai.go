// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/ai"
	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/config"
	"github.com/RealNerDoe/GoMnom/internal/cycle"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/macros"
	"github.com/RealNerDoe/GoMnom/internal/planner"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Job kinds.
const (
	JobRecipeGenerate = "recipe.generate"
	JobSuggestOrder   = "mealplan.suggest_order"
	JobSuggestMapping = "ingredient.suggest_mapping"
)

// JobKinds lists all kinds.
var JobKinds = []string{JobRecipeGenerate, JobSuggestOrder, JobSuggestMapping}

// Job protocol limits.
const (
	JobSchemaVersion = 1
	MaxJobAttempts   = 3 // claims per job
	MaxCorrections   = 3 // rejected results per claim
	AgentLease       = 5 * time.Minute
	InternalLease    = 10 * time.Minute
	orderJobTTL      = 48 * time.Hour
	mappingJobTTL    = 7 * 24 * time.Hour
	maxReuseOffered  = 30
	maxTitlesOffered = 30
)

// AI errors.
var (
	ErrAIDisabled = errors.New("AI is disabled on this instance")
	ErrLeaseLost  = errors.New("the job lease is no longer held")
	ErrJobClosed  = errors.New("the job is no longer open")
)

// JobRejectedError is a result the core refused; the worker may correct
// it while corrections remain.
type JobRejectedError struct {
	ValidationError
	Remaining int // corrections left in this lease
}

func (e *JobRejectedError) Unwrap() error { return &e.ValidationError }

// aiRuntime is the instance's AI configuration.
type aiRuntime struct {
	mode    string
	client  *ai.Client // nil unless internal_provider with a configured provider
	metrics *ai.Metrics
	wake    chan struct{}
	// maxRequests caps provider requests per household and month, independent
	// of prices (0: no cap).
	maxRequests int
}

// ConfigureAILimit sets the monthly cap of provider requests per household.
func (s *Service) ConfigureAILimit(maxRequests int) { s.aiCfg.maxRequests = maxRequests }

// ConfigureAI sets the AI mode and, for internal_provider, the provider
// client. Without a call AI is disabled.
func (s *Service) ConfigureAI(mode string, client *ai.Client, m *ai.Metrics) {
	if m == nil {
		m = ai.NewMetrics()
	}
	s.aiCfg = aiRuntime{mode: mode, client: client, metrics: m, wake: make(chan struct{}, 1)}
}

func (s *Service) aiOn() bool { return s.aiCfg.mode != "" && s.aiCfg.mode != config.AIModeDisabled }

func (s *Service) wakeAI() {
	select {
	case s.aiCfg.wake <- struct{}{}:
	default:
	}
}

// ---- settings ------------------------------------------------------------

// AISettingsInput is what owners and admins change.
type AISettingsInput struct {
	Enabled         bool
	BudgetCents     int
	RecipesPerCycle int
}

// AgentInfo is a service account that may take jobs.
type AgentInfo struct {
	ID         string
	Name       string
	LastUsedAt *time.Time
}

// AIStatus is the AI view of a household.
type AIStatus struct {
	Settings      storage.AISettings
	Mode          string
	Provider      string // internal_provider only
	Model         string
	ProviderReady bool
	MonthStart    time.Time
	Usage         storage.UsageTotals
	Agents        []AgentInfo
	OpenJobs      int
}

func monthStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// AIStatus returns settings, budget use and agents (members).
func (s *Service) AIStatus(ctx context.Context, userID, hh string) (AIStatus, error) {
	var st AIStatus
	if _, err := s.membership(ctx, s.db.R, hh, userID, household.PermRead); err != nil {
		return st, err
	}
	return s.aiStatus(ctx, hh)
}

func (s *Service) aiStatus(ctx context.Context, hh string) (AIStatus, error) {
	var st AIStatus
	var err error
	if st.Settings, err = storage.GetAISettings(ctx, s.db.R, hh); err != nil {
		return st, err
	}
	st.Mode = s.aiCfg.mode
	if st.Mode == "" {
		st.Mode = config.AIModeDisabled
	}
	if c := s.aiCfg.client; c != nil && st.Mode == config.AIModeInternalProvider {
		st.Provider, st.Model, st.ProviderReady = c.Provider.Name(), c.Provider.Model(), true
	}
	now := s.now()
	st.MonthStart = monthStart(now)
	if st.Usage, err = storage.AIUsageBetween(ctx, s.db.R, hh, st.MonthStart, st.MonthStart.AddDate(0, 1, 0)); err != nil {
		return st, err
	}
	accounts, err := storage.ListServiceAccounts(ctx, s.db.R, hh)
	if err != nil {
		return st, err
	}
	for _, a := range accounts {
		if slices.Contains(a.Scopes, ScopeJobsClaim) {
			st.Agents = append(st.Agents, AgentInfo{ID: a.ID, Name: a.Name, LastUsedAt: a.LastUsedAt})
		}
	}
	err = s.db.R.QueryRowContext(ctx, `SELECT count(*) FROM ai_jobs WHERE household_id = ? AND status IN ('pending', 'leased')`, hh).Scan(&st.OpenJobs)
	return st, err
}

// SetAISettings changes the opt-in, budget and recipes per cycle (owners
// and admins).
func (s *Service) SetAISettings(ctx context.Context, userID, hh string, pre Precondition, in AISettingsInput) (AIStatus, error) {
	var e ValidationError
	if in.BudgetCents < 0 || in.BudgetCents > 100000 {
		e.Fields = append(e.Fields, FieldError{"/budgetCents", "must be between 0 and 100000"})
	}
	if in.RecipesPerCycle < 0 || in.RecipesPerCycle > 10 {
		e.Fields = append(e.Fields, FieldError{"/recipesPerCycle", "must be between 0 and 10"})
	}
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, hh, userID, household.PermUpdateProfile); err != nil {
			return err
		}
		if len(e.Fields) > 0 {
			return &e
		}
		cur, err := storage.GetAISettings(ctx, tx, hh)
		if err != nil {
			return err
		}
		if err := pre.check(cur.Version); err != nil {
			return err
		}
		next := storage.AISettings{HouseholdID: hh, Enabled: in.Enabled, BudgetCents: in.BudgetCents, RecipesPerCycle: in.RecipesPerCycle, UpdatedBy: userID}
		if _, err := storage.SaveAISettings(ctx, tx, next, cur.Version, now); err != nil {
			if errors.Is(err, storage.ErrConflict) {
				return ErrVersionMismatch
			}
			return err
		}
		if cur.Enabled && !in.Enabled {
			// Opting out cancels everything that would send data.
			if _, err := tx.ExecContext(ctx, `UPDATE ai_jobs SET status = 'canceled', error = 'AI was switched off', version = version + 1,
				updated_at = ? WHERE household_id = ? AND status IN ('pending', 'leased')`, now.UnixMilli(), hh); err != nil {
				return err
			}
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: hh, ActorUserID: userID, Action: "ai.settings_changed",
			TargetType: "household", TargetID: hh, Details: map[string]any{"enabled": in.Enabled, "budgetCents": in.BudgetCents,
				"recipesPerCycle": in.RecipesPerCycle}, CreatedAt: now})
	})
	if err != nil {
		return AIStatus{}, err
	}
	s.Wake() // a generating cycle may need its job now
	return s.aiStatus(ctx, hh)
}

// AIJobs lists a household's jobs (members).
func (s *Service) AIJobs(ctx context.Context, userID, hh string, f storage.AIJobQuery) ([]storage.AIJob, error) {
	if _, err := s.membership(ctx, s.db.R, hh, userID, household.PermRead); err != nil {
		return nil, err
	}
	if f.Kind != "" && !slices.Contains(JobKinds, f.Kind) {
		return nil, invalid("/kind", "unknown job kind")
	}
	if f.Limit < 0 || f.Limit > 100 {
		return nil, invalid("/limit", "must be between 1 and 100")
	}
	return storage.ListAIJobs(ctx, s.db.R, hh, f)
}

// ---- job inputs ----------------------------------------------------------

// CatalogEntry is an ingredient an agent may reference.
type CatalogEntry struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Dimension string   `json:"dimension"` // mass, volume or count: the natural unit
	Allergens []string `json:"allergens,omitempty"`
}

// GenerateConstraints are the hard and soft rules for new recipes.
type GenerateConstraints struct {
	DietTags          []string `json:"dietTags"`
	ExcludedAllergens []string `json:"excludedAllergens"` // aggregated over members, without names
	// ExcludedIngredients are catalog IDs members exclude (ADR 0012), merged, without names.
	ExcludedIngredients []string `json:"excludedIngredients"`
	Devices             []string `json:"devices"`
	Servings            int      `json:"servings"`
	ActiveMinutesMax    int      `json:"activeMinutesMax,omitempty"`
	TotalMinutesMax     int      `json:"totalMinutesMax,omitempty"`
	// MacroTarget is a soft goal, only set when the household turned it on.
	MacroTarget *MacroTarget `json:"macroTarget,omitempty"`
}

// MacroTarget is the household's nutrition target for the AI: shares of
// the kcal from protein, fat and carbs, limits per portion and days per
// week with food groups. A soft goal.
type MacroTarget struct {
	ProteinPct          int                         `json:"proteinPct"`
	FatPct              int                         `json:"fatPct"`
	CarbsPct            int                         `json:"carbsPct"`
	FiberMinPerPortionG float64                     `json:"fiberMinPerPortionG,omitempty"`
	SaltMaxPerPortionG  float64                     `json:"saltMaxPerPortionG,omitempty"`
	SugarMaxPerPortionG float64                     `json:"sugarMaxPerPortionG,omitempty"`
	FoodGroupsPerWeek   map[string]macros.GroupGoal `json:"foodGroupsPerWeek,omitempty"`
}

// ReuseCandidate is an archive recipe that meets the hard rules.
type ReuseCandidate struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Tags  []string `json:"tags"`
	Batch bool     `json:"batchSuitable"`
}

// GenerateInput is the input of recipe.generate.
type GenerateInput struct {
	Week        string              `json:"week"`
	Language    string              `json:"language"`
	Want        map[string]int      `json:"want"` // class → number of recipes
	Constraints GenerateConstraints `json:"constraints"`
	Avoid       []string            `json:"avoidTitles"` // already proposed or eaten recently
	Liked       []string            `json:"likedTitles"` // favorites of the household
	Reuse       []ReuseCandidate    `json:"reuseCandidates"`
	Feedback    Feedback            `json:"feedback"` // ratings, aggregated without names or comments
	Catalog     []CatalogEntry      `json:"catalog"`
}

// GeneratedRecipe is a new recipe for a class.
type GeneratedRecipe struct {
	Class  string         `json:"class"`
	Recipe recipe.Content `json:"recipe"`
}

// ReusedRecipe proposes an archive recipe.
type ReusedRecipe struct {
	Class    string `json:"class"`
	RecipeID string `json:"recipeId"`
}

// GenerateResult is the result of recipe.generate.
type GenerateResult struct {
	Recipes []GeneratedRecipe `json:"recipes"`
	Reuse   []ReusedRecipe    `json:"reuse"`
}

// OrderSlot is a cooking slot of the plan.
type OrderSlot struct {
	Index              int      `json:"index"`
	Weekday            string   `json:"weekday"`
	Class              string   `json:"class"`
	MealsCovered       int      `json:"mealsCovered"`
	Eaters             int      `json:"eaters"`
	MaxActiveMinutes   int      `json:"maxActiveMinutes,omitempty"`
	UnavailableDevices []string `json:"unavailableDevices,omitempty"`
}

// OrderDish is a dish to place.
type OrderDish struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Class         string   `json:"class"`
	ActiveMinutes int      `json:"activeMinutes"`
	ShelfLifeDays int      `json:"shelfLifeDays"`
	Devices       []string `json:"devices"`
	ContainsRice  bool     `json:"containsRice"`
}

// OrderInput is the input of mealplan.suggest_order.
type OrderInput struct {
	Week            string            `json:"week"`
	PlanVersion     int               `json:"planVersion"`
	Slots           []OrderSlot       `json:"slots"`
	Dishes          []OrderDish       `json:"dishes"`
	Current         map[string]string `json:"current"` // slot index → dish ID
	LeftoverCapDays int               `json:"leftoverCapDays"`
}

// OrderResult is the result of mealplan.suggest_order.
type OrderResult struct {
	Assignment map[string]string `json:"assignment"` // slot index → dish ID, all slots
	Reason     string            `json:"reason"`
}

// MappingLine is an unmapped ingredient line.
type MappingLine struct {
	Index  int    `json:"index"`
	Name   string `json:"name"`
	Amount string `json:"amount,omitempty"`
	Unit   string `json:"unit"`
}

// MappingInput is the input of ingredient.suggest_mapping.
type MappingInput struct {
	RecipeID string         `json:"recipeId"`
	Version  int            `json:"version"`
	Title    string         `json:"title"`
	Lines    []MappingLine  `json:"lines"`
	Catalog  []CatalogEntry `json:"catalog"`
}

// LineMapping maps one line to a catalog ingredient.
type LineMapping struct {
	Index        int    `json:"index"`
	IngredientID string `json:"ingredientId"`
}

// MappingResult is the result of ingredient.suggest_mapping.
type MappingResult struct {
	Mappings []LineMapping `json:"mappings"`
}

func catalogFor(ctx context.Context, q storage.Querier, hh, lang string) ([]CatalogEntry, error) {
	ings, err := storage.ListIngredients(ctx, q, hh)
	if err != nil {
		return nil, err
	}
	out := make([]CatalogEntry, 0, len(ings))
	for _, i := range ings {
		if i.Retired {
			continue
		}
		out = append(out, catalogEntry(i, lang))
	}
	return out, nil
}

func catalogEntry(i catalog.Ingredient, lang string) CatalogEntry {
	return CatalogEntry{ID: i.ID, Name: i.Name.For(lang), Dimension: string(i.Dimension), Allergens: i.Allergens}
}

// queueJob stores a job unless one for the subject exists. The household
// must have opted in and AI must be on.
func (s *Service) queueJob(ctx context.Context, tx *sql.Tx, hh, kind, subject string, input any, deadline, now time.Time) error {
	raw, err := json.Marshal(input)
	if err != nil {
		return err
	}
	err = storage.InsertAIJob(ctx, tx, storage.AIJob{ID: storage.NewID(), HouseholdID: hh, Kind: kind, Subject: subject,
		SchemaVersion: JobSchemaVersion, Input: raw, MaxAttempts: MaxJobAttempts, DeadlineAt: deadline, CreatedAt: now})
	if errors.Is(err, storage.ErrConflict) {
		return nil
	}
	if err == nil {
		s.aiCfg.metrics.Job(kind, "queued")
		s.wakeAI()
	}
	return err
}

func (s *Service) aiEnabledFor(ctx context.Context, q storage.Querier, hh string) (storage.AISettings, bool, error) {
	if !s.aiOn() {
		return storage.AISettings{}, false, nil
	}
	st, err := storage.GetAISettings(ctx, q, hh)
	return st, err == nil && st.Enabled, err
}

// ensureGenerateJob queues recipe.generate for a generating cycle.
func (s *Service) ensureGenerateJob(ctx context.Context, c storage.Cycle, now time.Time) error {
	if !now.Before(c.VotingOpensAt) {
		return nil
	}
	st, on, err := s.aiEnabledFor(ctx, s.db.R, c.HouseholdID)
	if err != nil || !on || st.RecipesPerCycle == 0 {
		return err
	}
	if _, err := storage.FindAIJob(ctx, s.db.R, JobRecipeGenerate, c.ID); err == nil || !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		in, err := s.generateInput(ctx, tx, c, st.RecipesPerCycle)
		if err != nil || in.Want["single"]+in.Want["batch"] == 0 {
			return err
		}
		return s.queueJob(ctx, tx, c.HouseholdID, JobRecipeGenerate, c.ID, in, c.VotingOpensAt, now)
	})
}

func (s *Service) generateInput(ctx context.Context, q storage.Querier, c storage.Cycle, perCycle int) (GenerateInput, error) {
	var in GenerateInput
	settings, err := decodeSettings(c.Settings)
	if err != nil {
		return in, err
	}
	h, _, err := s.loadHousehold(ctx, q, c.HouseholdID)
	if err != nil {
		return in, err
	}
	proposals, err := storage.ListProposals(ctx, q, c.ID)
	if err != nil {
		return in, err
	}
	in.Week = c.Week
	in.Want = map[string]int{}
	room := map[string]int{}
	for _, class := range Classes {
		room[class] = max(settings.SlotsOf(class)*settings.ProposalsPerSlot-countActive(proposals, class), 0)
	}
	for left := perCycle; left > 0; {
		placed := false
		for _, class := range Classes {
			if left > 0 && in.Want[class] < room[class] {
				in.Want[class]++
				left--
				placed = true
			}
		}
		if !placed {
			break
		}
	}
	if in.Language, err = storage.HouseholdLanguage(ctx, q, c.HouseholdID); err != nil {
		return in, err
	}
	rules, err := householdRules(ctx, q, c.HouseholdID)
	if err != nil {
		return in, err
	}
	p := h.Profile
	in.Constraints = GenerateConstraints{DietTags: nonNil(p.DietTags), ExcludedAllergens: sortedKeys(rules.Allergens),
		ExcludedIngredients: sortedKeys(rules.Excluded), Devices: nonNil(p.Devices),
		Servings: p.DefaultServings, ActiveMinutesMax: p.Targets.ActiveMinutesMax, TotalMinutesMax: p.Targets.TotalMinutesMax}
	target, _, err := loadNutritionTarget(ctx, q, c.HouseholdID)
	if err != nil {
		return in, err
	}
	if target.Enabled {
		goals := map[string]macros.GroupGoal{}
		hidden := macros.HiddenGroups(p.DietTags)
		for g, goal := range target.GroupGoals {
			if !hidden[g] && (goal.MinDays > 0 || goal.MaxDays > 0) {
				goals[g] = goal
			}
		}
		in.Constraints.MacroTarget = &MacroTarget{ProteinPct: target.Protein, FatPct: target.Fat, CarbsPct: target.Carbs,
			FiberMinPerPortionG: target.FiberPerPortion, SaltMaxPerPortionG: target.SaltMaxPerPortion,
			SugarMaxPerPortionG: target.SugarMaxPerPortion, FoodGroupsPerWeek: goals}
	}
	lookup, err := lookupFor(ctx, q, c.HouseholdID)
	if err != nil {
		return in, err
	}
	archive, err := storage.ArchiveRecipes(ctx, q, c.HouseholdID)
	if err != nil {
		return in, err
	}
	lastWon, err := storage.LastWonWeek(ctx, q, c.HouseholdID)
	if err != nil {
		return in, err
	}
	week, err := cycle.ParseWeek(c.Week)
	if err != nil {
		return in, err
	}
	recent := week.Add(-3).String()
	proposed := map[string]bool{}
	for _, pr := range proposals {
		proposed[pr.RecipeID] = true
		in.Avoid = append(in.Avoid, pr.Title)
	}
	in.Reuse = []ReuseCandidate{}
	for _, a := range archive {
		var content recipe.Content
		if json.Unmarshal(a.Content, &content) != nil {
			continue
		}
		if last := lastWon[a.ID]; last != "" && last >= recent {
			if len(in.Avoid) < maxTitlesOffered {
				in.Avoid = append(in.Avoid, content.Title)
			}
			continue
		}
		if proposed[a.ID] || !a.InVotes || len(in.Reuse) >= maxReuseOffered || !eligible(content, recipe.Derive(content, lookup), p, rules) {
			continue
		}
		in.Reuse = append(in.Reuse, ReuseCandidate{ID: a.ID, Title: content.Title, Tags: nonNil(content.Tags), Batch: content.BatchSuitable})
	}
	in.Avoid = nonNil(in.Avoid)
	if in.Liked, err = storage.FavoriteTitles(ctx, q, c.HouseholdID, maxTitlesOffered); err != nil {
		return in, err
	}
	in.Liked = nonNil(in.Liked)
	if in.Feedback, err = feedbackFor(ctx, q, c.HouseholdID, c.Week); err != nil {
		return in, err
	}
	in.Catalog, err = catalogFor(ctx, q, c.HouseholdID, in.Language)
	return in, err
}

// householdRules merges the members' allergens and excluded ingredients.
func householdRules(ctx context.Context, q storage.Querier, hh string) (dietRules, error) {
	members, err := storage.ListMembers(ctx, q, hh)
	if err != nil {
		return dietRules{}, err
	}
	return memberRules(members), nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// planInputSnapshot is what placePlan used and decided.
type planInputSnapshot struct {
	input      planner.Input
	assignment map[int]string
}

// queueOrderJob asks for a better order of a freshly published plan.
func (s *Service) queueOrderJob(ctx context.Context, tx *sql.Tx, c storage.Cycle, in planInputSnapshot, version int, now time.Time) error {
	if _, on, err := s.aiEnabledFor(ctx, tx, c.HouseholdID); err != nil || !on {
		return err
	}
	oi := OrderInput{Week: c.Week, PlanVersion: version, Current: map[string]string{}, LeftoverCapDays: in.input.LeftoverCapDays}
	for _, sl := range in.input.Slots {
		day := in.input.Days[sl.Day]
		oi.Slots = append(oi.Slots, OrderSlot{Index: sl.Index, Weekday: planner.WeekdayName(sl.Day), Class: sl.Class, MealsCovered: sl.MealsCovered,
			Eaters: in.input.Eaters[sl.Day], MaxActiveMinutes: day.MaxActiveMinutes, UnavailableDevices: day.UnavailableDevices})
	}
	for _, d := range in.input.Dishes {
		oi.Dishes = append(oi.Dishes, OrderDish{ID: d.ID, Title: d.Title, Class: d.Class, ActiveMinutes: d.ActiveMinutes,
			ShelfLifeDays: d.ShelfLifeDays, Devices: nonNil(d.Devices), ContainsRice: d.ContainsRice})
	}
	for slot, dish := range in.assignment {
		oi.Current[fmt.Sprint(slot)] = dish
	}
	return s.queueJob(ctx, tx, c.HouseholdID, JobSuggestOrder, fmt.Sprintf("%s:v%d", c.ID, version), oi, now.Add(orderJobTTL), now)
}

// queueMappingJob asks for catalog IDs of unmapped lines.
func (s *Service) queueMappingJob(ctx context.Context, tx *sql.Tx, hh, recipeID string, version int, c recipe.Content, now time.Time) error {
	if countUnmapped(c) == 0 {
		return nil
	}
	if _, on, err := s.aiEnabledFor(ctx, tx, hh); err != nil || !on {
		return err
	}
	lang := c.Language
	if lang == "" {
		lang = "de"
	}
	in := MappingInput{RecipeID: recipeID, Version: version, Title: c.Title}
	for i, l := range c.Ingredients {
		if l.IngredientID == "" {
			in.Lines = append(in.Lines, MappingLine{Index: i, Name: l.Name, Amount: l.Amount, Unit: string(l.Unit)})
		}
	}
	var err error
	if in.Catalog, err = catalogFor(ctx, tx, hh, lang); err != nil {
		return err
	}
	return s.queueJob(ctx, tx, hh, JobSuggestMapping, fmt.Sprintf("%s:v%d", recipeID, version), in, now.Add(mappingJobTTL), now)
}
