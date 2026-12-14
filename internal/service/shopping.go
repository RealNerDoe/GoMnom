// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/cycle"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/planner"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
	"github.com/RealNerDoe/GoMnom/internal/shopping"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Shopping errors.
var ErrNotManual = errors.New("only manual items can be edited or deleted")

// ComputedItem is the JSON of a computed shopping item.
type ComputedItem struct {
	Need       string            `json:"need,omitempty"`
	Stock      string            `json:"stock,omitempty"`
	ToBuy      string            `json:"toBuy,omitempty"`
	Buy        string            `json:"buy,omitempty"`
	Packages   []ComputedPackage `json:"packages,omitempty"`
	CostMinor  *int64            `json:"costCents,omitempty"`
	PriceBasis *ComputedPrice    `json:"priceBasis,omitempty"`
	ToTaste    bool              `json:"toTaste,omitempty"`
	Review     bool              `json:"review,omitempty"`
	Optional   bool              `json:"optional,omitempty"`
	Restock    bool              `json:"restock,omitempty"` // below the pantry minimum
	Sources    []shopping.Source `json:"sources,omitempty"`
}

// ComputedPackage is a package pick in exact text form.
type ComputedPackage struct {
	Unit        quantity.Unit `json:"unit"`
	Content     string        `json:"content"`
	ContentUnit quantity.Unit `json:"contentUnit"`
	Count       int           `json:"count"`
}

// ComputedPrice is the price an item's cost is based on.
type ComputedPrice struct {
	Minor      int64         `json:"cents"` // stored key name kept; smallest currency unit
	Kind       string        `json:"kind,omitempty"`
	Amount     string        `json:"amount"`
	Unit       quantity.Unit `json:"unit"`
	ObservedOn string        `json:"observedOn"`
}

// ShoppingSummary is the JSON of a list header.
type ShoppingSummary struct {
	TotalMinor *int64 `json:"totalCents"`
	KnownMinor int64  `json:"knownCents"`
	Unpriced   int    `json:"unpriced"`
}

// ShoppingView is a list with its items.
type ShoppingView struct {
	List     storage.ShoppingList
	Summary  ShoppingSummary
	Items    []storage.ShoppingItem
	Currency string // the household's currency (ADR 0018)
}

func ratStr(r *big.Rat) string {
	if r == nil {
		return ""
	}
	return r.RatString()
}

func encodeItem(it shopping.Item, restock bool) (json.RawMessage, error) {
	c := ComputedItem{Need: ratStr(it.Need), Stock: ratStr(it.Stock), ToBuy: ratStr(it.ToBuy), Buy: ratStr(it.Buy), CostMinor: it.CostMinor,
		ToTaste: it.ToTaste, Review: it.Review, Optional: it.Optional, Restock: restock, Sources: it.Sources}
	for _, p := range it.Packages {
		c.Packages = append(c.Packages, ComputedPackage{Unit: p.Unit, Content: ratStr(p.Content), ContentUnit: p.ContentUnit, Count: p.Count})
	}
	if it.PriceBasis != nil {
		c.PriceBasis = &ComputedPrice{Minor: it.PriceBasis.Minor, Kind: it.PriceBasis.Kind, Amount: ratStr(it.PriceBasis.Amount), Unit: it.PriceBasis.Unit, ObservedOn: it.PriceBasis.ObservedOn}
	}
	return json.Marshal(c)
}

func DecodeComputed(raw json.RawMessage) ComputedItem {
	var c ComputedItem
	if raw != nil {
		_ = json.Unmarshal(raw, &c)
	}
	return c
}

// pantryMap loads the pantry as amounts per ingredient and unit.
func pantryMap(ctx context.Context, q storage.Querier, hh string) (shopping.Pantry, []storage.PantryItem, error) {
	items, err := storage.ListPantry(ctx, q, hh)
	if err != nil {
		return nil, nil, err
	}
	p := shopping.Pantry{}
	for _, it := range items {
		if p[it.IngredientID] == nil {
			p[it.IngredientID] = map[quantity.Unit]*big.Rat{}
		}
		p[it.IngredientID][quantity.Unit(it.Unit)] = it.Amount
	}
	return p, items, nil
}

// planCookings returns the plan's dishes with their recipe versions scaled
// to the planned servings, split into those still to cook and those
// already cooked (their ingredients are booked out of the pantry already).
func planCookings(ctx context.Context, q storage.Querier, sp StoredPlan, cooked map[int]time.Time) (open, done []shopping.Cooking, err error) {
	for _, c := range sp.Cookings {
		if c.Servings <= 0 {
			continue
		}
		content, err := scaledContent(ctx, q, c.Dish.RecipeID, c.Dish.Version, c.Servings)
		if err != nil {
			return nil, nil, err
		}
		ck := shopping.Cooking{DishID: c.Dish.ID, Title: c.Dish.Title, Content: content}
		if _, ok := cooked[c.Slot.Index]; ok {
			done = append(done, ck)
		} else {
			open = append(open, ck)
		}
	}
	return open, done, nil
}

