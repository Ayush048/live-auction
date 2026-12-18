import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  images: {
    // Must stay in step with ALLOWED_IMAGE_HOSTS in lib/images.ts. Deliberately a
    // short list: next/image proxies whatever it is given, so an open pattern lets a
    // seller spend our bandwidth fetching from anywhere.
    remotePatterns: [
      { protocol: "https", hostname: "images.unsplash.com" },
      { protocol: "https", hostname: "images.pexels.com" },
      { protocol: "https", hostname: "i.imgur.com" },
      { protocol: "https", hostname: "res.cloudinary.com" },
      { protocol: "https", hostname: "raw.githubusercontent.com" },
    ],
  },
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
