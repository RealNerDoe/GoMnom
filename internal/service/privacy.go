// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// DataExportVersion versions the account and household exports.
const DataExportVersion = 2

// rowsToMaps runs a query and returns its rows as JSON-ready maps; JSON
// columns (named in jsonCols) are embedded, times stay epoch millis.
func rowsToMaps(ctx context.Context, q storage.Querier, jsonCols map[string]bool, query string, args ...any) ([]map[string]any, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := map[string]any{}
		for i, c := range cols {
			v := vals[i]
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			if str, ok := v.(string); ok && jsonCols[c] && str != "" {
				var j any
				if json.Unmarshal([]byte(str), &j) == nil {
					v = j
				}
			}
			m[c] = v
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

type exportPart struct {
	name  string
	json  map[string]bool
	query string
}

func collect(ctx context.Context, q storage.Querier, parts []exportPart, arg string) (map[string]any, error) {
	out := map[string]any{}
	for _, p := range parts {
		rows, err := rowsToMaps(ctx, q, p.json, p.query, arg)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.name, err)
		}
		out[p.name] = rows
	}
	return out, nil
}

// ExportMe returns everything GoMnom stores about the member (data
// portability). Secrets (password hash, tokens, keys) are left out.
func (s *Service) ExportMe(ctx context.Context, userID string) (map[string]any, error) {
	parts := []exportPart{
		{"account", map[string]bool{"allergens": true, "excluded_ingredients": true}, `SELECT id, email, display_name, locale, allergens,
			excluded_ingredients, created_at, updated_at, email_verified_at FROM users WHERE id = ?`},
		{"memberships", nil, `SELECT m.household_id, h.name AS household, m.role, m.created_at
			FROM memberships m JOIN households h ON h.id = m.household_id WHERE m.user_id = ?`},
		{"sessions", nil, `SELECT created_at, last_seen_at, expires_at, user_agent FROM sessions WHERE user_id = ?`},
		{"passkeys", nil, `SELECT name, created_at, last_used_at FROM webauthn_credentials WHERE user_id = ?`},
		// Whether and since when an authenticator app is set up, never the secret.
		{"authenticatorApp", nil, `SELECT created_at, confirmed_at FROM totp_credentials WHERE user_id = ?`},
		{"oidcIdentities", nil, `SELECT issuer, email, created_at, last_used_at FROM oidc_identities WHERE user_id = ?`},
		{"votes", nil, `SELECT c.household_id, c.week, p.class, json_extract(v.content, '$.title') AS recipe, cv.vote, cv.updated_at
			FROM cycle_votes cv JOIN cycles c ON c.id = cv.cycle_id JOIN cycle_proposals p ON p.id = cv.proposal_id
			LEFT JOIN recipe_versions v ON v.recipe_id = p.recipe_id AND v.number = p.recipe_version WHERE cv.user_id = ?`},
		{"runoffPicks", nil, `SELECT c.household_id, c.week, rp.proposal_id, rp.created_at FROM cycle_runoff_picks rp JOIN cycles c ON c.id = rp.cycle_id
			WHERE rp.user_id = ?`},
		{"ballots", nil, `SELECT c.household_id, c.week, b.round, b.submitted_at FROM cycle_ballots b JOIN cycles c ON c.id = b.cycle_id WHERE b.user_id = ?`},
		{"absences", nil, `SELECT household_id, day, created_at FROM absences WHERE user_id = ?`},
		{"favorites", nil, `SELECT r.household_id, r.title, f.created_at FROM recipe_favorites f JOIN recipes r ON r.id = f.recipe_id WHERE f.user_id = ?`},
		{"ratings", nil, `SELECT household_id, week, slot_index, recipe_id, recipe_version, taste, effort, repeat_wish, comment, skipped, created_at, updated_at
			FROM ratings WHERE user_id = ?`},
		{"preferences", nil, `SELECT household_id, kind, key, value, updated_at FROM member_preferences WHERE user_id = ?`},
		{"notificationSettings", nil, `SELECT email_enabled, quiet_start, quiet_end, updated_at FROM notification_prefs WHERE user_id = ?`},
		{"pushDevices", nil, `SELECT label, created_at, last_success_at FROM push_subscriptions WHERE user_id = ?`},
		{"notifications", nil, `SELECT household_id, channel, event, title, body, status, created_at, sent_at FROM notifications WHERE user_id = ?`},
		{"calendarFeeds", nil, `SELECT household_id, created_at, last_used_at FROM calendar_feeds WHERE user_id = ?`},
		{"connectedApps", map[string]bool{"scopes": true}, `SELECT g.household_id, c.name AS app, g.scopes, g.created_at, g.last_used_at, g.revoked_at
			FROM oauth_grants g JOIN oauth_clients c ON c.id = g.client_id WHERE g.user_id = ?`},
		{"activity", map[string]bool{"details": true}, `SELECT household_id, action, target_type, target_id, details, created_at FROM audit_events WHERE actor_user_id = ?`},
	}
	data, err := collect(ctx, s.db.R, parts, userID)
	if err != nil {
		return nil, err
	}
	if acc, _ := data["account"].([]map[string]any); len(acc) == 0 {
		return nil, ErrNotFound
	}
	data["format"], data["exportedAt"], data["kind"] = DataExportVersion, s.now(), "account"
	return data, nil
}

