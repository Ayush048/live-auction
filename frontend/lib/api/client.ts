import { getAccessToken, refreshSession } from "@/lib/auth/token";

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly body: unknown,
  ) {
    super(`API returned HTTP ${status}`);
    this.name = "ApiError";
  }
}

export const API_BASE = process.env.NEXT_PUBLIC_API_URL || "http://localhost:8080";

/** Absolute URL for an API path. EventSource needs one; fetch is happy either way. */
export function apiUrl(path: string): URL {
  return new URL(path, API_BASE);
}

type FetchOptions = RequestInit & {
  /** Set internally to stop a refreshed request from refreshing again. */
  retried?: boolean;
};

async function send(path: string, init: FetchOptions): Promise<Response> {
  const headers = new Headers(init.headers);

  const token = getAccessToken();
  if (token) headers.set("Authorization", `Bearer ${token}`);

  return fetch(apiUrl(path), {
    ...init,
    headers,
    // Carries the HttpOnly refresh cookie on the auth routes.
    credentials: "include",
  });
}

export async function apiFetch<T>(path: string, init: FetchOptions = {}): Promise<T> {
  let response = await send(path, init);

  // An expired access token is the common case, not an error. Refresh once and replay
  // the original request; refreshSession collapses concurrent callers into one call.
  if (response.status === 401 && !init.retried && !path.startsWith("/api/auth/")) {
    if (await refreshSession()) {
      response = await send(path, { ...init, retried: true });
    }
  }

  const raw = await response.text();
  if (!response.ok) {
    let body: unknown = raw;
    try {
      body = raw ? JSON.parse(raw) : null;
    } catch {
      // A proxy may return plain text.
    }
    throw new ApiError(response.status, body);
  }

  return raw ? (JSON.parse(raw) as T) : (undefined as T);
}
