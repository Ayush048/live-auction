"use client";

import { useRouter } from "next/navigation";
import { useState } from "react";

import { AuctionCard } from "@/components/auction/AuctionCard";
import { EdgeLitPanel } from "@/components/fx/EdgeLitPanel";
import { createAuction } from "@/lib/api/auctions";
import { ApiError } from "@/lib/api/client";
import { useAuth } from "@/lib/auth/store";
import { formatCents } from "@/lib/format";
import { ALLOWED_IMAGE_HOSTS, checkImageUrl } from "@/lib/images";
import { useServerNow } from "@/lib/time/clock";
import type { ErrorPayload } from "@/lib/types/protocol";

/** Formats a Date for a datetime-local input, which wants local time with no zone. */
function toLocalInput(date: Date): string {
  const offset = date.getTimezoneOffset() * 60_000;
  return new Date(date.getTime() - offset).toISOString().slice(0, 16);
}

/** Rupees in the form, integer cents on the wire. */
function toCents(rupees: string): number {
  return Math.round(Number(rupees) * 100);
}

function messageFor(error: unknown): string {
  if (error instanceof ApiError) {
    const body = error.body as Partial<ErrorPayload> | null;
    if (body?.message) return body.message;
  }
  return "Could not create the listing. Please try again.";
}

const field =
  "focus-ring w-full rounded-xl border border-border bg-bg-raised px-3 py-2.5 outline-none placeholder:text-text-muted";