// ExportHousehold returns the household's shared data (household:export,
// owners and admins; ADR 0011). Members' personal data stays out: no
// e-mail addresses, votes, comments or preferences; ratings only as
// aggregates.
func (s *Service) ExportHousehold(ctx context.Context, userID, hh string) (map[string]any, error) {
	if _, err := s.membership(ctx, s.db.R, hh, userID, household.PermExport); err != nil {
		return nil, err
	}
	js := map[string]bool{"profile": true, "content": true, "settings": true, "plan": true, "summary": true, "computed": true, "decision": true, "target": true}
	parts := []exportPart{
		{"household", js, `SELECT id, name, timezone, profile, created_at, updated_at FROM households WHERE id = ?`},
		{"members", nil, `SELECT u.display_name, m.role, m.created_at FROM memberships m JOIN users u ON u.id = m.user_id WHERE m.household_id = ?`},
		{"ingredients", map[string]bool{"synonyms": true, "packages": true, "allergens": true, "excludes_diets": true},
			`SELECT id, name_de, name_en, synonyms, dimension, category, grams_per_piece, density_g_per_ml, packages, allergens, excludes_diets,
			purchased FROM ingredients WHERE household_id = ?`},
		{"recipes", nil, `SELECT id, title, origin, source_url, shared_by, current_version, in_votes, created_at, updated_at, deleted_at FROM recipes WHERE household_id = ?`},
		// Recipe invitations of this household, never their tokens (ADR 0015).
		{"recipeShares", nil, `SELECT id, recipe_id, recipe_version, include_source, created_at, expires_at, revoked_at, accepted_at, declined_at
			FROM recipe_shares WHERE household_id = ?`},
		{"recipeVersions", js, `SELECT v.recipe_id, v.number, v.content, v.note, v.created_at FROM recipe_versions v JOIN recipes r ON r.id = v.recipe_id
			WHERE r.household_id = ?`},
		{"recurrences", nil, `SELECT rr.recipe_id, rr.every_weeks, rr.created_at, rr.updated_at FROM recipe_recurrences rr
			JOIN recipes r ON r.id = rr.recipe_id WHERE r.household_id = ?`},
		{"prices", nil, `SELECT ingredient_id, amount, unit, price_minor, currency, store, observed_on, source, entered_via, created_at
			FROM ingredient_prices WHERE household_id = ?`},
		{"referencePrices", nil, `SELECT ingredient_id, amount, unit, price_minor, currency, basis, source, source_ref, region, as_of, entered_via,
			updated_at FROM reference_prices WHERE household_id = ?`},
		{"nutrition", nil, `SELECT ingredient_id, kcal, protein_g, fat_g, saturated_fat_g, carbs_g, sugar_g, fiber_g, salt_g, basis, source,
			source_ref, as_of, entered_via, updated_at FROM ingredient_nutrition WHERE household_id = ?`},
		{"cycles", js, `SELECT id, week, status, settings, attention, fallback, created_at FROM cycles WHERE household_id = ?`},
		{"proposals", nil, `SELECT p.cycle_id, p.class, p.recipe_id, p.recipe_version, p.source, p.marked, p.removed_at, p.removed_reason
			FROM cycle_proposals p JOIN cycles c ON c.id = p.cycle_id WHERE c.household_id = ?`},
		{"decisions", js, `SELECT d.cycle_id, d.class, d.round, d.decision, d.created_at FROM selection_decisions d JOIN cycles c ON c.id = d.cycle_id
			WHERE c.household_id = ?`},
		{"plans", js, `SELECT week, version, plan, reason, created_at FROM meal_plans WHERE household_id = ?`},
		{"shoppingLists", js, `SELECT week, plan_version, summary, computed_at FROM shopping_lists WHERE household_id = ?`},
		{"shoppingItems", js, `SELECT week, name, category, unit, computed, manual, amount, checked, conflict, obsolete, store, product_note FROM shopping_items WHERE household_id = ?`},
		{"pantry", nil, `SELECT ingredient_id, unit, amount, min_amount, updated_at FROM pantry_items WHERE household_id = ?`},
		{"ratingSummary", nil, `SELECT recipe_id, count(*) AS ratings, round(avg(taste), 2) AS avg_taste, sum(repeat_wish = 'no') AS repeat_no
			FROM ratings WHERE household_id = ? AND skipped = 0 GROUP BY recipe_id`},
		{"recommendationSettings", js, `SELECT settings, version, updated_at FROM recommendation_settings WHERE household_id = ?`},
		{"nutritionTarget", js, `SELECT target, version, updated_at FROM nutrition_targets WHERE household_id = ?`},
		{"notificationSettings", js, `SELECT settings, version, updated_at FROM notification_settings WHERE household_id = ?`},
		{"aiSettings", nil, `SELECT enabled, budget_cents, recipes_per_cycle, version, updated_at FROM ai_settings WHERE household_id = ?`},
	}
	data, err := collect(ctx, s.db.R, parts, hh)
	if err != nil {
		return nil, err
	}
	data["format"], data["exportedAt"], data["kind"] = DataExportVersion, s.now(), "household"
	return data, nil
}

