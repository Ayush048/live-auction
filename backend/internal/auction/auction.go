// Package auction holds the auction domain model and its rules.
//
// This package contains no SQL strings and no HTTP types. Errors are sentinel values
// that the httpapi package maps to status codes; domain code must not know about HTTP.
package auction

import (
	"errors"
	"time"

	"github.com/google/uuid"

	"liveauction/internal/db/gen"
)

// Domain errors. httpapi maps these to status codes.
var (
	ErrNotFound = errors.New("auction not found")
	ErrNotLive  = errors.New("auction is not live")
	ErrEnded    = errors.New("auction has ended")
)

// Status is the auction lifecycle state.
type Status string

const (
	StatusDraft       Status = "draft"
	StatusScheduled   Status = "scheduled"
	StatusLive        Status = "live"
	StatusEndedSold   Status = "ended_sold"
	StatusEndedUnsold Status = "ended_unsold"
	StatusCancelled   Status = "cancelled"
)

// transitions is the legal state machine. Transitions only ever move forward, which is
// what makes "closing an auction twice must not change the result" easy to guarantee.
var transitions = map[Status][]Status{
	StatusDraft:       {StatusScheduled, StatusCancelled},
	StatusScheduled:   {StatusLive, StatusCancelled},
	StatusLive:        {StatusEndedSold, StatusEndedUnsold, StatusCancelled},
	StatusEndedSold:   {},
	StatusEndedUnsold: {},
	StatusCancelled:   {},
}

// Valid reports whether s is a known status.
func (s Status) Valid() bool {
	_, ok := transitions[s]
	return ok
}

// Terminal reports whether no further transition is possible.
func (s Status) Terminal() bool {
	return len(transitions[s]) == 0
}

// CanTransitionTo reports whether s may legally become next.
func (s Status) CanTransitionTo(next Status) bool {
	for _, allowed := range transitions[s] {
		if allowed == next {
			return true
		}
	}
	return false
}

// Auction is the domain view of an auction. SellerName and WinnerName are populated
// only when the auction was loaded through a query that joins the users table.
type Auction struct {
	ID                uuid.UUID
	SellerID          uuid.UUID
	SellerName        string
	Title             string
	Description       string
	ImageURL          *string
	StartPriceCents   int64
	MinIncrementCents int64
	ReservePriceCents *int64
	CurrentPriceCents int64
	CurrentWinnerID   *uuid.UUID
	WinnerName        *string
	BidCount          int32
	StartsAt          time.Time
	EndsAt            time.Time
	Status            Status
	Seq               int64
	Version           int64
	CreatedAt         time.Time
}

// MinNextBid is the smallest amount the next bid may be.
//
// Before the first bid the asking price is the start price itself; afterwards each bid
// must clear the current price by at least the minimum increment.
func MinNextBid(a Auction) int64 {
	if a.BidCount == 0 {
		return a.StartPriceCents
	}
	return a.CurrentPriceCents + a.MinIncrementCents
}

// Ended reports whether the auction's end time has passed as of now.
//
// This is a view of the clock only. An auction is not actually closed until the closer
// (Phase 5) commits the terminal state; nothing may rely on this to decide a winner.
func (a Auction) Ended(now time.Time) bool {
	return !now.Before(a.EndsAt)
}

// FromModel converts a database row into the domain model.
func FromModel(m gen.Auction) Auction {
	return Auction{
		ID:                m.ID,
		SellerID:          m.SellerID,
		Title:             m.Title,
		Description:       m.Description,
		ImageURL:          m.ImageUrl,
		StartPriceCents:   m.StartPriceCents,
		MinIncrementCents: m.MinIncrementCents,
		ReservePriceCents: m.ReservePriceCents,
		CurrentPriceCents: m.CurrentPriceCents,
		CurrentWinnerID:   m.CurrentWinnerID,
		BidCount:          m.BidCount,
		StartsAt:          m.StartsAt,
		EndsAt:            m.EndsAt,
		Status:            Status(m.Status),
		Seq:               m.Seq,
		Version:           m.Version,
		CreatedAt:         m.CreatedAt,
	}
}

// WithNames returns a copy carrying the joined display names.
func (a Auction) WithNames(sellerName string, winnerName *string) Auction {
	a.SellerName = sellerName
	a.WinnerName = winnerName
	return a
}
