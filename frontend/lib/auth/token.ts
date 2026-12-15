/**
 * Holds the access token and coordinates refreshes.
 *
 * The token lives in memory only. localStorage and non-HttpOnly cookies are both
 * readable by injected script, so a token kept there is exfiltratable by any XSS. What
 * survives a page reload is the HttpOnly refresh cookie, which script cannot read.
 *
 * This module has no imports on purpose: the API client and the auth store both depend
 * on it, and putting the state anywhere else creates a cycle between them.
 */

let accessToken: string | null = null;
let refresher: (() => Promise<boolean>) | null = null;
let inFlight: Promise<boolean> | null = null;

export function getAccessToken(): string | null {
  return accessToken;
}

export function setAccessToken(token: string | null): void {
  accessToken = token;
}

/** Registered once at startup by the auth store. */
export function registerRefresher(fn: () => Promise<boolean>): void {
  refresher = fn;
}

/**
 * Refreshes the session, collapsing concurrent callers into one request.
 *
 * Without this, three requests failing with 401 at the same moment would fire three
 * refreshes. Since every refresh rotates the token and revokes its predecessor, the
 * later two would look like token reuse and the server would revoke the whole family —
 * logging the user out for being correct.
 */
export function refreshSession(): Promise<boolean> {
  if (inFlight) return inFlight;
  if (!refresher) return Promise.resolve(false);

  inFlight = refresher().finally(() => {
    inFlight = null;
  });
  return inFlight;
}