func scaledContent(ctx context.Context, q storage.Querier, recipeID string, version, servings int) (recipe.Content, error) {
	v, err := storage.GetRecipeVersion(ctx, q, recipeID, version)
	if err != nil {
		return recipe.Content{}, err
	}
	var content recipe.Content
	if err := json.Unmarshal(v.Content, &content); err != nil {
		return content, err
	}
	return content.Scale(servings)
}

// recomputeShopping rebuilds the list of a week from its latest plan. It
// keeps checked state and manual items: an item that was checked and now
// needs more is marked as a conflict, one that is no longer needed stays
// as obsolete instead of vanishing.
func (s *Service) recomputeShopping(ctx context.Context, tx *sql.Tx, hh, week string, now time.Time) error {
	planRow, err := storage.GetMealPlan(ctx, tx, hh, week, 0)
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var sp StoredPlan
	if err := json.Unmarshal(planRow.Plan, &sp); err != nil {
		return err
	}
	cooked, err := storage.CookedSlots(ctx, tx, hh, week)
	if err != nil {
		return err
	}
	cookings, done, err := planCookings(ctx, tx, sp, cooked)
	if err != nil {
		return err
	}
	lookup, err := lookupFor(ctx, tx, hh)
	if err != nil {
		return err
	}
	pantry, pantryItems, err := pantryMap(ctx, tx, hh)
	if err != nil {
		return err
	}
	prices, _, err := s.resolvedPrices(ctx, tx, hh)
	if err != nil {
		return err
	}
	list := shopping.Build(cookings, lookup, pantry, prices)
	// Items of dishes already cooked: they were used, so they neither come
	// back nor go into the pantry as unused.
	used := map[string]bool{}
	for _, it := range shopping.Build(done, lookup, shopping.Pantry{}, nil).Items {
		used[it.Key] = true
	}

	// Wanted items by key, plus restocking below the pantry minimum.
	type wanted struct {
		item     shopping.Item
		computed json.RawMessage
	}
	want := map[string]wanted{}
	var order []string
	for _, it := range list.Items {
		raw, err := encodeItem(it, false)
		if err != nil {
			return err
		}
		want[it.Key] = wanted{it, raw}
		order = append(order, it.Key)
	}
	for _, p := range pantryItems {
		if p.MinAmount == nil || p.Amount.Cmp(p.MinAmount) >= 0 {
			continue
		}
		ing, ok := lookup(p.IngredientID)
		if !ok {
			continue
		}
		missing := new(big.Rat).Sub(p.MinAmount, p.Amount)
		key := "restock:" + p.IngredientID + ":" + p.Unit
		it := shopping.Item{Key: key, IngredientID: p.IngredientID, Name: ing.Name.For("de"), Category: ing.Category, Unit: quantity.Unit(p.Unit),
			Need: missing, Stock: new(big.Rat), ToBuy: missing, Buy: missing}
		raw, err := encodeItem(it, true)
		if err != nil {
			return err
		}
		want[key] = wanted{it, raw}
		order = append(order, key)
	}

	if err := storage.UpsertShoppingList(ctx, tx, hh, week, planRow.Version, mustJSON(ShoppingSummary{TotalMinor: list.TotalMinor, KnownMinor: list.KnownMinor, Unpriced: list.Unpriced}), now); err != nil {
		return err
	}
	existing, err := storage.ListShoppingItems(ctx, tx, hh, week)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, cur := range existing {
		if cur.Manual {
			continue
		}
		w, ok := want[cur.Key]
		seen[cur.Key] = ok
		if !ok && cur.Checked && used[cur.Key] {
			// Bought and cooked: done, nothing left to do on the list.
			continue
		}
		if !ok {
			if !cur.Checked {
				if err := storage.DeleteShoppingItem(ctx, tx, hh, cur.ID); err != nil {
					return err
				}
				continue
			}
			cur.Obsolete = true
			if err := stockObsolete(ctx, tx, &cur, "", now); err != nil {
				return err
			}
		} else {
			cur.Name, cur.Category, cur.Unit, cur.Computed, cur.Obsolete = w.item.Name, w.item.Category, string(w.item.Unit), w.computed, false
			if cur.Checked && w.item.Buy != nil && cur.CheckedBuy != "" {
				if before, ok := new(big.Rat).SetString(cur.CheckedBuy); ok && w.item.Buy.Cmp(before) > 0 {
					cur.Conflict = true
				}
			}
		}
		if err := storage.SaveShoppingItem(ctx, tx, cur, cur.Version, now); err != nil {
			return err
		}
	}
	for _, key := range order {
		if seen[key] {
			continue
		}
		w := want[key]
		if err := storage.InsertShoppingItem(ctx, tx, storage.ShoppingItem{ID: storage.NewID(), HouseholdID: hh, Week: week, Key: key,
			IngredientID: w.item.IngredientID, Name: w.item.Name, Category: w.item.Category, Unit: string(w.item.Unit), Computed: w.computed,
			CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
	}
	l, err := storage.GetShoppingList(ctx, tx, hh, week)
	if err != nil {
		return err
	}
	s.events.publish(hh, Event{Kind: "shopping", Week: week, Version: l.Version})
	return nil
}

// stockObsolete books a checked item that is no longer needed into the
// pantry: it was bought, so it is at home now. It happens once per item;
// Stocked keeps the amount so that unchecking can take it out again.
func stockObsolete(ctx context.Context, tx *sql.Tx, it *storage.ShoppingItem, userID string, now time.Time) error {
	// A restock item is bought for the pantry minimum; once the pantry is
	// filled by hand it turns obsolete, and booking it would count it twice.
	if !it.Checked || it.Stocked != "" || it.IngredientID == "" || !pantryUnit(it.Unit) || strings.HasPrefix(it.Key, "restock:") {
		return nil
	}
	amount, ok := new(big.Rat).SetString(it.CheckedBuy)
	if !ok || amount.Sign() <= 0 {
		return nil
	}
	if err := bookPantry(ctx, tx, it.HouseholdID, it.IngredientID, it.Unit, amount, it.Week, userID, now); err != nil {
		return err
	}
	it.Stocked = amount.RatString()
	return nil
}

// unstock takes what stockObsolete booked out of the pantry again, as far
// as it is still there.
func unstock(ctx context.Context, tx *sql.Tx, it *storage.ShoppingItem, userID string, now time.Time) error {
	amount, ok := new(big.Rat).SetString(it.Stocked)
	it.Stocked = ""
	if !ok || amount.Sign() <= 0 {
		return nil
	}
	return bookPantry(ctx, tx, it.HouseholdID, it.IngredientID, it.Unit, new(big.Rat).Neg(amount), it.Week, userID, now)
}

// bookPantry changes a stock by delta, never below zero, and logs it.
func bookPantry(ctx context.Context, tx *sql.Tx, hh, ingredientID, unit string, delta *big.Rat, ref, userID string, now time.Time) error {
	cur, err := storage.GetPantryItem(ctx, tx, hh, ingredientID, unit)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		if delta.Sign() <= 0 {
			return nil
		}
		cur = storage.PantryItem{HouseholdID: hh, IngredientID: ingredientID, Unit: unit, Amount: new(big.Rat)}
	case err != nil:
		return err
	}
	left := new(big.Rat).Add(cur.Amount, delta)
	if left.Sign() < 0 {
		left.SetInt64(0)
	}
	change := new(big.Rat).Sub(left, cur.Amount)
	if change.Sign() == 0 {
		return nil
	}
	cur.Amount, cur.UpdatedBy = left, userID
	if err := storage.PutPantryItem(ctx, tx, cur, now); err != nil {
		return err
	}
	return storage.LogPantry(ctx, tx, hh, ingredientID, unit, change, "obsolete", ref, userID, now)
}

func pantryUnit(u string) bool { return u == "g" || u == "ml" || u == "piece" }

// recomputeUpcoming rebuilds the lists of this and later weeks, e.g.
// after a pantry or price change.
func (s *Service) recomputeUpcoming(ctx context.Context, tx *sql.Tx, hh string, now time.Time) error {
	_, loc, err := s.loadHousehold(ctx, tx, hh)
	if err != nil {
		return err
	}
	weeks, err := storage.ShoppingWeeks(ctx, tx, hh, cycle.WeekOf(now, loc).String())
	if err != nil {
		return err
	}
	for _, w := range weeks {
		if err := s.recomputeShopping(ctx, tx, hh, w, now); err != nil {
			return err
		}
	}
	return nil
}

// ShoppingList returns the list of a week, computing it on first use.
// Service accounts with shopping:read may read it.
func (s *Service) ShoppingList(ctx context.Context, a Actor, hh, week string) (ShoppingView, error) {
	var v ShoppingView
	if err := s.access(ctx, s.db.R, a, hh, household.PermRead, ScopeShoppingRead); err != nil {
		return v, err
	}
	if _, err := cycle.ParseWeek(week); err != nil {
		return v, invalid("week", "must be an ISO week such as 2026-W53")
	}
	// Computed on first use, and again when marked stale (e.g. by a
	// migration after the computation changed).
	if l, err := storage.GetShoppingList(ctx, s.db.R, hh, week); errors.Is(err, storage.ErrNotFound) || err == nil && l.Stale {
		if err := s.db.WithTx(ctx, func(tx *sql.Tx) error { return s.recomputeShopping(ctx, tx, hh, week, s.now()) }); err != nil {
			return v, err
		}
	} else if err != nil {
		return v, err
	}
	l, err := storage.GetShoppingList(ctx, s.db.R, hh, week)
	if err != nil {
		return v, err
	}
	v.List = l
	_ = json.Unmarshal(l.Summary, &v.Summary)
	profile, _, err := s.pricingContext(ctx, s.db.R, hh)
	if err != nil {
		return v, err
	}
	v.Currency = profile.CurrencyCode()
	v.Items, err = storage.ListShoppingItems(ctx, s.db.R, hh, week)
	return v, err
}

// ItemChange is a change to one item. Checking is last-writer-wins; name
// and amount (manual items) need the item version.
type ItemChange struct {
	Checked     *bool
	Name        *string
	Amount      *string
	Store       *string // where to buy it; "" clears (ADR 0019)
	ProductNote *string
	Acknowledge bool // accept that more is needed than was checked
}

// ChangeItem applies a change. A stale version for name or amount is
// ErrVersionMismatch: it is reported, never silently overwritten.
func (s *Service) ChangeItem(ctx context.Context, userID, hh, itemID string, pre Precondition, ch ItemChange) (storage.ShoppingItem, error) {
	var out storage.ShoppingItem
	now := s.now()
	week := ""
	var version int64
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, hh, userID, household.PermRead); err != nil {
			return err
		}
		it, err := storage.GetShoppingItem(ctx, tx, hh, itemID)
		if err != nil {
			return err
		}
		if ch.Name != nil || ch.Amount != nil {
			if !it.Manual {
				return ErrNotManual
			}
			if err := pre.check(it.Version); err != nil {
				return err
			}
			if ch.Name != nil {
				n := strings.TrimSpace(*ch.Name)
				if l := utf8.RuneCountInString(n); l < 1 || l > 120 {
					return invalid("/name", "must be 1 to 120 characters")
				}
				it.Name = n
			}
			if ch.Amount != nil {
				a := strings.TrimSpace(*ch.Amount)
				if utf8.RuneCountInString(a) > 60 {
					return invalid("/amount", "must be at most 60 characters")
				}
				it.Amount = a
			}
		}
		if ch.Store != nil || ch.ProductNote != nil {
			store, note := it.Store, it.ProductNote
			if ch.Store != nil {
				store = *ch.Store
			}
			if ch.ProductNote != nil {
				note = *ch.ProductNote
			}
			if it.Store, it.ProductNote, err = validStore(store, note, ""); err != nil {
				return err
			}
		}
		if ch.Checked != nil && *ch.Checked != it.Checked {
			it.Checked = *ch.Checked
			if it.Checked {
				it.CheckedBy, it.CheckedAt, it.CheckedBuy = userID, &now, DecodeComputed(it.Computed).Buy
				if it.Obsolete {
					err = stockObsolete(ctx, tx, &it, userID, now)
				}
			} else {
				it.CheckedBy, it.CheckedAt, it.CheckedBuy, it.Conflict = "", nil, "", false
				err = unstock(ctx, tx, &it, userID, now)
			}
			if err != nil {
				return err
			}
		}
		if ch.Acknowledge {
			it.Conflict, it.CheckedBuy = false, DecodeComputed(it.Computed).Buy
		}
		if err := storage.SaveShoppingItem(ctx, tx, it, it.Version, now); err != nil {
			return err
		}
		if version, err = storage.BumpShoppingList(ctx, tx, hh, it.Week, now); err != nil {
			return err
		}
		week = it.Week
		out, err = storage.GetShoppingItem(ctx, tx, hh, itemID)
		return err
	})
	if errors.Is(err, storage.ErrConflict) {
		err = ErrVersionMismatch
	}
	if err == nil {
		s.events.publish(hh, Event{Kind: "shopping", Week: week, Version: version})
	}
	return out, err
}

