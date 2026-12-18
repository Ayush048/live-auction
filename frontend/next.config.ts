import type { NextConfig } from "next";

const nextConfig: NextConfig = {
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
