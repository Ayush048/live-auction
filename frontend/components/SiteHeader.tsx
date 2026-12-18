"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect } from "react";

import { useAuth } from "@/lib/auth/store";

export function SiteHeader() {
  const router = useRouter();
  const { user, status, restore, logout } = useAuth();

  // One silent refresh on load, so a returning visitor with a valid cookie is signed in
  // before they interact with anything.
  useEffect(() => {
    void restore();
  }, [restore]);

  return (
    <header className="border-b border-border">
      <div className="mx-auto flex max-w-6xl items-center gap-6 px-6 py-4 sm:px-10">
        <Link href="/" className="focus-ring flex items-center gap-3 font-semibold">
          <span aria-hidden="true" className="brand-mark">
            ↗
          </span>
          Live Auction
        </Link>

        <Link href="/auctions" className="focus-ring text-sm text-text-secondary hover:text-text-primary">
          Auctions
        </Link>

        <Link href="/sell" className="focus-ring text-sm text-text-secondary hover:text-text-primary">
          Sell
        </Link>

        <div className="ml-auto flex items-center gap-4 text-sm">
          {status === "loading" ? (
            <span className="text-text-muted">…</span>
          ) : user ? (
            <>
              <span className="text-text-secondary">{user.displayName}</span>
              <button
                type="button"
                onClick={async () => {
                  await logout();
                  router.refresh();
                }}
                className="focus-ring rounded-lg border border-border px-3 py-1.5 text-text-secondary hover:border-border-bright"
              >
                Sign out
              </button>
            </>
          ) : (
            <>
              <Link href="/login" className="focus-ring text-text-secondary hover:text-text-primary">
                Sign in
              </Link>
              <Link
                href="/register"
                className="focus-ring rounded-lg bg-accent px-3 py-1.5 font-medium text-bg-base"
              >
                Create account
              </Link>
            </>
          )}
        </div>
      </div>
    </header>
  );
}