// AddManualItem adds a free-text item to a week's list.
func (s *Service) AddManualItem(ctx context.Context, userID, hh, week, name, amount, category string) (storage.ShoppingItem, error) {
	var out storage.ShoppingItem
	now := s.now()
	var version int64
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, hh, userID, household.PermRead); err != nil {
			return err
		}
		if _, err := cycle.ParseWeek(week); err != nil {
			return invalid("week", "must be an ISO week such as 2026-W53")
		}
		name, amount = strings.TrimSpace(name), strings.TrimSpace(amount)
		if l := utf8.RuneCountInString(name); l < 1 || l > 120 {
			return invalid("/name", "must be 1 to 120 characters")
		}
		if utf8.RuneCountInString(amount) > 60 {
			return invalid("/amount", "must be at most 60 characters")
		}
		if category == "" {
			category = "other"
		}
		if !slices.Contains(catalog.Categories, category) {
			return invalid("/category", "unknown category")
		}
		if _, err := storage.GetShoppingList(ctx, tx, hh, week); errors.Is(err, storage.ErrNotFound) {
			if err := storage.UpsertShoppingList(ctx, tx, hh, week, 0, mustJSON(ShoppingSummary{}), now); err != nil {
				return err
			}
		}
		id := storage.NewID()
		out = storage.ShoppingItem{ID: id, HouseholdID: hh, Week: week, Key: "manual:" + id, Name: name, Category: category, Manual: true,
			Amount: amount, Version: 1, CreatedAt: now, UpdatedAt: now}
		if err := storage.InsertShoppingItem(ctx, tx, out); err != nil {
			return err
		}
		var err error
		version, err = storage.BumpShoppingList(ctx, tx, hh, week, now)
		return err
	})
	if err == nil {
		s.events.publish(hh, Event{Kind: "shopping", Week: week, Version: version})
	}
	return out, err
}

