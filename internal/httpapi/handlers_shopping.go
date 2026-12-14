// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"fmt"
	"github.com/RealNerDoe/GoMnom/internal/estimate"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func toAPIShoppingItem(it storage.ShoppingItem) (ShoppingItem, error) {
	c := service.DecodeComputed(it.Computed)
	m := map[string]any{
		"id": it.ID, "week": it.Week, "key": it.Key, "name": it.Name, "category": it.Category, "manual": it.Manual,
		"toTaste": c.ToTaste, "review": c.Review, "optional": c.Optional, "restock": c.Restock,
		"packages": nonNil(c.Packages), "sources": nonNil(c.Sources),
		"checked": it.Checked, "conflict": it.Conflict, "obsolete": it.Obsolete, "stocked": it.Stocked != "", "version": it.Version,
		"store": it.Store, "productNote": it.ProductNote,
	}
	set := func(k, v string) {
		if v != "" {
			m[k] = v
		}
	}
	set("ingredientId", it.IngredientID)
	set("unit", it.Unit)
	set("amount", it.Amount)
	set("need", c.Need)
	set("stock", c.Stock)
	set("toBuy", c.ToBuy)
	set("buy", c.Buy)
	set("checkedBy", it.CheckedBy)
	if c.CostMinor != nil {
		m["costMinor"] = *c.CostMinor
	}
	if pb := c.PriceBasis; pb != nil {
		kind := pb.Kind
		if kind == "" {
			kind = estimate.PriceCurrent // computed before ADR 0018
		}
		m["priceBasis"] = map[string]any{"minor": pb.Minor, "amount": pb.Amount, "unit": pb.Unit, "observedOn": pb.ObservedOn, "kind": kind}
	}
	if it.CheckedAt != nil {
		m["checkedAt"] = *it.CheckedAt
	}
	return convertJSON[ShoppingItem](m)
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func toAPIShoppingList(v service.ShoppingView) (ShoppingList, error) {
	items := make([]ShoppingItem, 0, len(v.Items))
	for _, it := range v.Items {
		a, err := toAPIShoppingItem(it)
		if err != nil {
			return ShoppingList{}, err
		}
		items = append(items, a)
	}
	return ShoppingList{Week: v.List.Week, Version: v.List.Version, PlanVersion: v.List.PlanVersion, Currency: v.Currency,
		TotalMinor: v.Summary.TotalMinor, KnownMinor: v.Summary.KnownMinor, Unpriced: v.Summary.Unpriced, Items: items}, nil
}

func (s *apiServer) GetShoppingList(ctx context.Context, req GetShoppingListRequestObject) (GetShoppingListResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.deps.Service.ShoppingList(ctx, a, req.HouseholdId, req.Week)
	if err != nil {
		return nil, err
	}
	out, err := toAPIShoppingList(v)
	if err != nil {
		return nil, err
	}
	etag := ETag(v.List.Version)
	return GetShoppingList200JSONResponse{Body: out, Headers: GetShoppingList200ResponseHeaders{ETag: &etag}}, nil
}

func (s *apiServer) GetShoppingText(ctx context.Context, req GetShoppingTextRequestObject) (GetShoppingTextResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	lang := "de"
	if req.Params.Lang != nil {
		lang = string(*req.Params.Lang)
	}
	text, err := s.deps.Service.ShoppingText(ctx, a, req.HouseholdId, req.Week, lang)
	if err != nil {
		return nil, err
	}
	return GetShoppingText200TextResponse(text), nil
}

func (s *apiServer) AddShoppingItem(ctx context.Context, req AddShoppingItemRequestObject) (AddShoppingItemResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	amount, category := "", ""
	if req.Body.Amount != nil {
		amount = *req.Body.Amount
	}
	if req.Body.Category != nil {
		category = string(*req.Body.Category)
	}
	it, err := s.deps.Service.AddManualItem(ctx, p.User.ID, req.HouseholdId, req.Week, req.Body.Name, amount, category)
	if err != nil {
		return nil, err
	}
	out, err := toAPIShoppingItem(it)
	if err != nil {
		return nil, err
	}
	return AddShoppingItem201JSONResponse(out), nil
}

func (s *apiServer) ChangeShoppingItem(ctx context.Context, req ChangeShoppingItemRequestObject) (ChangeShoppingItemResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	ch := service.ItemChange{Checked: req.Body.Checked, Name: req.Body.Name, Amount: req.Body.Amount, Store: req.Body.Store,
		ProductNote: req.Body.ProductNote}
	if req.Body.Acknowledge != nil {
		ch.Acknowledge = *req.Body.Acknowledge
	}
	it, err := s.deps.Service.ChangeItem(ctx, p.User.ID, req.HouseholdId, req.ItemId, precondition(ctx), ch)
	if err != nil {
		return nil, err
	}
	out, err := toAPIShoppingItem(it)
	if err != nil {
		return nil, err
	}
	etag := ETag(it.Version)
	return ChangeShoppingItem200JSONResponse{Body: out, Headers: ChangeShoppingItem200ResponseHeaders{ETag: &etag}}, nil
}

func (s *apiServer) DeleteShoppingItem(ctx context.Context, req DeleteShoppingItemRequestObject) (DeleteShoppingItemResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.DeleteItem(ctx, p.User.ID, req.HouseholdId, req.ItemId); err != nil {
		return nil, err
	}
	return DeleteShoppingItem204Response{}, nil
}

func (s *apiServer) ApplyShoppingOps(ctx context.Context, req ApplyShoppingOpsRequestObject) (ApplyShoppingOpsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	ops := make([]service.Op, 0, len(req.Body.Ops))
	for _, o := range req.Body.Ops {
		op := service.Op{ID: o.Id, Kind: string(o.Kind)}
		if o.ItemId != nil {
			op.ItemID = *o.ItemId
		}
		if o.Version != nil {
			op.Version = *o.Version
		}
		if o.Name != nil {
			op.Name = *o.Name
		}
		if o.Amount != nil {
			op.Amount = *o.Amount
		}
		ops = append(ops, op)
	}
	res, err := s.deps.Service.ApplyOps(ctx, p.User.ID, req.HouseholdId, req.Week, ops)
	if err != nil {
		return nil, err
	}
	out := ShoppingOpResults{Results: make([]ShoppingOpResult, 0, len(res))}
	for _, r := range res {
		a := ShoppingOpResult{Id: r.ID, Status: ShoppingOpResultStatus(r.Status)}
		if r.Error != "" {
			a.Error = &r.Error
		}
		if r.Item != nil {
			it, err := toAPIShoppingItem(*r.Item)
			if err != nil {
				return nil, err
			}
			a.Item = &it
		}
		out.Results = append(out.Results, a)
	}
	return ApplyShoppingOps200JSONResponse(out), nil
}

func toAPIPantryItem(p storage.PantryItem) PantryItem {
	out := PantryItem{IngredientId: p.IngredientID, Unit: PantryUnit(p.Unit), Amount: p.Amount.RatString(), Version: p.Version, UpdatedAt: p.UpdatedAt}
	if p.MinAmount != nil {
		m := p.MinAmount.RatString()
		out.MinAmount = &m
	}
	return out
}

func (s *apiServer) ListPantry(ctx context.Context, req ListPantryRequestObject) (ListPantryResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	items, err := s.deps.Service.Pantry(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	out := PantryList{Items: make([]PantryItem, 0, len(items))}
	for _, it := range items {
		out.Items = append(out.Items, toAPIPantryItem(it))
	}
	return ListPantry200JSONResponse(out), nil
}

func (s *apiServer) SetPantryItem(ctx context.Context, req SetPantryItemRequestObject) (SetPantryItemResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	minAmount := ""
	if req.Body.MinAmount != nil {
		minAmount = *req.Body.MinAmount
	}
	it, err := s.deps.Service.SetPantry(ctx, p.User.ID, req.HouseholdId, req.IngredientId, string(req.Unit), req.Body.Amount, minAmount)
	if err != nil {
		return nil, err
	}
	return SetPantryItem200JSONResponse(toAPIPantryItem(it)), nil
}

func (s *apiServer) DeletePantryItem(ctx context.Context, req DeletePantryItemRequestObject) (DeletePantryItemResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.DeletePantry(ctx, p.User.ID, req.HouseholdId, req.IngredientId, string(req.Unit)); err != nil {
		return nil, err
	}
	return DeletePantryItem204Response{}, nil
}

func (s *apiServer) MarkCooked(ctx context.Context, req MarkCookedRequestObject) (MarkCookedResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	slot, err := strconv.Atoi(req.Slot)
	if err != nil {
		slot = -1 // membership is checked first; then "no cooking in this slot"
	}
	if err := s.deps.Service.MarkCooked(ctx, p.User.ID, req.HouseholdId, req.Week, slot); err != nil {
		return nil, err
	}
	return MarkCooked204Response{}, nil
}

// keepAlive is how often an idle event stream sends a comment, below
// common proxy idle timeouts.
var keepAlive = 25 * time.Second

// eventStream writes server-sent events until the client goes away or,
// checked at every keep-alive, the caller lost access (removed from the
// household, signed out, account disabled).
type eventStream struct {
	ctx     context.Context
	events  <-chan service.Event
	cancel  func()
	allowed func() bool
}

func (e eventStream) VisitStreamEventsResponse(w http.ResponseWriter) error {
	defer e.cancel()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx: do not buffer
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	write := func(s string) error {
		if _, err := w.Write([]byte(s)); err != nil {
			return err
		}
		return rc.Flush()
	}
	if err := write("retry: 3000\n: connected\n\n"); err != nil {
		return nil
	}
	tick := time.NewTicker(keepAlive)
	defer tick.Stop()
	for {
		select {
		case <-e.ctx.Done():
			return nil
		case <-tick.C:
			if e.allowed != nil && !e.allowed() {
				return nil
			}
			if err := write(": keep-alive\n\n"); err != nil {
				return nil
			}
		case ev, ok := <-e.events:
			if !ok {
				return nil
			}
			data := fmt.Sprintf(`{"week":%q,"version":%d}`, ev.Week, ev.Version)
			if err := write("event: " + ev.Kind + "\ndata: " + strings.ReplaceAll(data, "\n", "") + "\n\n"); err != nil {
				return nil
			}
		}
	}
}

func (s *apiServer) StreamEvents(ctx context.Context, req StreamEventsRequestObject) (StreamEventsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	ch, cancel, err := s.deps.Service.Subscribe(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	userID, hh, sessionID := p.User.ID, req.HouseholdId, p.Session.ID
	allowed := func() bool { return s.deps.Service.StillSubscribed(ctx, userID, hh, sessionID) }
	return eventStream{ctx: ctx, events: ch, cancel: cancel, allowed: allowed}, nil
}

func (s *apiServer) AssignShoppingStores(ctx context.Context, req AssignShoppingStoresRequestObject) (AssignShoppingStoresResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	in := make([]service.StoreAssignment, 0, len(req.Body.Items))
	for _, it := range req.Body.Items {
		as := service.StoreAssignment{ItemID: it.ItemId, Store: it.Store}
		if it.ProductNote != nil {
			as.ProductNote = *it.ProductNote
		}
		in = append(in, as)
	}
	res, err := s.deps.Service.AssignStores(ctx, a, req.HouseholdId, req.Week, in)
	if err != nil {
		return nil, err
	}
	return AssignShoppingStores200JSONResponse{Updated: res.Updated, Skipped: res.Skipped, Unknown: res.Unknown}, nil
}
