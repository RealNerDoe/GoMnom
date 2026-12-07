// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/RealNerDoe/GoMnom/internal/cycle"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/selection"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Participation states.
const (
	ParticipationDone      = "done"        // submitted
	ParticipationVoting    = "voting"      // some votes, not submitted
	ParticipationNotVoting = "not_started" // nothing yet
)

// Participant is what everyone may see about another member during a
// vote: whether they are done, never how they voted.
type Participant struct {
	UserID      string
	DisplayName string
	State       string
	Votes       int // number of proposals voted on (not the votes)
}

// ProposalView is a proposal with the caller's vote and, once decided,
// its aggregated score.
type ProposalView struct {
	storage.Proposal
	MyVote string
	Score  *selection.Score // after the vote closed
	Winner bool
	Filler bool
}

// RunoffView is the runoff of one class.
type RunoffView struct {
	Class      string
	Candidates []string // proposal IDs
	Fixed      []string
	Pick       int
	MyPicks    []string
}

// CycleView is everything a member sees of a cycle.
type CycleView struct {
	Cycle         storage.Cycle
	Settings      CycleSettings
	Proposals     []ProposalView
	Participation []Participant
	Submitted     bool // the caller's "done" in the current round
	VetosUsed     int
	Decisions     map[string]StoredDecision // by class, latest round; after the vote closed
	Runoffs       []RunoffView
}

// Week returns the cycle's week.
func (v CycleView) Week() string { return v.Cycle.Week }

// CurrentCycle returns the cycle of the week being planned now, creating
// it if needed.
func (s *Service) CurrentCycle(ctx context.Context, userID, householdID string) (CycleView, error) {
	if _, err := s.membership(ctx, s.db.R, householdID, userID, household.PermRead); err != nil {
		return CycleView{}, err
	}
	now := s.now()
	if err := s.ensureCycle(ctx, householdID, now); err != nil {
		return CycleView{}, err
	}
	h, loc, err := s.loadHousehold(ctx, s.db.R, householdID)
	if err != nil {
		return CycleView{}, err
	}
	week := cycle.PlanningWeek(now, h.Profile.Schedule, loc)
	// Perform transitions that are already due, so a fresh cycle does not
	// wait for the scheduler's next run.
	if c, err := storage.GetCycle(ctx, s.db.R, householdID, week.String()); err == nil {
		for range 8 {
			changed, err := s.advance(ctx, c.ID, now)
			if err != nil || !changed {
				break
			}
		}
	}
	return s.Cycle(ctx, userID, householdID, week.String())
}

// Cycles lists the recent cycles of a household.
func (s *Service) Cycles(ctx context.Context, userID, householdID string) ([]storage.Cycle, error) {
	if _, err := s.membership(ctx, s.db.R, householdID, userID, household.PermRead); err != nil {
		return nil, err
	}
	return storage.ListCycles(ctx, s.db.R, householdID, 12)
}

// Cycle returns one cycle as the caller may see it.
func (s *Service) Cycle(ctx context.Context, userID, householdID, week string) (CycleView, error) {
	if _, err := s.membership(ctx, s.db.R, householdID, userID, household.PermRead); err != nil {
		return CycleView{}, err
	}
	c, err := storage.GetCycle(ctx, s.db.R, householdID, week)
	if err != nil {
		return CycleView{}, err
	}
	return s.cycleView(ctx, s.db.R, c, userID)
}