// DeleteItem removes a manual item or an obsolete computed one.
func (s *Service) DeleteItem(ctx context.Context, userID, hh, itemID string) error {
	now := s.now()
	var week string
	var version int64
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, hh, userID, household.PermRead); err != nil {
			return err
		}
		it, err := storage.GetShoppingItem(ctx, tx, hh, itemID)
		if err != nil {
			return err
		}
		if !it.Manual && !it.Obsolete {
			return ErrNotManual
		}
		if err := storage.DeleteShoppingItem(ctx, tx, hh, itemID); err != nil {
			return err
		}
		week = it.Week
		version, err = storage.BumpShoppingList(ctx, tx, hh, week, now)
		return err
	})
	if err == nil {
		s.events.publish(hh, Event{Kind: "shopping", Week: week, Version: version})
	}
	return err
}

// Op is one offline change to apply.
type Op struct {
	ID      string // client's operation ID, echoed back
	Kind    string // check, uncheck, set_amount, add, delete
	ItemID  string
	Version int64  // the item version the client saw (set_amount)
	Name    string // add
	Amount  string // add, set_amount
}

// OpResult reports what happened to an operation.
type OpResult struct {
	ID     string
	Status string // applied, conflict, gone, invalid
	Item   *storage.ShoppingItem
	Error  string
}

