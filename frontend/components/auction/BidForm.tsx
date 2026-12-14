"use client";

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { auctionKeys, placeBid } from "@/lib/api/auctions";
import { ApiError } from "@/lib/api/client";
import { formatCents } from "@/lib/format";
import type { ErrorPayload } from "@/lib/types/protocol";

type Props = {
  auctionId: string;
  minNextBidCents: number;
  incrementCents: number;
  disabled: boolean;
  disabledReason?: string;
};

function messageFor(error: unknown): string {
  if (error instanceof ApiError) {
    const body = error.body as Partial<ErrorPayload> | null;
    if (body?.message) return body.message;
  }
  return "Could not place the bid. Check your connection and try again.";
}

export function BidForm({ auctionId, minNextBidCents, incrementCents, disabled, disabledReason }: Props) {
  const queryClient = useQueryClient();
  const [typed, setTyped] = useState<string | null>(null);

  // Derived rather than synced with an effect: the field follows the asking price up as
  // other people bid, but keeps whatever the user typed as long as it still clears the
  // minimum.
  const amount = typed !== null && Number(typed) * 100 >= minNextBidCents ? typed : String(minNextBidCents / 100);

  const mutation = useMutation({
    mutationFn: (amountCents: number) => placeBid(auctionId, amountCents, crypto.randomUUID()),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: auctionKeys.detail(auctionId) }),
  });

  if (disabled) {
    return (
      <p className="rounded-xl border border-border bg-bg-raised px-4 py-3 text-sm text-text-muted">
        {disabledReason ?? "This auction is not accepting bids."}
      </p>
    );
  }

  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        mutation.mutate(Math.round(Number(amount) * 100));
      }}
    >
      <div className="flex gap-2">
        <div className="relative flex-1">
          <span className="absolute top-1/2 left-3 -translate-y-1/2 text-text-muted">₹</span>
          <input
            type="number"
            inputMode="numeric"
            value={amount}
            min={minNextBidCents / 100}
            step={incrementCents / 100}
            onChange={(event) => setTyped(event.target.value)}
            aria-label="Your bid in rupees"
            className="focus-ring w-full rounded-xl border border-border bg-bg-raised py-3 pr-3 pl-7 font-mono tabular-nums outline-none"
          />
        </div>
        <button
          type="submit"
          disabled={mutation.isPending}
          className="focus-ring rounded-xl bg-accent px-6 py-3 font-medium text-bg-base transition-opacity disabled:opacity-60"
        >
          {mutation.isPending ? "Placing…" : "Place bid"}
        </button>
      </div>

      <p className="mt-2 text-xs text-text-muted">Minimum next bid {formatCents(minNextBidCents)}</p>

      {mutation.isError ? (
        <p role="alert" className="mt-3 rounded-lg border border-down/40 px-3 py-2 text-sm text-down">
          {messageFor(mutation.error)}
        </p>
      ) : null}

      {mutation.isSuccess && mutation.data.replayed ? (
        <p className="mt-3 text-sm text-text-muted">That bid was already recorded.</p>
      ) : null}
    </form>
  );
}