func (s *Service) cycleView(ctx context.Context, q storage.Querier, c storage.Cycle, userID string) (CycleView, error) {
	v := CycleView{Cycle: c, Decisions: map[string]StoredDecision{}}
	var err error
	if v.Settings, err = decodeSettings(c.Settings); err != nil {
		return v, err
	}
	proposals, err := storage.ListProposals(ctx, q, c.ID)
	if err != nil {
		return v, err
	}
	votes, err := storage.ListVotes(ctx, q, c.ID)
	if err != nil {
		return v, err
	}
	mine := map[string]string{}
	counts := map[string]int{}
	for _, vote := range votes {
		counts[vote.UserID]++
		if vote.UserID == userID {
			mine[vote.ProposalID] = vote.Vote
			if vote.Vote == string(selection.Veto) {
				v.VetosUsed++
			}
		}
	}
	round := 1
	if c.Status == storage.CycleRunoff {
		round = 2
	}
	ballots, err := storage.ListBallots(ctx, q, c.ID, round)
	if err != nil {
		return v, err
	}
	done := map[string]bool{}
	for _, b := range ballots {
		if b.SubmittedAt != nil {
			done[b.UserID] = true
		}
	}
	v.Submitted = done[userID]
	members, err := storage.ListMembers(ctx, q, c.HouseholdID)
	if err != nil {
		return v, err
	}
	for _, m := range members {
		p := Participant{UserID: m.UserID, DisplayName: m.DisplayName, State: ParticipationNotVoting, Votes: counts[m.UserID]}
		switch {
		case done[m.UserID]:
			p.State = ParticipationDone
		case counts[m.UserID] > 0 && round == 1:
			p.State = ParticipationVoting
		}
		v.Participation = append(v.Participation, p)
	}

	// Results only once the vote is closed (runoff, published, attention).
	decided := c.Status == storage.CycleRunoff || c.Status == storage.CyclePublished || c.Status == storage.CycleNeedsAttention
	winners, fillers := map[string]bool{}, map[string]bool{}
	scores := map[string]selection.Score{}
	if decided {
		picks := map[string][]string{}
		if c.Status == storage.CycleRunoff {
			if picks, err = storage.ListRunoffPicks(ctx, q, c.ID); err != nil {
				return v, err
			}
		}
		for _, class := range Classes {
			d, err := s.latestDecision(ctx, q, c.ID, class)
			if errors.Is(err, storage.ErrNotFound) {
				continue
			}
			if err != nil {
				return v, err
			}
			v.Decisions[class] = d
			for _, w := range d.Winners {
				winners[w] = true
			}
			for _, f := range d.Fillers {
				fillers[f] = true
			}
			for _, sc := range d.Scores {
				scores[sc.ID] = sc
			}
			if d.Runoff != nil && c.Status == storage.CycleRunoff {
				var my []string
				for _, p := range picks[userID] {
					if slices.Contains(d.Runoff.Candidates, p) {
						my = append(my, p)
					}
				}
				v.Runoffs = append(v.Runoffs, RunoffView{Class: class, Candidates: d.Runoff.Candidates, Fixed: d.Runoff.Fixed, Pick: d.Runoff.Pick, MyPicks: my})
			}
		}
	}
	for _, p := range proposals {
		pv := ProposalView{Proposal: p, MyVote: mine[p.ID], Winner: winners[p.ID], Filler: fillers[p.ID]}
		if sc, ok := scores[p.ID]; ok {
			pv.Score = &sc
		}
		v.Proposals = append(v.Proposals, pv)
	}
	return v, nil
}

// latestDecision returns the override, the runoff or the first round's
// decision, whichever is the latest.
func (s *Service) latestDecision(ctx context.Context, q storage.Querier, cycleID, class string) (StoredDecision, error) {
	for _, round := range []int{3, 2, 1} {
		d, err := s.loadDecision(ctx, q, cycleID, class, round)
		if !errors.Is(err, storage.ErrNotFound) {
			return d, err
		}
	}
	return StoredDecision{}, storage.ErrNotFound
}