// ApplyOps applies offline operations in order (5.6): checking is
// last-writer-wins, amount changes on stale versions come back as
// conflicts with the current item, deleted items as gone.
func (s *Service) ApplyOps(ctx context.Context, userID, hh, week string, ops []Op) ([]OpResult, error) {
	if _, err := s.membership(ctx, s.db.R, hh, userID, household.PermRead); err != nil {
		return nil, err
	}
	if len(ops) > 200 {
		return nil, invalid("/ops", "at most 200 operations")
	}
	out := make([]OpResult, 0, len(ops))
	for _, op := range ops {
		res := OpResult{ID: op.ID, Status: "applied"}
		var it storage.ShoppingItem
		var err error
		switch op.Kind {
		case "check", "uncheck":
			checked := op.Kind == "check"
			it, err = s.ChangeItem(ctx, userID, hh, op.ItemID, Precondition{Any: true}, ItemChange{Checked: &checked})
		case "set_amount":
			it, err = s.ChangeItem(ctx, userID, hh, op.ItemID, Precondition{Version: op.Version}, ItemChange{Amount: &op.Amount})
		case "add":
			it, err = s.AddManualItem(ctx, userID, hh, week, op.Name, op.Amount, "")
		case "delete":
			err = s.DeleteItem(ctx, userID, hh, op.ItemID)
		default:
			err = invalid("/ops", fmt.Sprintf("unknown operation %q", op.Kind))
		}
		var verr *ValidationError
		switch {
		case err == nil:
			if it.ID != "" {
				res.Item = &it
			}
		case errors.Is(err, ErrVersionMismatch):
			res.Status = "conflict"
			if cur, e := storage.GetShoppingItem(ctx, s.db.R, hh, op.ItemID); e == nil {
				res.Item = &cur
			}
		case errors.Is(err, storage.ErrNotFound):
			res.Status = "gone"
		case errors.As(err, &verr), errors.Is(err, ErrNotManual):
			res.Status, res.Error = "invalid", err.Error()
		default:
			return out, err
		}
		out = append(out, res)
	}
	return out, nil
}

// Subscribe returns live events of a household for a member.
func (s *Service) Subscribe(ctx context.Context, userID, hh string) (<-chan Event, func(), error) {
	if _, err := s.membership(ctx, s.db.R, hh, userID, household.PermRead); err != nil {
		return nil, nil, err
	}
	ch, cancel := s.events.subscribe(hh)
	return ch, cancel, nil
}

// StillSubscribed reports whether a live stream may stay open: the user
// is still an enabled member and, for a browser session, the session
// still exists and has not reached its absolute expiry.
func (s *Service) StillSubscribed(ctx context.Context, userID, hh, sessionID string) bool {
	if _, err := s.membership(ctx, s.db.R, hh, userID, household.PermRead); err != nil {
		return false
	}
	q := `SELECT count(*) FROM users WHERE id = ? AND disabled_at IS NULL`
	args := []any{userID}
	if sessionID != "" {
		q = `SELECT count(*) FROM sessions s JOIN users u ON u.id = s.user_id
			WHERE s.id = ? AND s.user_id = ? AND u.disabled_at IS NULL AND s.absolute_expires_at > ?`
		args = []any{sessionID, userID, s.now().UnixMilli()}
	}
	var n int
	if err := s.db.R.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
		return false
	}
	return n == 1
}

// ---- pantry ---------------------------------------------------------------

// Pantry returns the household's stock.
func (s *Service) Pantry(ctx context.Context, userID, hh string) ([]storage.PantryItem, error) {
	if _, err := s.membership(ctx, s.db.R, hh, userID, household.PermRead); err != nil {
		return nil, err
	}
	return storage.ListPantry(ctx, s.db.R, hh)
}

