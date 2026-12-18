// Package metrics exposes the handful of numbers worth watching in production.
//
// These are package-level by necessity: Prometheus collectors are process-global, and
// threading a registry through every call site would add plumbing without adding
// insight. Everything here is safe for concurrent use.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const namespace = "auction"

var (
	// WSConnections is how many WebSocket clients are attached right now. A gauge that
	// only climbs is the signature of a connection leak.
	WSConnections = promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "ws_connections",
		Help:      "WebSocket connections currently open.",
	})

	// SSEConnections is the same for Server-Sent Event streams.
	SSEConnections = promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "sse_connections",
		Help:      "Server-Sent Event streams currently open.",
	})

	// BidsTotal counts bid attempts by what happened to them. A sudden shift from
	// accepted to too_low usually means a client is racing itself.
	BidsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "bids_total",
		Help:      "Bid attempts by outcome.",
	}, []string{"result"})

	// BidTxDuration measures the locked section of the bid transaction. Rising values
	// mean contention on popular auctions.
	BidTxDuration = promauto.NewHistogram(prometheus.HistogramOpts{
		Namespace: namespace,
		Name:      "bid_tx_duration_seconds",
		Help:      "Time spent inside the bid transaction, including the row lock.",
		Buckets:   []float64{.001, .0025, .005, .01, .025, .05, .1, .25, .5, 1},
	})

	// BroadcastLatency measures commit to client write: the number a user actually
	// feels when somebody else bids.
	BroadcastLatency = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: namespace,
		Name:      "broadcast_latency_seconds",
		Help:      "Time from publishing an event to writing it to a client.",
		Buckets:   []float64{.0005, .001, .0025, .005, .01, .025, .05, .1, .25, .5},
	}, []string{"transport"})

	// DroppedClientsTotal counts connections closed for failing to keep up. Non-zero
	// is normal under load; climbing steadily is not.
	DroppedClientsTotal = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "dropped_clients_total",
		Help:      "Clients disconnected because they could not keep up.",
	})

	// DroppedEventsTotal counts events skipped for a subscriber whose buffer was full.
	DroppedEventsTotal = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "dropped_events_total",
		Help:      "Events not delivered because a subscriber's buffer was full.",
	})

	// AuctionsClosedTotal counts lifecycle transitions by outcome.
	AuctionsClosedTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "auctions_closed_total",
		Help:      "Auctions closed by outcome.",
	}, []string{"outcome"})

	// AuctionsStartedTotal counts scheduled auctions going live.
	AuctionsStartedTotal = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "auctions_started_total",
		Help:      "Scheduled auctions moved to live.",
	})

	// HTTPRequests counts requests by route template and status, so that a 500 spike
	// is attributable without reading logs.
	HTTPRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: namespace,
		Name:      "http_requests_total",
		Help:      "HTTP requests by route and status class.",
	}, []string{"route", "status"})

	// HTTPDuration measures request latency by route.
	HTTPDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: namespace,
		Name:      "http_request_duration_seconds",
		Help:      "HTTP request duration by route.",
		Buckets:   prometheus.DefBuckets,
	}, []string{"route"})
)
