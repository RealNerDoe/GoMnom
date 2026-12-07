// SPDX-License-Identifier: MPL-2.0

package service

import "sync"

// Event tells household members that something changed, e.g. a shopping
// list. Clients reload what the event names.
type Event struct {
	Kind    string `json:"kind"` // shopping
	Week    string `json:"week"`
	Version int64  `json:"version"`
}

// hub fans events out to the subscribers of a household (this process).
type hub struct {
	mu   sync.Mutex
	subs map[string]map[chan Event]struct{}
}

func newHub() *hub { return &hub{subs: map[string]map[chan Event]struct{}{}} }

func (h *hub) subscribe(householdID string) (<-chan Event, func()) {
	ch := make(chan Event, 16)
	h.mu.Lock()
	if h.subs[householdID] == nil {
		h.subs[householdID] = map[chan Event]struct{}{}
	}
	h.subs[householdID][ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs[householdID], ch)
		h.mu.Unlock()
	}
}

// publish never blocks: a slow subscriber misses events and reloads on
// the next one.
func (h *hub) publish(householdID string, e Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[householdID] {
		select {
		case ch <- e:
		default:
		}
	}
}