// SetPantry corrects the stock of an ingredient (logged); the lists of
// this and later weeks follow.
func (s *Service) SetPantry(ctx context.Context, userID, hh, ingredientID, unit, amount, minAmount string) (storage.PantryItem, error) {
	var out storage.PantryItem
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, hh, userID, household.PermRead); err != nil {
			return err
		}
		if _, err := storage.GetIngredient(ctx, tx, hh, ingredientID); err != nil {
			return err
		}
		if unit != "g" && unit != "ml" && unit != "piece" {
			return invalid("/unit", "must be g, ml or piece")
		}
		a, err := quantity.ParseAmount(amount)
		if amount == "0" {
			a, err = new(big.Rat), nil
		}
		if err != nil {
			return invalid("/amount", "must be a number such as 500 or 1.5")
		}
		var m *big.Rat
		if strings.TrimSpace(minAmount) != "" {
			if m, err = quantity.ParseAmount(minAmount); err != nil {
				return invalid("/minAmount", "must be a number such as 500 or 1.5")
			}
		}
		before := new(big.Rat)
		if cur, err := storage.GetPantryItem(ctx, tx, hh, ingredientID, unit); err == nil {
			before = cur.Amount
		} else if !errors.Is(err, storage.ErrNotFound) {
			return err
		}
		if err := storage.PutPantryItem(ctx, tx, storage.PantryItem{HouseholdID: hh, IngredientID: ingredientID, Unit: unit, Amount: a, MinAmount: m, UpdatedBy: userID}, now); err != nil {
			return err
		}
		if err := storage.LogPantry(ctx, tx, hh, ingredientID, unit, new(big.Rat).Sub(a, before), "manual", "", userID, now); err != nil {
			return err
		}
		if err := s.recomputeUpcoming(ctx, tx, hh, now); err != nil {
			return err
		}
		out, err = storage.GetPantryItem(ctx, tx, hh, ingredientID, unit)
		return err
	})
	return out, err
}

// DeletePantry removes a stock entry.
func (s *Service) DeletePantry(ctx context.Context, userID, hh, ingredientID, unit string) error {
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, hh, userID, household.PermRead); err != nil {
			return err
		}
		cur, err := storage.GetPantryItem(ctx, tx, hh, ingredientID, unit)
		if err != nil {
			return err
		}
		if err := storage.DeletePantryItem(ctx, tx, hh, ingredientID, unit); err != nil {
			return err
		}
		if err := storage.LogPantry(ctx, tx, hh, ingredientID, unit, new(big.Rat).Neg(cur.Amount), "manual", "", userID, now); err != nil {
			return err
		}
		return s.recomputeUpcoming(ctx, tx, hh, now)
	})
}

// MarkCooked records that a cooking of the plan happened and books what
// it used out of the pantry (never below zero). It counts once.
func (s *Service) MarkCooked(ctx context.Context, userID, hh, week string, slot int) error {
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, hh, userID, household.PermRead); err != nil {
			return err
		}
		planRow, err := storage.GetMealPlan(ctx, tx, hh, week, 0)
		if err != nil {
			return err
		}
		var sp StoredPlan
		if err := json.Unmarshal(planRow.Plan, &sp); err != nil {
			return err
		}
		idx := slices.IndexFunc(sp.Cookings, func(c planner.Cooking) bool { return c.Slot.Index == slot })
		if idx < 0 {
			return invalid("slot", "no cooking in this slot")
		}
		ck := sp.Cookings[idx]
		if err := storage.MarkCooked(ctx, tx, hh, week, slot, userID, now); err != nil {
			if errors.Is(err, storage.ErrConflict) {
				return ErrConflict
			}
			return err
		}
		day := ck.Slot.Day
		if err := s.requestRating(ctx, tx, hh, week, ck, sp.Dates[day], sp.Absent[day], now); err != nil {
			return err
		}
		if ck.Servings <= 0 {
			return nil
		}
		content, err := scaledContent(ctx, tx, ck.Dish.RecipeID, ck.Dish.Version, ck.Servings)
		if err != nil {
			return err
		}
		lookup, err := lookupFor(ctx, tx, hh)
		if err != nil {
			return err
		}
		ref := fmt.Sprintf("%s/%d", week, slot)
		for _, l := range content.Ingredients {
			ing, ok := lookup(l.IngredientID)
			a, err := quantity.UnmarshalAmount(l.Amount)
			if !ok || err != nil || a == nil {
				continue
			}
			for _, unit := range []string{"g", "ml", "piece"} {
				cur, err := storage.GetPantryItem(ctx, tx, hh, ing.ID, unit)
				if errors.Is(err, storage.ErrNotFound) {
					continue
				}
				if err != nil {
					return err
				}
				used, ok := shopping.Convert(quantity.Quantity{Amount: a, Unit: l.Unit}, quantity.Unit(unit), ing)
				if !ok {
					continue
				}
				left := new(big.Rat).Sub(cur.Amount, used)
				if left.Sign() < 0 {
					left.SetInt64(0)
				}
				delta := new(big.Rat).Sub(left, cur.Amount)
				cur.Amount, cur.UpdatedBy = left, userID
				if err := storage.PutPantryItem(ctx, tx, cur, now); err != nil {
					return err
				}
				if err := storage.LogPantry(ctx, tx, hh, ing.ID, unit, delta, "cooked", ref, userID, now); err != nil {
					return err
				}
				break
			}
		}
		return s.recomputeUpcoming(ctx, tx, hh, now)
	})
}

