export type ImageUrlCheck =
  | { state: "empty" }
  | { state: "ok" }
  | { state: "invalid" }
  | { state: "not-https" };

/**
 * Validates a listing image URL.
 *
 * Only the scheme is enforced. There is no host allow-list because these images are
 * rendered unoptimized, which means the browser fetches them directly rather than our
 * server proxying them — so an arbitrary host costs us nothing and risks nothing.
 * Requiring https keeps mixed-content warnings out of a page served over TLS.
 *
 * A URL that passes here can still fail to load: the host may block hotlinking, or the
 * link may simply be wrong. ItemImage falls back to the placeholder when that happens.
 */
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
  return { state: "ok" };
}
