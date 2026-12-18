import type { NextConfig } from "next";

/**
 * Hostnames allowed to reach the dev server cross-origin.
 *
 * Entries are parsed individually and bad ones skipped: a typo in a local .env should
 * not stop the dev server from starting with an error about URL parsing.
 */
function devOrigins(): string[] {
  return (process.env.ALLOWED_ORIGINS ?? "")
    .split(",")
    .map((entry) => entry.trim())
    .filter(Boolean)
    .flatMap((entry) => {
      try {
        return [new URL(entry).hostname];
      } catch {
        console.warn(`next.config: ignoring malformed ALLOWED_ORIGINS entry ${JSON.stringify(entry)}`);
        return [];
      }
    });
}

const nextConfig: NextConfig = {
  // Next blocks cross-origin dev requests, so testing from a phone on the LAN needs
  // that host allowed. Reuses the backend's ALLOWED_ORIGINS rather than inventing a
  // second list that can drift out of step with it.
  allowedDevOrigins: devOrigins(),
  // No remotePatterns: listing images are rendered unoptimized, so the browser
  // fetches them directly and Next never proxies a seller-supplied host.
  turbopack: {
    rules: {
      "*.css": {
        loaders: ["@tailwindcss/turbopack"],
        as: "*.css",
      },
    },
  },
};

export default nextConfig;
