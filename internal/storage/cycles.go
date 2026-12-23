// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Cycle statuses (see internal/cycle for the state machine).
const (
	CycleScheduled      = "scheduled"
	CycleGenerating     = "generating"
	CycleVoting         = "voting"
	CycleRunoff         = "runoff"
	CycleFinalizing     = "finalizing"
	CyclePublished      = "published"
	CycleNeedsAttention = "needs_attention"
	CycleSkipped        = "skipped"
	CycleCanceled       = "canceled"
)

// Cycle is one planning cycle for one week of a household.
type Cycle struct {
	ID             string
	HouseholdID    string
	Week           string
	Status         string
	GenerationAt   time.Time
	VotingOpensAt  time.Time
	VotingClosesAt time.Time
	FinalizationAt time.Time
	RunoffClosesAt *time.Time
	Settings       json.RawMessage
	Attention      string
	Fallback       string
	ClosedEarly    bool
	Version        int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

const cycleCols = `id, household_id, week, status, generation_at, voting_opens_at, voting_closes_at, finalization_at, runoff_closes_at,
	settings, attention, fallback, closed_early, version, created_at, updated_at`

func scanCycle(row interface{ Scan(...any) error }) (Cycle, error) {
	var c Cycle
	var gen, opens, closes, final, created, updated int64
	var runoff sql.NullInt64
	var settings string
	var early int
	if err := row.Scan(&c.ID, &c.HouseholdID, &c.Week, &c.Status, &gen, &opens, &closes, &final, &runoff,
		&settings, &c.Attention, &c.Fallback, &early, &c.Version, &created, &updated); err != nil {
		return c, notFound(err)
	}
	c.GenerationAt, c.VotingOpensAt, c.VotingClosesAt, c.FinalizationAt = fromMS(gen), fromMS(opens), fromMS(closes), fromMS(final)
	c.RunoffClosesAt, c.Settings, c.ClosedEarly = optTime(runoff), json.RawMessage(settings), early == 1
	c.CreatedAt, c.UpdatedAt = fromMS(created), fromMS(updated)
	return c, nil
}

// InsertCycle stores a new cycle; ErrConflict if the week exists.
func InsertCycle(ctx context.Context, q Querier, c Cycle) error {
	_, err := q.ExecContext(ctx, `INSERT INTO cycles (id, household_id, week, status, generation_at, voting_opens_at, voting_closes_at,
			finalization_at, settings, version, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`,
		c.ID, c.HouseholdID, c.Week, c.Status, ms(c.GenerationAt), ms(c.VotingOpensAt), ms(c.VotingClosesAt), ms(c.FinalizationAt),
		string(c.Settings), ms(c.CreatedAt), ms(c.UpdatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// GetCycle loads a cycle of the household by week.
func GetCycle(ctx context.Context, q Querier, householdID, week string) (Cycle, error) {
	return scanCycle(q.QueryRowContext(ctx, `SELECT `+cycleCols+` FROM cycles WHERE household_id = ? AND week = ?`, householdID, week))
}

// GetCycleByID loads a cycle by ID.
func GetCycleByID(ctx context.Context, q Querier, id string) (Cycle, error) {
	return scanCycle(q.QueryRowContext(ctx, `SELECT `+cycleCols+` FROM cycles WHERE id = ?`, id))
}

func scanCycles(rows *sql.Rows, err error) ([]Cycle, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Cycle
	for rows.Next() {
		c, err := scanCycle(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListCycles returns a household's cycles, newest week first.
func ListCycles(ctx context.Context, q Querier, householdID string, limit int) ([]Cycle, error) {
	return scanCycles(q.QueryContext(ctx, `SELECT `+cycleCols+` FROM cycles WHERE household_id = ? ORDER BY week DESC LIMIT ?`, householdID, limit))
}

// ActiveCycles returns all cycles that still need the scheduler.
func ActiveCycles(ctx context.Context, q Querier) ([]Cycle, error) {
	return scanCycles(q.QueryContext(ctx, `SELECT `+cycleCols+` FROM cycles
		WHERE status IN ('scheduled', 'generating', 'voting', 'runoff', 'finalizing') ORDER BY voting_opens_at`))
}

// CycleChange is a compare-and-set transition.
type CycleChange struct {
	From, To       string
	Attention      *string
	Fallback       *string
	ClosedEarly    *bool
	RunoffClosesAt *time.Time
}

// TransitionCycle moves a cycle from c.From to c.To if it is still in
// c.From; otherwise ErrConflict (someone else moved it).
func TransitionCycle(ctx context.Context, q Querier, id string, c CycleChange, now time.Time) error {
	sets, args := "status = ?, version = version + 1, updated_at = ?", []any{c.To, ms(now)}
	if c.Attention != nil {
		sets += ", attention = ?"
		args = append(args, *c.Attention)
	}
	if c.Fallback != nil {
		sets += ", fallback = ?"
		args = append(args, *c.Fallback)
	}
	if c.ClosedEarly != nil {
		sets += ", closed_early = ?"
		args = append(args, boolInt(*c.ClosedEarly))
	}
	if c.RunoffClosesAt != nil {
		sets += ", runoff_closes_at = ?"
		args = append(args, ms(*c.RunoffClosesAt))
	}
	args = append(args, id, c.From)
	res, err := q.ExecContext(ctx, `UPDATE cycles SET `+sets+` WHERE id = ? AND status = ?`, args...)
	if err := affected(res, err); err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrConflict
		}
		return err
	}
	return nil
}

// Proposal is a recipe up for vote in one class of a cycle.
type Proposal struct {
	ID            string
	CycleID       string
	Class         string
	RecipeID      string
	RecipeVersion int
	Source        string
	Marked        bool
	Position      int
	RemovedAt     *time.Time
	RemovedBy     string
	RemovedReason string
	CreatedAt     time.Time
	Explanation   json.RawMessage // why the archive proposed it; nil otherwise
	// Filled by ListProposals.
	Title string
}

// InsertProposal stores a proposal; ErrConflict for a recipe already
// proposed in that class.
func InsertProposal(ctx context.Context, q Querier, p Proposal) error {
	_, err := q.ExecContext(ctx, `INSERT INTO cycle_proposals (id, cycle_id, class, recipe_id, recipe_version, source, marked, position, created_at, explanation)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, p.ID, p.CycleID, p.Class, p.RecipeID, p.RecipeVersion, p.Source, boolInt(p.Marked), p.Position, ms(p.CreatedAt),
		string(p.Explanation))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// ListProposals returns the proposals of a cycle (including removed ones)
// with the recipe title of the proposed version.
func ListProposals(ctx context.Context, q Querier, cycleID string) ([]Proposal, error) {
	rows, err := q.QueryContext(ctx, `SELECT p.id, p.cycle_id, p.class, p.recipe_id, p.recipe_version, p.source, p.marked, p.position,
			p.removed_at, COALESCE(p.removed_by, ''), p.removed_reason, p.created_at, COALESCE(json_extract(v.content, '$.title'), ''), p.explanation
		FROM cycle_proposals p LEFT JOIN recipe_versions v ON v.recipe_id = p.recipe_id AND v.number = p.recipe_version
		WHERE p.cycle_id = ? ORDER BY p.class, p.position`, cycleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Proposal
	for rows.Next() {
		var p Proposal
		var marked int
		var removed sql.NullInt64
		var c int64
		var explanation string
		if err := rows.Scan(&p.ID, &p.CycleID, &p.Class, &p.RecipeID, &p.RecipeVersion, &p.Source, &marked, &p.Position,
			&removed, &p.RemovedBy, &p.RemovedReason, &c, &p.Title, &explanation); err != nil {
			return nil, err
		}
		if explanation != "" {
			p.Explanation = json.RawMessage(explanation)
		}
		p.Marked, p.RemovedAt, p.CreatedAt = marked == 1, optTime(removed), fromMS(c)
		out = append(out, p)
	}
	return out, rows.Err()
}

// RemoveProposal takes a proposal out of a running vote.
func RemoveProposal(ctx context.Context, q Querier, cycleID, proposalID, by, reason string, now time.Time) error {
	return affected(q.ExecContext(ctx, `UPDATE cycle_proposals SET removed_at = ?, removed_by = ?, removed_reason = ?
		WHERE id = ? AND cycle_id = ? AND removed_at IS NULL`, ms(now), by, reason, proposalID, cycleID))
}

// VoteRow is one stored vote.
type VoteRow struct {
	UserID     string
	ProposalID string
	Vote       string
	UpdatedAt  time.Time
}

// SetVote stores or replaces a vote; an empty vote deletes it.
func SetVote(ctx context.Context, q Querier, cycleID, userID, proposalID, vote string, now time.Time) error {
	if vote == "" {
		_, err := q.ExecContext(ctx, `DELETE FROM cycle_votes WHERE cycle_id = ? AND user_id = ? AND proposal_id = ?`, cycleID, userID, proposalID)
		return err
	}
	_, err := q.ExecContext(ctx, `INSERT INTO cycle_votes (cycle_id, user_id, proposal_id, vote, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (cycle_id, user_id, proposal_id) DO UPDATE SET vote = excluded.vote, updated_at = excluded.updated_at`,
		cycleID, userID, proposalID, vote, ms(now))
	return err
}

// ListVotes returns all votes of a cycle.
func ListVotes(ctx context.Context, q Querier, cycleID string) ([]VoteRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT user_id, proposal_id, vote, updated_at FROM cycle_votes WHERE cycle_id = ? ORDER BY user_id, proposal_id`, cycleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VoteRow
	for rows.Next() {
		var v VoteRow
		var u int64
		if err := rows.Scan(&v.UserID, &v.ProposalID, &v.Vote, &u); err != nil {
			return nil, err
		}
		v.UpdatedAt = fromMS(u)
		out = append(out, v)
	}
	return out, rows.Err()
}

// Ballot is a voter's state in one round.
type Ballot struct {
	UserID      string
	Round       int
	SubmittedAt *time.Time
	UpdatedAt   time.Time
}

// TouchBallot records activity on a ballot; submitted sets or clears the
// "done" mark.
func TouchBallot(ctx context.Context, q Querier, cycleID, userID string, round int, submitted *bool, now time.Time) error {
	if submitted == nil {
		_, err := q.ExecContext(ctx, `INSERT INTO cycle_ballots (cycle_id, user_id, round, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (cycle_id, user_id, round) DO UPDATE SET updated_at = excluded.updated_at`, cycleID, userID, round, ms(now))
		return err
	}
	var at any
	if *submitted {
		at = ms(now)
	}
	_, err := q.ExecContext(ctx, `INSERT INTO cycle_ballots (cycle_id, user_id, round, submitted_at, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (cycle_id, user_id, round) DO UPDATE SET submitted_at = excluded.submitted_at, updated_at = excluded.updated_at`,
		cycleID, userID, round, at, ms(now))
	return err
}

// ListBallots returns the ballots of a round.
func ListBallots(ctx context.Context, q Querier, cycleID string, round int) ([]Ballot, error) {
	rows, err := q.QueryContext(ctx, `SELECT user_id, round, submitted_at, updated_at FROM cycle_ballots WHERE cycle_id = ? AND round = ?`, cycleID, round)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Ballot
	for rows.Next() {
		var b Ballot
		var sub sql.NullInt64
		var u int64
		if err := rows.Scan(&b.UserID, &b.Round, &sub, &u); err != nil {
			return nil, err
		}
		b.SubmittedAt, b.UpdatedAt = optTime(sub), fromMS(u)
		out = append(out, b)
	}
	return out, rows.Err()
}

// SetRunoffPicks replaces a voter's runoff picks.
func SetRunoffPicks(ctx context.Context, q Querier, cycleID, userID string, proposalIDs []string, now time.Time) error {
	if _, err := q.ExecContext(ctx, `DELETE FROM cycle_runoff_picks WHERE cycle_id = ? AND user_id = ?`, cycleID, userID); err != nil {
		return err
	}
	for _, p := range proposalIDs {
		if _, err := q.ExecContext(ctx, `INSERT INTO cycle_runoff_picks (cycle_id, user_id, proposal_id, created_at) VALUES (?, ?, ?, ?)`,
			cycleID, userID, p, ms(now)); err != nil {
			return err
		}
	}
	return nil
}

// ListRunoffPicks returns picks by user.
func ListRunoffPicks(ctx context.Context, q Querier, cycleID string) (map[string][]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT user_id, proposal_id FROM cycle_runoff_picks WHERE cycle_id = ? ORDER BY user_id, created_at, proposal_id`, cycleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var u, p string
		if err := rows.Scan(&u, &p); err != nil {
			return nil, err
		}
		out[u] = append(out[u], p)
	}
	return out, rows.Err()
}

// SaveDecision stores a decision unless one exists for the cycle, class
// and round, and returns the stored one: a retry never draws again.
func SaveDecision(ctx context.Context, q Querier, cycleID, class string, round int, decision json.RawMessage, now time.Time) (json.RawMessage, error) {
	if _, err := q.ExecContext(ctx, `INSERT INTO selection_decisions (id, cycle_id, class, round, decision, created_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (cycle_id, class, round) DO NOTHING`, NewID(), cycleID, class, round, string(decision), ms(now)); err != nil {
		return nil, err
	}
	return GetDecision(ctx, q, cycleID, class, round)
}

// GetDecision loads a stored decision.
func GetDecision(ctx context.Context, q Querier, cycleID, class string, round int) (json.RawMessage, error) {
	var raw string
	err := q.QueryRowContext(ctx, `SELECT decision FROM selection_decisions WHERE cycle_id = ? AND class = ? AND round = ?`, cycleID, class, round).Scan(&raw)
	return json.RawMessage(raw), notFound(err)
}

// InsertOutbox queues an event.
func InsertOutbox(ctx context.Context, q Querier, householdID, kind string, payload any, now time.Time) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `INSERT INTO outbox (household_id, kind, payload, created_at) VALUES (?, ?, ?, ?)`, householdID, kind, string(b), ms(now))
	return err
}

// HouseholdIDs lists all households (for the scheduler).
func HouseholdIDs(ctx context.Context, q Querier) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM households ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ArchiveRecipe is a recipe as the proposal step sees it.
type ArchiveRecipe struct {
	ID         string
	Version    int
	Content    json.RawMessage
	EveryWeeks int  // 0 without a recurrence rule
	InVotes    bool // false: kept out of the votes on purpose
}

// ArchiveRecipes returns the current version of every recipe in the
// household's archive.
func ArchiveRecipes(ctx context.Context, q Querier, householdID string) ([]ArchiveRecipe, error) {
	rows, err := q.QueryContext(ctx, `SELECT r.id, r.current_version, v.content, COALESCE(rr.every_weeks, 0), r.in_votes
		FROM recipes r JOIN recipe_versions v ON v.recipe_id = r.id AND v.number = r.current_version
		LEFT JOIN recipe_recurrences rr ON rr.recipe_id = r.id
		WHERE r.household_id = ? AND r.deleted_at IS NULL ORDER BY r.id`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ArchiveRecipe
	for rows.Next() {
		var a ArchiveRecipe
		var content string
		var inVotes int
		if err := rows.Scan(&a.ID, &a.Version, &content, &a.EveryWeeks, &inVotes); err != nil {
			return nil, err
		}
		a.Content, a.InVotes = json.RawMessage(content), inVotes == 1
		out = append(out, a)
	}
	return out, rows.Err()
}

// LastWonWeek returns, per recipe, the latest week in which it won.
func LastWonWeek(ctx context.Context, q Querier, householdID string) (map[string]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT p.recipe_id, max(c.week) FROM selection_decisions d
		JOIN cycles c ON c.id = d.cycle_id
		JOIN json_each(d.decision, '$.winners') w
		JOIN cycle_proposals p ON p.id = w.value
		WHERE c.household_id = ? AND c.status = 'published' GROUP BY p.recipe_id`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, week string
		if err := rows.Scan(&id, &week); err != nil {
			return nil, err
		}
		out[id] = week
	}
	return out, rows.Err()
}
