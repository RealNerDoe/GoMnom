// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/RealNerDoe/GoMnom/internal/ai"
	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func rawObject(raw json.RawMessage) (map[string]any, error) {
	m := map[string]any{}
	if len(raw) == 0 {
		return m, nil
	}
	return m, json.Unmarshal(raw, &m)
}

func toAgentJob(j storage.AIJob, token string) (AgentJob, error) {
	input, err := rawObject(j.Input)
	if err != nil {
		return AgentJob{}, err
	}
	out := AgentJob{Id: j.ID, Kind: JobKind(j.Kind), SchemaVersion: j.SchemaVersion, Status: JobStatus(j.Status), Attempts: j.Attempts,
		MaxAttempts: j.MaxAttempts, DeadlineAt: j.DeadlineAt, LeaseExpiresAt: j.LeaseExpiresAt, Input: input}
	if token != "" {
		out.LeaseToken = &token
	}
	return out, nil
}

func toJobState(j storage.AIJob) AgentJobState {
	out := AgentJobState{Id: j.ID, Status: JobStatus(j.Status), Attempts: j.Attempts, MaxAttempts: j.MaxAttempts, LeaseExpiresAt: j.LeaseExpiresAt}
	if j.Error != "" {
		out.Error = &j.Error
	}
	return out
}

// jobContext tells the PWA what a job refers to, without the catalog.
func jobContext(j storage.AIJob) map[string]any {
	in, err := rawObject(j.Input)
	if err != nil {
		return nil
	}
	ctx := map[string]any{}
	for _, k := range []string{"week", "planVersion", "recipeId", "version", "title", "want"} {
		if v, ok := in[k]; ok {
			ctx[k] = v
		}
	}
	if lines, ok := in["lines"].([]any); ok {
		names := make([]any, 0, len(lines))
		for _, l := range lines {
			if m, ok := l.(map[string]any); ok {
				names = append(names, map[string]any{"index": m["index"], "name": m["name"]})
			}
		}
		ctx["lines"] = names
	}
	return ctx
}

func toAPIAIJob(j storage.AIJob) (AIJob, error) {
	out := AIJob{Id: j.ID, Kind: JobKind(j.Kind), Status: JobStatus(j.Status), Subject: j.Subject, Attempts: j.Attempts,
		MaxAttempts: j.MaxAttempts, DeadlineAt: j.DeadlineAt, CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt, CompletedAt: j.CompletedAt}
	if j.Error != "" {
		out.Error = &j.Error
	}
	if j.ProducedBy != "" {
		out.ProducedBy = &j.ProducedBy
	}
	if j.Resolution != "" {
		r := AIJobResolution(j.Resolution)
		out.Resolution = &r
	}
	if j.Result != nil {
		res, err := rawObject(j.Result)
		if err != nil {
			return out, err
		}
		out.Result = &res
	}
	if c := jobContext(j); len(c) > 0 {
		out.Context = &c
	}
	return out, nil
}

func toAPIAIStatus(st service.AIStatus) AIStatus {
	out := AIStatus{Mode: AIMode(st.Mode), Enabled: st.Settings.Enabled, BudgetCents: st.Settings.BudgetCents,
		RecipesPerCycle: st.Settings.RecipesPerCycle, ProviderReady: st.ProviderReady, MonthStart: st.MonthStart,
		Calls: st.Usage.Calls, InputTokens: st.Usage.InputTokens, OutputTokens: st.Usage.OutputTokens,
		SpentMicrocents: st.Usage.CostMicrocents, Agents: make([]AIAgent, 0, len(st.Agents)), OpenJobs: st.OpenJobs, Version: st.Settings.Version}
	if st.Provider != "" {
		out.Provider, out.Model = &st.Provider, &st.Model
	}
	for _, a := range st.Agents {
		out.Agents = append(out.Agents, AIAgent{Id: a.ID, Name: a.Name, LastUsedAt: a.LastUsedAt})
	}
	return out
}

// ---- agent ---------------------------------------------------------------

