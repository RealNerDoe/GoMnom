// SPDX-License-Identifier: MPL-2.0

package mcpagent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"time"
)

var isoWeek = regexp.MustCompile(`^[0-9]{4}-W[0-9]{2}$`)

// weekOf turns the week or date argument into an ISO week ("2026-W51");
// without either it is the current week.
func weekOf(a args, now time.Time) (string, error) {
	switch {
	case a.Week != "":
		if !isoWeek.MatchString(a.Week) {
			return "", errors.New("week must look like 2026-W51")
		}
		return a.Week, nil
	case a.Date != "":
		d, err := time.Parse(time.DateOnly, a.Date)
		if err != nil {
			return "", errors.New("date must be YYYY-MM-DD")
		}
		now = d
	}
	y, w := now.ISOWeek()
	return fmt.Sprintf("%04d-W%02d", y, w), nil
}

// planTool answers get_mealplan, get_shopping_list and assign_stores.
func (s *Server) planTool(ctx context.Context, name string, a args) (string, error) {
	week, err := weekOf(a, time.Now())
	if err != nil {
		return "", err
	}
	hh, err := s.household(ctx)
	if err != nil {
		return "", err
	}
	if name == "assign_stores" {
		out, _, err := s.api(ctx, http.MethodPost, hh+"/shopping/"+url.PathEscape(week)+"/stores", map[string]any{"items": a.Items})
		return out, err
	}
	path := hh + "/plans/" + url.PathEscape(week)
	if name == "get_shopping_list" {
		path = hh + "/shopping/" + url.PathEscape(week)
	}
	out, status, err := s.api(ctx, http.MethodGet, path, nil)
	if status == http.StatusNotFound {
		return fmt.Sprintf("No meal plan for %s yet: the week is not decided or was skipped.", week), nil
	}
	return out, err
}
