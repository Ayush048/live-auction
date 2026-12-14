package auction

import "testing"

func TestMinNextBid(t *testing.T) {
	tests := []struct {
		name string
		in   Auction
		want int64
	}{
		{
			name: "no bids yet asks the start price",
			in:   Auction{StartPriceCents: 45_000_00, MinIncrementCents: 1_000_00, CurrentPriceCents: 45_000_00, BidCount: 0},
			want: 45_000_00,
		},
		{
			name: "after a bid the increment applies",
			in:   Auction{StartPriceCents: 45_000_00, MinIncrementCents: 1_000_00, CurrentPriceCents: 45_000_00, BidCount: 1},
			want: 46_000_00,
		},
		{
			name: "increment applies to the current price, not the start price",
			in:   Auction{StartPriceCents: 45_000_00, MinIncrementCents: 1_000_00, CurrentPriceCents: 90_000_00, BidCount: 12},
			want: 91_000_00,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := MinNextBid(tc.in); got != tc.want {
				t.Errorf("MinNextBid() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestStatusTransitions(t *testing.T) {
	tests := []struct {
		from, to Status
		want     bool
	}{
		{StatusDraft, StatusScheduled, true},
		{StatusScheduled, StatusLive, true},
		{StatusLive, StatusEndedSold, true},
		{StatusLive, StatusEndedUnsold, true},
		{StatusLive, StatusCancelled, true},

		// Terminal states never reopen, which is what makes closing idempotent.
		{StatusEndedSold, StatusLive, false},
		{StatusEndedUnsold, StatusLive, false},
		{StatusCancelled, StatusLive, false},
		{StatusEndedSold, StatusEndedUnsold, false},

		// No skipping forward.
		{StatusScheduled, StatusEndedSold, false},
		{StatusDraft, StatusLive, false},
	}
	for _, tc := range tests {
		if got := tc.from.CanTransitionTo(tc.to); got != tc.want {
			t.Errorf("%s -> %s = %v, want %v", tc.from, tc.to, got, tc.want)
		}
	}
}

func TestStatusTerminalAndValid(t *testing.T) {
	for _, s := range []Status{StatusEndedSold, StatusEndedUnsold, StatusCancelled} {
		if !s.Terminal() {
			t.Errorf("%s should be terminal", s)
		}
	}
	for _, s := range []Status{StatusDraft, StatusScheduled, StatusLive} {
		if s.Terminal() {
			t.Errorf("%s should not be terminal", s)
		}
	}
	if Status("nonsense").Valid() {
		t.Error("unknown status reported as valid")
	}
	if !StatusLive.Valid() {
		t.Error("live should be valid")
	}
}
