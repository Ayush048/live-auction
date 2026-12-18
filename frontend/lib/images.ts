/**
 * Hosts whose images may be rendered.
 *
 * Listings carry a URL rather than an upload, and `next/image` proxies and optimises
 * whatever it is given — so an open allow-list would let any seller point the server at
 * an arbitrary host and spend our bandwidth on it. Keeping this short is the cheap
 * mitigation until Phase 7 replaces URLs with real uploads.
 *
 * Must stay in step with `images.remotePatterns` in next.config.ts.
 */
export const ALLOWED_IMAGE_HOSTS = [
  "images.unsplash.com",
  "images.pexels.com",
  "i.imgur.com",
  "res.cloudinary.com",
  "raw.githubusercontent.com",
] as const;

export type ImageUrlCheck =
  | { state: "empty" }
  | { state: "ok" }
  | { state: "invalid" }
  | { state: "not-https" }
  | { state: "host-not-allowed"; host: string };

/** Validates a listing image URL against what the renderer will actually accept. */
export function checkImageUrl(raw: string): ImageUrlCheck {
  const trimmed = raw.trim();
  if (trimmed === "") return { state: "empty" };

  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return { state: "invalid" };
  }

  if (parsed.protocol !== "https:") return { state: "not-https" };
  if (!ALLOWED_IMAGE_HOSTS.includes(parsed.hostname as (typeof ALLOWED_IMAGE_HOSTS)[number])) {
    return { state: "host-not-allowed", host: parsed.hostname };
  }
  return { state: "ok" };
}
