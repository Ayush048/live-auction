import type { Metadata } from "next";

import { SellGate } from "@/components/sell/SellGate";

export const metadata: Metadata = {
  title: "Sell an item · Live Auction",
  description: "List something for auction.",
};

export default function SellPage() {
  return (
    <div className="mx-auto max-w-6xl px-6 py-10 sm:px-10">
      <header className="mb-8">
        <h1 className="text-3xl font-medium tracking-tight">List an item</h1>
        <p className="mt-2 text-text-muted">Set a price and a closing time. Bidding runs itself from there.</p>
      </header>

      <SellGate />
    </div>
  );
}