var sectionNames = map[string]map[string]string{
	"de": {"produce": "Obst & Gemüse", "bakery": "Backwaren", "chilled": "Kühlregal", "frozen": "Tiefkühl", "dry": "Trockenware",
		"canned": "Konserven", "spices": "Gewürze", "other": "Sonstiges", "review": "Zu prüfen", "restock": "Vorrat auffüllen", "nostore": "Ohne Markt"},
	"en": {"produce": "Produce", "bakery": "Bakery", "chilled": "Chilled", "frozen": "Frozen", "dry": "Dry goods",
		"canned": "Canned", "spices": "Spices", "other": "Other", "review": "To check", "restock": "Restock", "nostore": "No store"},
}

var unitNames = map[string]map[quantity.Unit]string{
	"de": {quantity.Piece: "Stück", quantity.Can: "Dose", quantity.Pack: "Packung", quantity.Bunch: "Bund"},
	"en": {quantity.Piece: "pc", quantity.Can: "can", quantity.Pack: "pack", quantity.Bunch: "bunch"},
}

// formatBuy renders a shopping amount: grams and milliliters rounded up
// to whole units (kg and l from 1000 on), the rest exact.
func formatBuy(a *big.Rat, u quantity.Unit, lang string) string {
	if a == nil {
		return ""
	}
	switch u {
	case quantity.Gram, quantity.Milliliter:
		n := new(big.Int).Quo(new(big.Int).Add(a.Num(), new(big.Int).Sub(a.Denom(), big.NewInt(1))), a.Denom())
		if n.Cmp(big.NewInt(1000)) >= 0 {
			larger := map[quantity.Unit]string{quantity.Gram: "kg", quantity.Milliliter: "l"}[u]
			s := quantity.FormatAmount(new(big.Rat).SetFrac(n, big.NewInt(1000)))
			if lang == "de" {
				s = strings.ReplaceAll(s, ".", ",")
			}
			return s + " " + larger
		}
		return n.String() + " " + string(u)
	}
	s := quantity.FormatAmount(a)
	if lang == "de" {
		s = strings.ReplaceAll(s, ".", ",")
	}
	if name, ok := unitNames[lang][u]; ok {
		return s + " " + name
	}
	return s + " " + string(u)
}