export function CreateAuctionForm() {
  const router = useRouter();
  const user = useAuth((state) => state.user);

  // Captured once on mount rather than read during render: calling Date.now() in the
  // render body is impure and makes the component non-deterministic.
  const [mountedAt] = useState(() => Date.now());
  const now = useServerNow(mountedAt);

  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [imageUrl, setImageUrl] = useState("");
  const [startPrice, setStartPrice] = useState("1000");
  const [increment, setIncrement] = useState("100");
  const [reserve, setReserve] = useState("");
  const [startsAt, setStartsAt] = useState(() => toLocalInput(new Date()));
  const [endsAt, setEndsAt] = useState(() => toLocalInput(new Date(Date.now() + 24 * 3600_000)));
  const [error, setError] = useState<string | null>(null);
  const [pending, setPending] = useState(false);

  const imageCheck = checkImageUrl(imageUrl);
  const startPriceCents = toCents(startPrice);
  const incrementCents = toCents(increment);
  const startsLater = new Date(startsAt).getTime() > now;

  // Mirrors the server's own checks so the form fails before a round trip. The server
  // still validates; this is for speed, not security.
  const problems: string[] = [];
  if (title.trim() === "") problems.push("Give the lot a title.");
  if (!Number.isFinite(startPriceCents) || startPriceCents <= 0) problems.push("Starting price must be above zero.");
  if (!Number.isFinite(incrementCents) || incrementCents <= 0) problems.push("Bid increment must be above zero.");
  if (reserve !== "" && toCents(reserve) <= 0) problems.push("Reserve price must be above zero when set.");
  if (reserve !== "" && toCents(reserve) < startPriceCents) {
    problems.push("Reserve below the starting price has no effect.");
  }
  if (new Date(endsAt).getTime() <= new Date(startsAt).getTime()) problems.push("End time must be after the start.");
  if (imageCheck.state === "invalid") problems.push("Image URL is not a valid address.");
  if (imageCheck.state === "not-https") problems.push("Image URL must use https.");
  if (imageCheck.state === "host-not-allowed") problems.push(`Images from ${imageCheck.host} cannot be displayed.`);

  const submit = async (event: React.FormEvent) => {
    event.preventDefault();
    if (problems.length > 0) return;

    setPending(true);
    setError(null);
    try {
      const created = await createAuction({
        title: title.trim(),
        description: description.trim(),
        imageUrl: imageCheck.state === "ok" ? imageUrl.trim() : undefined,
        startPriceCents,
        minIncrementCents: incrementCents,
        reservePriceCents: reserve === "" ? undefined : toCents(reserve),
        startsAt: new Date(startsAt).toISOString(),
        endsAt: new Date(endsAt).toISOString(),
      });
      router.push(`/auctions/${created.auction.id}`);
      router.refresh();
    } catch (caught) {
      setError(messageFor(caught));
    } finally {
      setPending(false);
    }
  };

  return (
    <div className="grid gap-6 lg:grid-cols-[1.2fr_1fr]">
      <EdgeLitPanel className="p-6 sm:p-8">
        <form onSubmit={submit} className="space-y-5" noValidate>
          <div>
            <label htmlFor="title" className="mb-1.5 block text-sm text-text-secondary">
              Title
            </label>
            <input
              id="title"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder="1960s Omega Seamaster"
              maxLength={120}
              className={field}
            />
          </div>

          <div>
            <label htmlFor="description" className="mb-1.5 block text-sm text-text-secondary">
              Description
            </label>
            <textarea
              id="description"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              rows={3}
              placeholder="Condition, provenance, anything a bidder should know."
              className={`${field} resize-y`}
            />
          </div>

          <div>
            <label htmlFor="imageUrl" className="mb-1.5 block text-sm text-text-secondary">
              Photo URL <span className="text-text-muted">(optional)</span>
            </label>
            <input
              id="imageUrl"
              value={imageUrl}
              onChange={(e) => setImageUrl(e.target.value)}
              placeholder="https://images.unsplash.com/photo-..."
              className={field}
            />
            <p className="mt-1.5 text-xs text-text-muted">
              Uploads are not supported yet. Link an image from {ALLOWED_IMAGE_HOSTS.slice(0, 3).join(", ")} or{" "}
              {ALLOWED_IMAGE_HOSTS.length - 3} other allowed hosts.
            </p>
          </div>

          <div className="grid gap-4 sm:grid-cols-2">
            <div>
              <label htmlFor="startPrice" className="mb-1.5 block text-sm text-text-secondary">
                Starting price (₹)
              </label>
              <input
                id="startPrice"
                type="number"
                min="1"
                step="1"
                value={startPrice}
                onChange={(e) => setStartPrice(e.target.value)}
                className={`${field} font-mono tabular-nums`}
              />
            </div>
            <div>
              <label htmlFor="increment" className="mb-1.5 block text-sm text-text-secondary">
                Bid increment (₹)
              </label>
              <input
                id="increment"
                type="number"
                min="1"
                step="1"
                value={increment}
                onChange={(e) => setIncrement(e.target.value)}
                className={`${field} font-mono tabular-nums`}
              />
            </div>
          </div>

          <div>
            <label htmlFor="reserve" className="mb-1.5 block text-sm text-text-secondary">
              Reserve price (₹) <span className="text-text-muted">(optional)</span>
            </label>
            <input
              id="reserve"
              type="number"
              min="1"
              step="1"
              value={reserve}
              onChange={(e) => setReserve(e.target.value)}
              placeholder="No reserve"
              className={`${field} font-mono tabular-nums`}
            />
            <p className="mt-1.5 text-xs text-text-muted">
              If bidding ends below this, the lot goes unsold rather than selling cheap.
            </p>
          </div>

          <div className="grid gap-4 sm:grid-cols-2">
            <div>
              <label htmlFor="startsAt" className="mb-1.5 block text-sm text-text-secondary">
                Starts
              </label>
              <input
                id="startsAt"
                type="datetime-local"
                value={startsAt}
                onChange={(e) => setStartsAt(e.target.value)}
                className={field}
              />
            </div>
            <div>
              <label htmlFor="endsAt" className="mb-1.5 block text-sm text-text-secondary">
                Ends
              </label>
              <input
                id="endsAt"
                type="datetime-local"
                value={endsAt}
                onChange={(e) => setEndsAt(e.target.value)}
                className={field}
              />
            </div>
          </div>

          <p className="text-xs text-text-muted">
            {startsLater
              ? "Scheduled: the lot goes live on its own at the start time."
              : "Starts immediately, so it will be live as soon as you publish."}{" "}
            A bid in the final 30 seconds extends the auction by 30 seconds.
          </p>

          {problems.length > 0 && (title !== "" || imageUrl !== "") ? (
            <ul className="space-y-1 rounded-lg border border-border px-3 py-2 text-sm text-text-muted">
              {problems.map((problem) => (
                <li key={problem}>{problem}</li>
              ))}
            </ul>
          ) : null}

          {error ? (
            <p role="alert" className="rounded-lg border border-down/40 px-3 py-2 text-sm text-down">
              {error}
            </p>
          ) : null}

          <button
            type="submit"
            disabled={pending || problems.length > 0}
            className="focus-ring w-full rounded-xl bg-accent py-3 font-medium text-bg-base disabled:opacity-50"
          >
            {pending ? "Publishing…" : "Publish listing"}
          </button>
        </form>
      </EdgeLitPanel>

      <div className="lg:sticky lg:top-6 lg:self-start">
        <h2 className="mb-3 text-xs font-medium tracking-[0.08em] text-text-muted uppercase">Preview</h2>
        <AuctionCard
          preview
          initialNow={now}
          auction={{
            id: "preview",
            title: title.trim() || "Untitled lot",
            status: startsLater ? "scheduled" : "live",
            currentPriceCents: Number.isFinite(startPriceCents) && startPriceCents > 0 ? startPriceCents : 0,
            minIncrementCents: Number.isFinite(incrementCents) ? incrementCents : 0,
            minNextBidCents: Number.isFinite(startPriceCents) ? startPriceCents : 0,
            bidCount: 0,
            startsAt: new Date(startsAt).toISOString(),
            endsAt: new Date(endsAt).toISOString(),
            imageUrl: imageCheck.state === "ok" ? imageUrl.trim() : undefined,
            sellerName: user?.displayName ?? "You",
          }}
        />
        <p className="mt-3 text-xs text-text-muted">
          This is how the lot appears in the catalogue. Opening bid {formatCents(startPriceCents || 0)}.
        </p>
      </div>
    </div>
  );
}
