// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"encoding/json"

	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func toAPICycle(v service.CycleView) (Cycle, error) {
	c := v.Cycle
	out := map[string]any{
		"week": c.Week, "status": c.Status, "generationAt": c.GenerationAt, "votingOpensAt": c.VotingOpensAt,
		"votingClosesAt": c.VotingClosesAt, "finalizationAt": c.FinalizationAt, "closedEarly": c.ClosedEarly,
		"slots":      map[string]int{"single": v.Settings.SlotsOf("single"), "batch": v.Settings.SlotsOf("batch")},
		"vetoBudget": v.Settings.VetoBudget, "vetosUsed": v.VetosUsed, "submitted": v.Submitted,
	}
	if c.RunoffClosesAt != nil {
		out["runoffClosesAt"] = *c.RunoffClosesAt
	}
	if c.Attention != "" {
		out["attention"] = c.Attention
	}
	if c.Fallback != "" {
		out["fallback"] = c.Fallback
	}
	proposals := make([]map[string]any, 0, len(v.Proposals))
	for _, p := range v.Proposals {
		m := map[string]any{
			"id": p.ID, "class": p.Class, "recipeId": p.RecipeID, "recipeVersion": p.RecipeVersion, "title": p.Title,
			"source": p.Source, "marked": p.Marked, "removed": p.RemovedAt != nil, "winner": p.Winner, "filler": p.Filler,
		}
		if p.RemovedReason != "" {
			m["removedReason"] = p.RemovedReason
		}
		if p.MyVote != "" {
			m["myVote"] = p.MyVote
		}
		var ex service.Explanation
		if p.Explanation != nil && json.Unmarshal(p.Explanation, &ex) == nil && ex.Bucket != "" {
			m["explanation"] = map[string]any{"bucket": ex.Bucket, "satisfaction": ex.Terms.Satisfaction, "fairness": ex.Terms.Fairness,
				"repeat": ex.Terms.Repeat, "recency": ex.Terms.Recency, "score": ex.Terms.Score, "ratings": ex.Terms.Ratings}
			if ex.Terms.Nutrition != nil {
				m["explanation"].(map[string]any)["nutrition"] = *ex.Terms.Nutrition
			}
		}
		if p.Score != nil {
			m["score"] = map[string]any{"sum": p.Score.Sum, "min": p.Score.Min, "loves": p.Score.Loves, "dislikes": p.Score.Dislikes,
				"votes": p.Score.Votes, "missing": p.Score.Missing, "vetoed": p.Score.Vetoed}
		}
		proposals = append(proposals, m)
	}
	out["proposals"] = proposals
	participation := make([]map[string]any, 0, len(v.Participation))
	for _, p := range v.Participation {
		participation = append(participation, map[string]any{"userId": p.UserID, "displayName": p.DisplayName, "state": p.State, "votes": p.Votes})
	}
	out["participation"] = participation
	decisions := map[string]any{}
	for class, d := range v.Decisions {
		m := map[string]any{"round": d.Round, "stage": d.Stage, "winners": nonNilStrings(d.Winners), "incomplete": d.Incomplete}
		if d.Fallback != "" {
			m["fallback"] = d.Fallback
		}
		if len(d.Drawn) > 0 {
			m["drawn"] = d.Drawn
		}
		decisions[class] = m
	}
	out["decisions"] = decisions
	runoffs := make([]map[string]any, 0, len(v.Runoffs))
	for _, r := range v.Runoffs {
		runoffs = append(runoffs, map[string]any{"class": r.Class, "candidates": r.Candidates, "fixed": nonNilStrings(r.Fixed),
			"pick": r.Pick, "myPicks": nonNilStrings(r.MyPicks)})
	}
	out["runoffs"] = runoffs
	return convertJSON[Cycle](out)
}

func (s *apiServer) ListCycles(ctx context.Context, req ListCyclesRequestObject) (ListCyclesResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	cycles, err := s.deps.Service.Cycles(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(cycles))
	for _, c := range cycles {
		items = append(items, cycleSummary(c))
	}
	out, err := convertJSON[CycleSummaryList](map[string]any{"items": items})
	if err != nil {
		return nil, err
	}
	return ListCycles200JSONResponse(out), nil
}

func cycleSummary(c storage.Cycle) map[string]any {
	return map[string]any{"week": c.Week, "status": c.Status, "votingOpensAt": c.VotingOpensAt, "votingClosesAt": c.VotingClosesAt, "finalizationAt": c.FinalizationAt}
}