// DeleteAccount deletes the member's account with everything personal.
// Households where they are the only member are deleted too; a household
// where they are the last owner but others remain needs a new owner
// first. Shared content (recipes, plans) stays with the household; it
// keeps only an opaque author ID.
func (s *Service) DeleteAccount(ctx context.Context, sess storage.Session) error {
	if err := s.RequireRecentAuth(sess); err != nil {
		return err
	}
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		memberships, err := rowsToMaps(ctx, tx, nil, `SELECT m.household_id, m.role,
			(SELECT count(*) FROM memberships o WHERE o.household_id = m.household_id) AS members,
			(SELECT count(*) FROM memberships o WHERE o.household_id = m.household_id AND o.role = 'owner') AS owners
			FROM memberships m WHERE m.user_id = ?`, sess.UserID)
		if err != nil {
			return err
		}
		for _, m := range memberships {
			hh := m["household_id"].(string)
			members, owners := m["members"].(int64), m["owners"].(int64)
			switch {
			case members == 1:
				if err := storage.DeleteHousehold(ctx, tx, hh); err != nil {
					return err
				}
			case isOwner(m["role"].(string)) && owners == 1:
				return ErrLastOwner
			default:
				if err := storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: hh, Action: "member.left", TargetType: "user",
					TargetID: sess.UserID, Details: map[string]any{"reason": "account deleted"}, CreatedAt: now}); err != nil {
					return err
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, sess.UserID); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{Action: "account.deleted", TargetType: "user", TargetID: sess.UserID,
			CreatedAt: now})
	})
}

// exportName is a file name for an export download.
func exportName(kind string, now time.Time) string {
	return fmt.Sprintf("gomnom-%s-%s.json", kind, now.UTC().Format("2006-01-02"))
}

// ExportFileName names an export download.
func (s *Service) ExportFileName(kind string) string { return exportName(kind, s.now()) }
