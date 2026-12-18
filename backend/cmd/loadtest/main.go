// Command loadtest drives the API hard enough to expose leaks and backpressure bugs.
//
// It exists because the interesting failures in this system are not slow responses but
// unbounded growth: a subscription whose cleanup never runs, a room that is never
// deleted, a goroutine parked forever on a channel. Those only show up when a few
// thousand clients connect and disconnect repeatedly.
//
// Run against a local instance only. Never point it at a deployed free-tier host.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
)

type config struct {
	base      string
	origin    string
	sse       int
	sockets   int
	bidders   int
	bidEvery  time.Duration
	duration  time.Duration
	auctions  int
	reportFor time.Duration
}

type stats struct {
	sseConnected atomic.Int64
	sseEvents    atomic.Int64
	sseErrors    atomic.Int64
	wsConnected  atomic.Int64
	wsEvents     atomic.Int64
	wsErrors     atomic.Int64
	bidsSent     atomic.Int64
	bidsRejected atomic.Int64
	latencyNanos atomic.Int64
	latencyCount atomic.Int64
	latencyWorst atomic.Int64
}

func main() {
	cfg := config{}
	flag.StringVar(&cfg.base, "base", "http://localhost:8081", "API base URL")
	flag.StringVar(&cfg.origin, "origin", "http://localhost:3000", "Origin header for WebSocket upgrades")
	flag.IntVar(&cfg.sse, "sse", 200, "number of SSE subscribers")
	flag.IntVar(&cfg.sockets, "ws", 50, "number of WebSocket subscribers")
	flag.IntVar(&cfg.bidders, "bidders", 5, "number of bidding clients")
	flag.IntVar(&cfg.auctions, "auctions", 5, "number of auctions to create and drive")
	flag.DurationVar(&cfg.bidEvery, "bid-every", 100*time.Millisecond, "interval between bids per bidder")
	flag.DurationVar(&cfg.duration, "duration", 60*time.Second, "how long to run")
	flag.DurationVar(&cfg.reportFor, "report-every", 10*time.Second, "how often to print a sample")
	flag.Parse()

	if err := run(cfg); err != nil {
		log.Fatal(err)
	}
}

func run(cfg config) error {
	ctx, cancel := context.WithTimeout(context.Background(), cfg.duration)
	defer cancel()

	client := &http.Client{Timeout: 10 * time.Second}

	seller, err := register(client, cfg.base, "LoadSeller")
	if err != nil {
		return fmt.Errorf("register seller: %w", err)
	}

	auctions := make([]string, 0, cfg.auctions)
	for range cfg.auctions {
		id, err := createAuction(client, cfg.base, seller)
		if err != nil {
			return fmt.Errorf("create auction: %w", err)
		}
		auctions = append(auctions, id)
	}
	fmt.Printf("created %d auctions\n", len(auctions))

	baseline, err := goroutines(client, cfg.base)
	if err != nil {
		fmt.Printf("warning: pprof unavailable (%v); goroutine tracking disabled\n", err)
	}
	fmt.Printf("baseline goroutines: %d\n\n", baseline)

	s := &stats{}
	var wg sync.WaitGroup

	for i := range cfg.sse {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sseClient(ctx, cfg, s, auctions[i%len(auctions)])
		}(i)
	}

	for i := range cfg.sockets {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			token, err := register(client, cfg.base, fmt.Sprintf("Watcher%d", i))
			if err != nil {
				s.wsErrors.Add(1)
				return
			}
			wsClient(ctx, cfg, s, token, auctions[i%len(auctions)], false)
		}(i)
	}

	for i := range cfg.bidders {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			token, err := register(client, cfg.base, fmt.Sprintf("Bidder%d", i))
			if err != nil {
				s.wsErrors.Add(1)
				return
			}
			wsClient(ctx, cfg, s, token, auctions[i%len(auctions)], true)
		}(i)
	}

	// Sample while the load is running, so growth is visible rather than inferred.
	ticker := time.NewTicker(cfg.reportFor)
	defer ticker.Stop()
	startedAt := time.Now()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				current, _ := goroutines(client, cfg.base)
				fmt.Printf("t+%-5s goroutines=%-6d sse=%-5d ws=%-4d events=%-8d bids=%-6d rejected=%-5d p_avg=%s p_max=%s\n",
					time.Since(startedAt).Round(time.Second),
					current, s.sseConnected.Load(), s.wsConnected.Load(),
					s.sseEvents.Load()+s.wsEvents.Load(), s.bidsSent.Load(), s.bidsRejected.Load(),
					avgLatency(s), time.Duration(s.latencyWorst.Load()).Round(time.Millisecond))
			}
		}
	}()

	wg.Wait()

	// Give the server a moment to notice the disconnections before measuring.
	time.Sleep(3 * time.Second)
	after, _ := goroutines(client, cfg.base)

	fmt.Printf("\n--- results ---\n")
	fmt.Printf("sse subscribers      : %d (errors %d)\n", cfg.sse, s.sseErrors.Load())
	fmt.Printf("ws subscribers       : %d (errors %d)\n", cfg.sockets+cfg.bidders, s.wsErrors.Load())
	fmt.Printf("events received      : sse=%d ws=%d\n", s.sseEvents.Load(), s.wsEvents.Load())
	fmt.Printf("bids sent / rejected : %d / %d\n", s.bidsSent.Load(), s.bidsRejected.Load())
	fmt.Printf("bid->event latency   : avg %s, worst %s\n", avgLatency(s), time.Duration(s.latencyWorst.Load()).Round(time.Millisecond))
	fmt.Printf("goroutines           : baseline %d -> after %d (delta %+d)\n", baseline, after, after-baseline)
	if baseline > 0 && after > baseline+20 {
		fmt.Printf("LEAK SUSPECTED: goroutines did not return to baseline\n")
		os.Exit(1)
	}
	return nil
}