func (s *apiServer) ClaimAgentJob(ctx context.Context, req ClaimAgentJobRequestObject) (ClaimAgentJobResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	var kinds []string
	if req.Body != nil && req.Body.Kinds != nil {
		for _, k := range *req.Body.Kinds {
			kinds = append(kinds, string(k))
		}
	}
	c, err := s.deps.Service.ClaimJob(ctx, a, kinds)
	if errors.Is(err, service.ErrNotFound) {
		return ClaimAgentJob204Response{}, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := toAgentJob(c.Job, c.LeaseToken)
	if err != nil {
		return nil, err
	}
	return ClaimAgentJob200JSONResponse(out), nil
}

func (s *apiServer) GetAgentJob(ctx context.Context, req GetAgentJobRequestObject) (GetAgentJobResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	j, err := s.deps.Service.AgentJob(ctx, a, req.JobId)
	if err != nil {
		return nil, err
	}
	out, err := toAgentJob(j, "")
	if err != nil {
		return nil, err
	}
	return GetAgentJob200JSONResponse(out), nil
}

func (s *apiServer) HeartbeatAgentJob(ctx context.Context, req HeartbeatAgentJobRequestObject) (HeartbeatAgentJobResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	j, err := s.deps.Service.HeartbeatJob(ctx, a, req.JobId, req.Body.LeaseToken)
	if err != nil {
		return nil, err
	}
	return HeartbeatAgentJob200JSONResponse(toJobState(j)), nil
}

func (s *apiServer) CompleteAgentJob(ctx context.Context, req CompleteAgentJobRequestObject) (CompleteAgentJobResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(req.Body.Result)
	if err != nil {
		return nil, err
	}
	j, err := s.deps.Service.CompleteJob(ctx, a, req.JobId, req.Body.LeaseToken, raw)
	if err != nil {
		return nil, err
	}
	return CompleteAgentJob200JSONResponse(toJobState(j)), nil
}

func (s *apiServer) FailAgentJob(ctx context.Context, req FailAgentJobRequestObject) (FailAgentJobResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	j, err := s.deps.Service.FailJob(ctx, a, req.JobId, req.Body.LeaseToken, req.Body.Reason)
	if err != nil {
		return nil, err
	}
	return FailAgentJob200JSONResponse(toJobState(j)), nil
}

func (s *apiServer) GetAgentJobSchema(ctx context.Context, req GetAgentJobSchemaRequestObject) (GetAgentJobSchemaResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.CheckAgent(ctx, a); err != nil {
		return nil, err
	}
	raw, ok := ai.Schema(string(req.Kind))
	if !ok {
		return nil, service.ErrNotFound
	}
	m, err := rawObject(raw)
	if err != nil {
		return nil, err
	}
	return GetAgentJobSchema200ApplicationSchemaPlusJSONResponse(m), nil
}

// ---- household -----------------------------------------------------------

func (s *apiServer) GetAIStatus(ctx context.Context, req GetAIStatusRequestObject) (GetAIStatusResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	st, err := s.deps.Service.AIStatus(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	etag := ETag(st.Settings.Version)
	return GetAIStatus200JSONResponse{Body: toAPIAIStatus(st), Headers: GetAIStatus200ResponseHeaders{ETag: &etag}}, nil
}

func (s *apiServer) SetAISettings(ctx context.Context, req SetAISettingsRequestObject) (SetAISettingsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	in := service.AISettingsInput{Enabled: req.Body.Enabled, BudgetCents: req.Body.BudgetCents, RecipesPerCycle: req.Body.RecipesPerCycle}
	st, err := s.deps.Service.SetAISettings(ctx, p.User.ID, req.HouseholdId, precondition(ctx), in)
	if err != nil {
		return nil, err
	}
	etag := ETag(st.Settings.Version)
	return SetAISettings200JSONResponse{Body: toAPIAIStatus(st), Headers: SetAISettings200ResponseHeaders{ETag: &etag}}, nil
}

func (s *apiServer) ListAIJobs(ctx context.Context, req ListAIJobsRequestObject) (ListAIJobsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	var f storage.AIJobQuery
	if req.Params.Kind != nil {
		f.Kind = string(*req.Params.Kind)
	}
	if req.Params.Subject != nil {
		f.Subject = *req.Params.Subject
	}
	if req.Params.Limit != nil {
		f.Limit = *req.Params.Limit
	}
	jobs, err := s.deps.Service.AIJobs(ctx, p.User.ID, req.HouseholdId, f)
	if err != nil {
		return nil, err
	}
	out := AIJobList{Items: make([]AIJob, 0, len(jobs))}
	for _, j := range jobs {
		a, err := toAPIAIJob(j)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, a)
	}
	return ListAIJobs200JSONResponse(out), nil
}

func (s *apiServer) ApplyAISuggestion(ctx context.Context, req ApplyAISuggestionRequestObject) (ApplyAISuggestionResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	j, err := s.deps.Service.ApplySuggestion(ctx, p.User.ID, req.HouseholdId, req.JobId)
	if err != nil {
		return nil, err
	}
	out, err := toAPIAIJob(j)
	if err != nil {
		return nil, err
	}
	return ApplyAISuggestion200JSONResponse(out), nil
}

func (s *apiServer) DismissAISuggestion(ctx context.Context, req DismissAISuggestionRequestObject) (DismissAISuggestionResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	j, err := s.deps.Service.DismissSuggestion(ctx, p.User.ID, req.HouseholdId, req.JobId)
	if err != nil {
		return nil, err
	}
	out, err := toAPIAIJob(j)
	if err != nil {
		return nil, err
	}
	return DismissAISuggestion200JSONResponse(out), nil
}
