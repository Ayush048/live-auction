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

export const metadata: Metadata = {
  title: "Live Auction",
  description: "Real-time auctions. Watch the price move as people bid.",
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