func avgLatency(s *stats) time.Duration {
	count := s.latencyCount.Load()
	if count == 0 {
		return 0
	}
	return time.Duration(s.latencyNanos.Load() / count).Round(time.Millisecond)
}

func sseClient(ctx context.Context, cfg config, s *stats, auctionID string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.base+"/api/auctions/"+auctionID+"/stream", nil)
	if err != nil {
		s.sseErrors.Add(1)
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.sseErrors.Add(1)
		return
	}
	defer resp.Body.Close()

	s.sseConnected.Add(1)
	defer s.sseConnected.Add(-1)

	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			s.sseEvents.Add(int64(bytes.Count(buf[:n], []byte("event:"))))
		}
		if err != nil {
			return
		}
	}
}

func wsClient(ctx context.Context, cfg config, s *stats, token, auctionID string, bidding bool) {
	ticket, err := wsTicket(cfg.base, token)
	if err != nil {
		s.wsErrors.Add(1)
		return
	}

	conn, _, err := websocket.Dial(ctx, cfg.base2ws(cfg.base)+"/ws?ticket="+ticket, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{cfg.origin}},
	})
	if err != nil {
		s.wsErrors.Add(1)
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)

	s.wsConnected.Add(1)
	defer s.wsConnected.Add(-1)

	subscribe, _ := json.Marshal(map[string]any{
		"type": "subscribe", "payload": map[string]any{"auctionId": auctionID, "lastSeq": 0},
	})
	if err := conn.Write(ctx, websocket.MessageText, subscribe); err != nil {
		return
	}

	if bidding {
		go placeBids(ctx, cfg, s, conn, auctionID)
	}

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		s.wsEvents.Add(1)
		recordLatency(s, data)
	}
}

var sentAt sync.Map // idempotency key -> time.Time

var keyPattern = regexp.MustCompile(`"idempotencyKey":"([^"]+)"`)

func recordLatency(s *stats, data []byte) {
	match := keyPattern.FindSubmatch(data)
	if match == nil {
		return
	}
	value, ok := sentAt.LoadAndDelete(string(match[1]))
	if !ok {
		return
	}
	elapsed := time.Since(value.(time.Time))
	s.latencyNanos.Add(int64(elapsed))
	s.latencyCount.Add(1)
	for {
		worst := s.latencyWorst.Load()
		if int64(elapsed) <= worst || s.latencyWorst.CompareAndSwap(worst, int64(elapsed)) {
			break
		}
	}
}

func placeBids(ctx context.Context, cfg config, s *stats, conn *websocket.Conn, auctionID string) {
	ticker := time.NewTicker(cfg.bidEvery)
	defer ticker.Stop()

	amount := int64(100_000)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// Climb fast enough that concurrent bidders mostly succeed rather than
			// all colliding on the same minimum.
			amount += int64(10_000 * (1 + rand.IntN(5)))
			key := uuid.NewString()
			sentAt.Store(key, time.Now())

			message, _ := json.Marshal(map[string]any{
				"type": "place_bid",
				"payload": map[string]any{
					"auctionId": auctionID, "amountCents": amount, "idempotencyKey": key,
				},
			})
			if err := conn.Write(ctx, websocket.MessageText, message); err != nil {
				return
			}
			s.bidsSent.Add(1)
		}
	}
}

func (c config) base2ws(base string) string {
	if len(base) > 5 && base[:5] == "https" {
		return "wss" + base[5:]
	}
	return "ws" + base[4:]
}

func register(client *http.Client, base, name string) (string, error) {
	body, _ := json.Marshal(map[string]string{
		"email":    fmt.Sprintf("load-%s@test.local", uuid.NewString()),
		"password": "a-good-password", "displayName": name,
	})
	resp, err := client.Post(base+"/api/auth/register", "application/json", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var out struct {
		AccessToken string `json:"accessToken"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	return out.AccessToken, nil
}

func createAuction(client *http.Client, base, token string) (string, error) {
	now := time.Now().UTC()
	body, _ := json.Marshal(map[string]any{
		"title": "Load " + uuid.NewString()[:8], "description": "load test",
		"startPriceCents": 100_000, "minIncrementCents": 1_000,
		"startsAt": now.Add(-time.Hour).Format(time.RFC3339),
		// Comfortably beyond the run so anti-sniping never fires.
		"endsAt": now.Add(6 * time.Hour).Format(time.RFC3339),
	})
	req, _ := http.NewRequest(http.MethodPost, base+"/api/auctions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var out struct {
		Auction struct {
			ID string `json:"id"`
		} `json:"auction"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	return out.Auction.ID, nil
}

func wsTicket(base, token string) (string, error) {
	req, _ := http.NewRequest(http.MethodPost, base+"/ws/ticket", nil)
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var out struct {
		Ticket string `json:"ticket"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if out.Ticket == "" {
		return "", fmt.Errorf("no ticket returned")
	}
	return out.Ticket, nil
}

var goroutinePattern = regexp.MustCompile(`goroutine profile: total (\d+)`)

func goroutines(client *http.Client, base string) (int, error) {
	resp, err := client.Get(base + "/debug/pprof/goroutine?debug=1")
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return 0, err
	}
	match := goroutinePattern.FindSubmatch(body)
	if match == nil {
		return 0, fmt.Errorf("pprof not enabled")
	}
	var count int
	_, _ = fmt.Sscanf(string(match[1]), "%d", &count)
	return count, nil
}
