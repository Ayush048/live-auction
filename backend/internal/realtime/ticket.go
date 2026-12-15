package realtime

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	// Long enough to open a socket, short enough that a ticket leaked in a log or a
	// referrer header is useless by the time anyone reads it.
	ticketTTL = 30 * time.Second

	ticketBytes = 32
)

// Ticket identifies the user who requested it.
type ticketEntry struct {
	userID    uuid.UUID
	name      string
	expiresAt time.Time
}

// Tickets hands out short-lived, single-use credentials for the WebSocket upgrade.
//
// The browser WebSocket constructor cannot set headers, so a bearer token cannot be
// sent on the upgrade. Putting the access token in the query string instead would leak
// a long-lived credential into access logs; a ticket that dies in 30 seconds and works
// once does not.
type Tickets struct {
	mu      sync.Mutex
	entries map[string]ticketEntry
}

// NewTickets builds an empty ticket store.
func NewTickets() *Tickets {
	return &Tickets{entries: make(map[string]ticketEntry)}
}

// Issue mints a ticket for a user.
func (t *Tickets) Issue(userID uuid.UUID, name string) (string, time.Time, error) {
	raw := make([]byte, ticketBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, fmt.Errorf("generate ticket: %w", err)
	}
	ticket := base64.RawURLEncoding.EncodeToString(raw)
	expiresAt := time.Now().Add(ticketTTL)

	t.mu.Lock()
	defer t.mu.Unlock()
	t.sweepLocked()
	t.entries[ticket] = ticketEntry{userID: userID, name: name, expiresAt: expiresAt}

	return ticket, expiresAt, nil
}

// Redeem consumes a ticket. A ticket works exactly once; presenting it again fails,
// which is what stops a captured URL from being replayed.
func (t *Tickets) Redeem(ticket string) (uuid.UUID, string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	entry, ok := t.entries[ticket]
	if !ok {
		return uuid.Nil, "", false
	}
	delete(t.entries, ticket)

	if time.Now().After(entry.expiresAt) {
		return uuid.Nil, "", false
	}
	return entry.userID, entry.name, true
}

// sweepLocked drops expired tickets so the map cannot grow without bound. Called on
// issue rather than from a timer, since issuing is the only thing that adds to it.
func (t *Tickets) sweepLocked() {
	now := time.Now()
	for ticket, entry := range t.entries {
		if now.After(entry.expiresAt) {
			delete(t.entries, ticket)
		}
	}
}

// Pending reports how many unredeemed tickets are outstanding, for tests.
func (t *Tickets) Pending() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.entries)
}