// SetVotes stores the caller's votes (an empty vote removes one). A vote
// is accepted only while the cycle is voting and before its close, in the
// same transaction.
func (s *Service) SetVotes(ctx context.Context, userID, householdID, week string, votes map[string]string) (CycleView, error) {
	var view CycleView
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, userID, household.PermRead); err != nil {
			return err
		}
		c, err := storage.GetCycle(ctx, tx, householdID, week)
		if err != nil {
			return err
		}
		if c.Status != storage.CycleVoting || !now.Before(c.VotingClosesAt) {
			return ErrVotingClosed
		}
		settings, err := decodeSettings(c.Settings)
		if err != nil {
			return err
		}
		proposals, err := storage.ListProposals(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		active := map[string]bool{}
		for _, p := range proposals {
			active[p.ID] = p.RemovedAt == nil
		}
		for id, vote := range votes {
			if ok, known := active[id]; !known || !ok {
				return invalid("/votes/"+id, "not a proposal of this vote")
			}
			if vote != "" && !selection.Vote(vote).Valid() {
				return invalid("/votes/"+id, "must be love, like, neutral, dislike or veto")
			}
			if err := storage.SetVote(ctx, tx, c.ID, userID, id, vote, now); err != nil {
				return err
			}
		}
		all, err := storage.ListVotes(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		vetos := 0
		for _, v := range all {
			if v.UserID == userID && v.Vote == string(selection.Veto) && active[v.ProposalID] {
				vetos++
			}
		}
		if vetos > settings.VetoBudget {
			return invalid("/votes", fmt.Sprintf("at most %d vetoes per vote", settings.VetoBudget))
		}
		if err := s.replenish(ctx, tx, c, settings, now); err != nil {
			return err
		}
		if err := storage.TouchBallot(ctx, tx, c.ID, userID, 1, nil, now); err != nil {
			return err
		}
		view, err = s.cycleView(ctx, tx, c, userID)
		return err
	})
	return view, err
}

// SetSubmitted marks the caller as done (or not) in the current round. When
// everyone is done the round closes early (E8).
func (s *Service) SetSubmitted(ctx context.Context, userID, householdID, week string, done bool) (CycleView, error) {
	var view CycleView
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, userID, household.PermRead); err != nil {
			return err
		}
		c, err := storage.GetCycle(ctx, tx, householdID, week)
		if err != nil {
			return err
		}
		round := 1
		switch {
		case c.Status == storage.CycleVoting && now.Before(c.VotingClosesAt):
		case c.Status == storage.CycleRunoff && c.RunoffClosesAt != nil && now.Before(*c.RunoffClosesAt):
			round = 2
		default:
			return ErrVotingClosed
		}
		if err := storage.TouchBallot(ctx, tx, c.ID, userID, round, &done, now); err != nil {
			return err
		}
		view, err = s.cycleView(ctx, tx, c, userID)
		return err
	})
	if err == nil && done {
		s.Wake()
	}
	return view, err
}

// SetRunoffPicks stores the caller's picks for the runoff of a class.
func (s *Service) SetRunoffPicks(ctx context.Context, userID, householdID, week, class string, picks []string) (CycleView, error) {
	var view CycleView
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, userID, household.PermRead); err != nil {
			return err
		}
		c, err := storage.GetCycle(ctx, tx, householdID, week)
		if err != nil {
			return err
		}
		if c.Status != storage.CycleRunoff || c.RunoffClosesAt == nil || !now.Before(*c.RunoffClosesAt) {
			return ErrNotInRunoff
		}
		d, err := s.loadDecision(ctx, tx, c.ID, class, 1)
		if err != nil || d.Runoff == nil {
			return invalid("/class", "this class has no runoff")
		}
		slices.Sort(picks)
		picks = slices.Compact(picks)
		if len(picks) > d.Runoff.Pick {
			return invalid("/picks", fmt.Sprintf("pick at most %d", d.Runoff.Pick))
		}
		for _, p := range picks {
			if !slices.Contains(d.Runoff.Candidates, p) {
				return invalid("/picks", "not a runoff candidate")
			}
		}
		// Keep the picks of other classes.
		all, err := storage.ListRunoffPicks(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		keep := slices.DeleteFunc(all[userID], func(p string) bool { return slices.Contains(d.Runoff.Candidates, p) })
		if err := storage.SetRunoffPicks(ctx, tx, c.ID, userID, append(keep, picks...), now); err != nil {
			return err
		}
		if err := storage.TouchBallot(ctx, tx, c.ID, userID, 2, nil, now); err != nil {
			return err
		}
		view, err = s.cycleView(ctx, tx, c, userID)
		return err
	})
	return view, err
}
