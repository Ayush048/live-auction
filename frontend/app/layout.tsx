import type { Metadata } from "next";
import { Geist, Geist_Mono } from "next/font/google";
import { AmbientGlow } from "@/components/fx/AmbientGlow";
import { GridSubstrate } from "@/components/fx/GridSubstrate";
import { GrainOverlay } from "@/components/fx/GrainOverlay";
import { SiteHeader } from "@/components/SiteHeader";
import { Providers } from "./providers";
import "./globals.css";

const sans = Geist({ subsets: ["latin"], variable: "--font-geist-sans" });
const mono = Geist_Mono({ subsets: ["latin"], variable: "--font-geist-mono" });

const siteUrl = process.env.NEXT_PUBLIC_SITE_URL ?? "http://localhost:3000";
const description = "Real-time auctions. Prices move the moment someone bids.";

export const metadata: Metadata = {
  metadataBase: new URL(siteUrl),
  title: {
    default: "Live Auction",
    // Page titles read as "1960s Omega Seamaster · Live Auction".
    template: "%s · Live Auction",
  },
  description,
  openGraph: {
    type: "website",
    siteName: "Live Auction",
    title: "Live Auction",
    description,
    url: siteUrl,
  },
  twitter: { card: "summary_large_image", title: "Live Auction", description },
  robots: { index: true, follow: true },
};

export default function RootLayout({ children }: Readonly<{ children: React.ReactNode }>) {
  return (
    <html lang="en" className={`${sans.variable} ${mono.variable}`}>
      <body>
        <AmbientGlow />
        <GridSubstrate />
        <GrainOverlay />
        <Providers>
          <div className="relative">
            <SiteHeader />
            {children}
          </div>
        </Providers>
      </body>
    </html>
  );
}