func (s *apiServer) GetCurrentCycle(ctx context.Context, req GetCurrentCycleRequestObject) (GetCurrentCycleResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.deps.Service.CurrentCycle(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	out, err := toAPICycle(v)
	if err != nil {
		return nil, err
	}
	return GetCurrentCycle200JSONResponse(out), nil
}

func (s *apiServer) GetCycle(ctx context.Context, req GetCycleRequestObject) (GetCycleResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.deps.Service.Cycle(ctx, p.User.ID, req.HouseholdId, req.Week)
	if err != nil {
		return nil, err
	}
	out, err := toAPICycle(v)
	if err != nil {
		return nil, err
	}
	return GetCycle200JSONResponse(out), nil
}

func (s *apiServer) SetVotes(ctx context.Context, req SetVotesRequestObject) (SetVotesResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	votes := make(map[string]string, len(req.Body.Votes))
	for k, v := range req.Body.Votes {
		votes[k] = string(v)
	}
	v, err := s.deps.Service.SetVotes(ctx, p.User.ID, req.HouseholdId, req.Week, votes)
	if err != nil {
		return nil, err
	}
	out, err := toAPICycle(v)
	if err != nil {
		return nil, err
	}
	return SetVotes200JSONResponse(out), nil
}

func (s *apiServer) SetSubmitted(ctx context.Context, req SetSubmittedRequestObject) (SetSubmittedResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.deps.Service.SetSubmitted(ctx, p.User.ID, req.HouseholdId, req.Week, req.Body.Done)
	if err != nil {
		return nil, err
	}
	out, err := toAPICycle(v)
	if err != nil {
		return nil, err
	}
	return SetSubmitted200JSONResponse(out), nil
}

func (s *apiServer) SetRunoffPicks(ctx context.Context, req SetRunoffPicksRequestObject) (SetRunoffPicksResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.deps.Service.SetRunoffPicks(ctx, p.User.ID, req.HouseholdId, req.Week, string(req.Class), req.Body.Picks)
	if err != nil {
		return nil, err
	}
	out, err := toAPICycle(v)
	if err != nil {
		return nil, err
	}
	return SetRunoffPicks200JSONResponse(out), nil
}

// cycleAction runs an admin action and renders the resulting cycle.
func (s *apiServer) cycleAction(ctx context.Context, fn func(userID string) (service.CycleView, error)) (Cycle, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return Cycle{}, err
	}
	v, err := fn(p.User.ID)
	if err != nil {
		return Cycle{}, err
	}
	return toAPICycle(v)
}

func (s *apiServer) SkipWeek(ctx context.Context, req SkipWeekRequestObject) (SkipWeekResponseObject, error) {
	out, err := s.cycleAction(ctx, func(u string) (service.CycleView, error) {
		return s.deps.Service.SkipWeek(ctx, u, req.HouseholdId, req.Week)
	})
	if err != nil {
		return nil, err
	}
	return SkipWeek200JSONResponse(out), nil
}

func (s *apiServer) CancelVote(ctx context.Context, req CancelVoteRequestObject) (CancelVoteResponseObject, error) {
	out, err := s.cycleAction(ctx, func(u string) (service.CycleView, error) {
		return s.deps.Service.CancelVote(ctx, u, req.HouseholdId, req.Week)
	})
	if err != nil {
		return nil, err
	}
	return CancelVote200JSONResponse(out), nil
}

func (s *apiServer) RetryCycle(ctx context.Context, req RetryCycleRequestObject) (RetryCycleResponseObject, error) {
	out, err := s.cycleAction(ctx, func(u string) (service.CycleView, error) {
		return s.deps.Service.RetryCycle(ctx, u, req.HouseholdId, req.Week)
	})
	if err != nil {
		return nil, err
	}
	return RetryCycle200JSONResponse(out), nil
}

func (s *apiServer) AddProposal(ctx context.Context, req AddProposalRequestObject) (AddProposalResponseObject, error) {
	out, err := s.cycleAction(ctx, func(u string) (service.CycleView, error) {
		return s.deps.Service.AddProposal(ctx, u, req.HouseholdId, req.Week, string(req.Body.Class), req.Body.RecipeId)
	})
	if err != nil {
		return nil, err
	}
	return AddProposal200JSONResponse(out), nil
}

func (s *apiServer) RemoveProposal(ctx context.Context, req RemoveProposalRequestObject) (RemoveProposalResponseObject, error) {
	reason := ""
	if req.Body.Reason != nil {
		reason = *req.Body.Reason
	}
	out, err := s.cycleAction(ctx, func(u string) (service.CycleView, error) {
		return s.deps.Service.RemoveProposal(ctx, u, req.HouseholdId, req.Week, req.ProposalId, reason)
	})
	if err != nil {
		return nil, err
	}
	return RemoveProposal200JSONResponse(out), nil
}

func (s *apiServer) OverrideWinners(ctx context.Context, req OverrideWinnersRequestObject) (OverrideWinnersResponseObject, error) {
	winners := map[string][]string{"single": req.Body.Winners.Single, "batch": req.Body.Winners.Batch}
	out, err := s.cycleAction(ctx, func(u string) (service.CycleView, error) {
		return s.deps.Service.OverrideWinners(ctx, u, req.HouseholdId, req.Week, winners, req.Body.Reason)
	})
	if err != nil {
		return nil, err
	}
	return OverrideWinners200JSONResponse(out), nil
}
