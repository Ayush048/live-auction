// Command seed populates the database with development data.
//
// It is idempotent: every row has a fixed id, so running it twice updates rather than
// duplicates. Re-running also refreshes auction schedules, which is the easy way to get
// live auctions again after the seeded ones have expired.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/google/uuid"

	"liveauction/internal/config"
	"liveauction/internal/db"
	"liveauction/internal/db/gen"
)

type seedUser struct {
	id    uuid.UUID
	email string
	name  string
}

type seedAuction struct {
	id        uuid.UUID
	seller    uuid.UUID
	title     string
	desc      string
	image     string
	start     int64
	increment int64
	reserve   *int64
	startsIn  time.Duration
	endsIn    time.Duration
	status    string
}

func cents(rupees int64) int64 { return rupees * 100 }

func ptr[T any](v T) *T { return &v }

func run(ctx context.Context, log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL, log)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("database unreachable: %w", err)
	}
	q := gen.New(pool)

	users := []seedUser{
		{uuid.MustParse(config.SeededUserID), "rahul@example.com", "Rahul"},
		{uuid.MustParse("22222222-2222-4222-8222-222222222222"), "priya@example.com", "Priya"},
		{uuid.MustParse("33333333-3333-4333-8333-333333333333"), "arjun@example.com", "Arjun"},
	}
	for _, u := range users {
		if _, err := q.SeedUser(ctx, gen.SeedUserParams{
			ID:    u.id,
			Email: u.email,
			// Phase 3 replaces this with a real bcrypt hash at registration.
			PasswordHash: "seeded-no-login",
			DisplayName:  u.name,
		}); err != nil {
			return fmt.Errorf("seed user %s: %w", u.email, err)
		}
	}
	log.Info("seeded users", "count", len(users))

	rahul, priya, arjun := users[0].id, users[1].id, users[2].id
	auctions := []seedAuction{
		{
			id: uuid.MustParse("a0000001-0000-4000-8000-000000000001"), seller: rahul,
			title: "1960s Omega Seamaster", desc: "Automatic, recently serviced, original dial.",
			image: "https://images.unsplash.com/photo-1524592094714-0f0654e20314?w=800",
			start: cents(45000), increment: cents(1000), reserve: ptr(cents(60000)),
			startsIn: -2 * time.Hour, endsIn: 90 * time.Second, status: "live",
		},
		{
			id: uuid.MustParse("a0000002-0000-4000-8000-000000000002"), seller: priya,
			title: "Leica M3 Rangefinder", desc: "Double stroke, 1955. Light haze in viewfinder.",
			image: "https://images.unsplash.com/photo-1495121605193-b116b5b9c5fe?w=800",
			start: cents(120000), increment: cents(5000), reserve: nil,
			startsIn: -3 * time.Hour, endsIn: 8 * time.Minute, status: "live",
		},
		{
			id: uuid.MustParse("a0000003-0000-4000-8000-000000000003"), seller: arjun,
			title: "Fender Stratocaster, 1974", desc: "Sunburst, original pickups, hardshell case.",
			image: "https://images.unsplash.com/photo-1550985616-10810253b84d?w=800",
			start: cents(85000), increment: cents(2500), reserve: ptr(cents(100000)),
			startsIn: -1 * time.Hour, endsIn: 45 * time.Minute, status: "live",
		},
		{
			id: uuid.MustParse("a0000004-0000-4000-8000-000000000004"), seller: rahul,
			title: "Eames Lounge Chair", desc: "Rosewood and black leather, 1970s production.",
			image: "https://images.unsplash.com/photo-1567538096630-e0c55bd6374c?w=800",
			start: cents(150000), increment: cents(5000), reserve: nil,
			startsIn: -30 * time.Minute, endsIn: 2 * time.Hour, status: "live",
		},
		{
			id: uuid.MustParse("a0000005-0000-4000-8000-000000000005"), seller: priya,
			title: "First Edition Midnight's Children", desc: "Jonathan Cape, 1981. Dust jacket intact.",
			image: "https://images.unsplash.com/photo-1544947950-fa07a98d237f?w=800",
			start: cents(28000), increment: cents(1000), reserve: nil,
			startsIn: -10 * time.Minute, endsIn: 6 * time.Hour, status: "live",
		},
		{
			id: uuid.MustParse("a0000006-0000-4000-8000-000000000006"), seller: arjun,
			title: "Technics SL-1200MK2 Pair", desc: "Fully serviced, new pitch faders.",
			image: "https://images.unsplash.com/photo-1498038432885-c6f3f1b912ee?w=800",
			start: cents(65000), increment: cents(2000), reserve: nil,
			startsIn: -5 * time.Minute, endsIn: 12 * time.Hour, status: "live",
		},
		{
			id: uuid.MustParse("a0000007-0000-4000-8000-000000000007"), seller: rahul,
			title: "Hasselblad 500C/M", desc: "With 80mm Planar and A12 back.",
			image: "https://images.unsplash.com/photo-1452780212940-6f5c0d14d848?w=800",
			start: cents(95000), increment: cents(2500), reserve: ptr(cents(130000)),
			startsIn: 2 * time.Hour, endsIn: 26 * time.Hour, status: "scheduled",
		},
		{
			id: uuid.MustParse("a0000008-0000-4000-8000-000000000008"), seller: priya,
			title: "Herman Miller Aeron, Size B", desc: "Remastered, fully loaded, posture fit.",
			image: "https://images.unsplash.com/photo-1580480055273-228ff5388ef8?w=800",
			start: cents(42000), increment: cents(1500), reserve: nil,
			startsIn: 6 * time.Hour, endsIn: 30 * time.Hour, status: "scheduled",
		},
		{
			id: uuid.MustParse("a0000009-0000-4000-8000-000000000009"), seller: arjun,
			title: "Vintage Persian Kashan Rug", desc: "3.1m x 2.2m, hand knotted wool.",
			image: "https://images.unsplash.com/photo-1600166898405-da9535204843?w=800",
			start: cents(180000), increment: cents(5000), reserve: nil,
			startsIn: 24 * time.Hour, endsIn: 72 * time.Hour, status: "scheduled",
		},
		{
			id: uuid.MustParse("a000000a-0000-4000-8000-00000000000a"), seller: rahul,
			title: "Braun SK4 Record Player", desc: "Dieter Rams, 1956. Working condition.",
			image: "https://images.unsplash.com/photo-1542728928-1413d1894ed1?w=800",
			start: cents(72000), increment: cents(2000), reserve: nil,
			startsIn: -48 * time.Hour, endsIn: -24 * time.Hour, status: "ended_sold",
		},
		{
			id: uuid.MustParse("a000000b-0000-4000-8000-00000000000b"), seller: priya,
			title: "Olivetti Valentine Typewriter", desc: "Ettore Sottsass red, with case.",
			image: "https://images.unsplash.com/photo-1558522195-e1201b090344?w=800",
			start: cents(35000), increment: cents(1000), reserve: ptr(cents(90000)),
			startsIn: -72 * time.Hour, endsIn: -48 * time.Hour, status: "ended_unsold",
		},
		{
			id: uuid.MustParse("a000000c-0000-4000-8000-00000000000c"), seller: arjun,
			title: "Polaroid SX-70 Land Camera", desc: "Folding SLR, tan leather, tested.",
			image: "https://images.unsplash.com/photo-1526170375885-4d8ecf77b99f?w=800",
			start: cents(22000), increment: cents(1000), reserve: nil,
			startsIn: -96 * time.Hour, endsIn: -72 * time.Hour, status: "ended_unsold",
		},
	}

	now := time.Now().UTC()
	for _, a := range auctions {
		if _, err := q.SeedAuction(ctx, gen.SeedAuctionParams{
			ID:                a.id,
			SellerID:          a.seller,
			Title:             a.title,
			Description:       a.desc,
			ImageUrl:          ptr(a.image),
			StartPriceCents:   a.start,
			MinIncrementCents: a.increment,
			ReservePriceCents: a.reserve,
			StartsAt:          now.Add(a.startsIn),
			EndsAt:            now.Add(a.endsIn),
			Status:            a.status,
		}); err != nil {
			return fmt.Errorf("seed auction %q: %w", a.title, err)
		}
	}
	log.Info("seeded auctions", "count", len(auctions))
	// Seeded accounts have no usable password: register through the API to get one.
	log.Info("seeded accounts cannot sign in; register a new account to bid")
	return nil
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := run(ctx, log); err != nil {
		log.Error("seed failed", "error", err)
		os.Exit(1)
	}
}
