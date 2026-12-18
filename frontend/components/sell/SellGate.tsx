"use client";

import Link from "next/link";

import { CreateAuctionForm } from "@/components/sell/CreateAuctionForm";
import { EdgeLitPanel } from "@/components/fx/EdgeLitPanel";
import { useAuth } from "@/lib/auth/store";

/**
 * Shows the listing form only to signed-in sellers.
 *
 * The gate is here rather than in middleware because the session lives in memory and
 * is restored from the refresh cookie on the client; the server has no way to know who
 * you are when it renders this page.
 */
export function SellGate() {
  const status = useAuth((state) => state.status);

  if (status === "loading") {
    return <p className="text-text-muted">Checking your session…</p>;
  }

  if (status !== "authenticated") {
    return (
      <EdgeLitPanel className="max-w-md p-7">
        <h2 className="text-lg font-medium">Sign in to list an item</h2>
        <p className="mt-2 mb-6 text-sm text-text-muted">
          Listings are tied to your account, so bidders know who they are buying from.
        </p>
        <Link
          href="/login?next=/sell"
          className="focus-ring inline-block rounded-xl bg-accent px-5 py-2.5 font-medium text-bg-base"
        >
          Sign in
        </Link>
      </EdgeLitPanel>
    );
  }

  return <CreateAuctionForm />;
}