// ShoppingText renders what is still to buy as plain text for copying:
// grouped by section in walking order, checked and obsolete items left
// out, items to check last.
func (s *Service) ShoppingText(ctx context.Context, a Actor, hh, week, lang string) (string, error) {
	v, err := s.ShoppingList(ctx, a, hh, week)
	if err != nil {
		return "", err
	}
	if _, ok := sectionNames[lang]; !ok {
		lang = "en"
	}
	names := sectionNames[lang]
	lookup, err := lookupFor(ctx, s.db.R, hh)
	if err != nil {
		return "", err
	}
	// As soon as one open item has a store, the text is grouped by store
	// (ADR 0019), in walking order within each store.
	byStore := slices.ContainsFunc(v.Items, func(it storage.ShoppingItem) bool { return !it.Checked && !it.Obsolete && it.Store != "" })
	groups := map[string][]string{}
	inStore := map[string]map[string][]string{} // store key → section → lines
	for _, it := range v.Items {
		if it.Checked || it.Obsolete {
			continue
		}
		c := DecodeComputed(it.Computed)
		section := it.Category
		name := it.Name
		if ing, ok := lookup(it.IngredientID); ok && it.IngredientID != "" {
			name = ing.Name.For(lang)
		}
		line := "- " + name
		switch {
		case it.Manual:
			if it.Amount != "" {
				line += ": " + it.Amount
			}
		case c.Review:
			section = "review"
		case c.ToTaste:
			if c.ToBuy == "0" {
				continue // at home
			}
		default:
			buy, _ := new(big.Rat).SetString(c.Buy)
			if buy == nil || buy.Sign() == 0 {
				continue
			}
			if len(c.Packages) > 0 {
				var parts []string
				for _, p := range c.Packages {
					content, _ := new(big.Rat).SetString(p.Content)
					parts = append(parts, fmt.Sprintf("%d × %s", p.Count, formatBuy(content, p.ContentUnit, lang)))
				}
				line += ": " + strings.Join(parts, " + ")
			} else {
				line += ": " + formatBuy(buy, quantity.Unit(it.Unit), lang)
			}
			if c.Restock {
				section = "restock"
			}
		}
		if byStore && section != "review" {
			if it.ProductNote != "" {
				line += " (" + it.ProductNote + ")"
			}
			key := "store:" + it.Store
			if inStore[key] == nil {
				inStore[key] = map[string][]string{}
			}
			inStore[key][section] = append(inStore[key][section], line)
			continue
		}
		groups[section] = append(groups[section], line)
	}
	if byStore {
		// Per store the sections in walking order, indented below it.
		var stores []string
		for k := range inStore {
			if st := strings.TrimPrefix(k, "store:"); st != "" {
				stores = append(stores, st)
			}
		}
		slices.Sort(stores)
		var b strings.Builder
		for _, key := range append(withPrefix("store:", stores), "store:") {
			if len(inStore[key]) == 0 {
				continue
			}
			title := strings.TrimPrefix(key, "store:")
			if title == "" {
				title = names["nostore"]
			}
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(title + "\n")
			for _, section := range append(slices.Clone(catalog.Categories), "restock") {
				if lines := inStore[key][section]; len(lines) > 0 {
					b.WriteString("  " + names[section] + "\n  " + strings.Join(lines, "\n  ") + "\n")
				}
			}
		}
		if lines := groups["review"]; len(lines) > 0 {
			b.WriteString("\n" + names["review"] + "\n" + strings.Join(lines, "\n") + "\n")
		}
		return b.String(), nil
	}
	var b strings.Builder
	for _, section := range append(slices.Clone(catalog.Categories), "restock", "review") {
		lines := groups[section]
		if len(lines) == 0 {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(names[section] + "\n" + strings.Join(lines, "\n") + "\n")
	}
	return b.String(), nil
}

// Limits of where-to-buy data (ADR 0019).
const (
	maxBuyAtLen       = 40
	maxProductNoteLen = 120
	MaxStoreItems     = 500 // assignments per call
)

func validStore(store, note, field string) (string, string, error) {
	store, note = strings.TrimSpace(store), strings.TrimSpace(note)
	if utf8.RuneCountInString(store) > maxBuyAtLen || strings.ContainsAny(store, "\n\r\t") {
		return "", "", invalid(field+"/store", fmt.Sprintf("must be a single line of at most %d characters", maxBuyAtLen))
	}
	if utf8.RuneCountInString(note) > maxProductNoteLen || strings.ContainsAny(note, "\n\r\t") {
		return "", "", invalid(field+"/productNote", fmt.Sprintf("must be a single line of at most %d characters", maxProductNoteLen))
	}
	return store, note, nil
}

// StoreAssignment says where to buy one item.
type StoreAssignment struct {
	ItemID      string
	Store       string
	ProductNote string
}

// StoreResult reports which items changed. Checked items are already
// bought and stay as they are.
type StoreResult struct {
	Updated, Skipped, Unknown []string
}

// AssignStores sets store and product note of items of a week's list in
// one go (ADR 0019). It may be called again at any time and overwrites;
// checked items are skipped. Members and tokens with shopping:write.
func (s *Service) AssignStores(ctx context.Context, a Actor, hh, week string, in []StoreAssignment) (StoreResult, error) {
	out := StoreResult{Updated: []string{}, Skipped: []string{}, Unknown: []string{}}
	now := s.now()
	var version int64
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		// The tenant check comes first: a foreign household is 404 whatever
		// the input.
		if err := s.access(ctx, tx, a, hh, household.PermRead, ScopeShoppingWrite); err != nil {
			return err
		}
		if _, err := cycle.ParseWeek(week); err != nil {
			return invalid("week", "must be an ISO week such as 2026-W53")
		}
		if len(in) == 0 || len(in) > MaxStoreItems {
			return invalid("/items", fmt.Sprintf("give 1 to %d items", MaxStoreItems))
		}
		for i, as := range in {
			store, note, err := validStore(as.Store, as.ProductNote, fmt.Sprintf("/items/%d", i))
			if err != nil {
				return err
			}
			it, err := storage.GetShoppingItem(ctx, tx, hh, as.ItemID)
			if errors.Is(err, storage.ErrNotFound) || (err == nil && it.Week != week) {
				out.Unknown = append(out.Unknown, as.ItemID)
				continue
			}
			if err != nil {
				return err
			}
			if it.Checked {
				out.Skipped = append(out.Skipped, as.ItemID)
				continue
			}
			if it.Store == store && it.ProductNote == note {
				out.Updated = append(out.Updated, as.ItemID)
				continue
			}
			it.Store, it.ProductNote = store, note
			if err := storage.SaveShoppingItem(ctx, tx, it, it.Version, now); err != nil {
				return err
			}
			out.Updated = append(out.Updated, as.ItemID)
		}
		var err error
		if version, err = storage.BumpShoppingList(ctx, tx, hh, week, now); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, a.audit(storage.AuditEvent{HouseholdID: hh, Action: "shopping.stores_assigned",
			TargetType: "shopping_list", TargetID: week, Details: map[string]any{"updated": len(out.Updated), "skipped": len(out.Skipped)},
			CreatedAt: now}))
	})
	if err == nil {
		s.events.publish(hh, Event{Kind: "shopping", Week: week, Version: version})
	}
	return out, err
}

func withPrefix(prefix string, in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = prefix + s
	}
	return out
}
