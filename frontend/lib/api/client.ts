export class ApiError extends Error {
  constructor(readonly status: number, readonly body: unknown) {
    super(`API returned HTTP ${status}`);
    this.name = "ApiError";
  }
}

export const API_BASE = process.env.NEXT_PUBLIC_API_URL || "http://localhost:8080";

/** Absolute URL for an API path. EventSource needs one; fetch is happy either way. */
export function apiUrl(path: string): URL {
  return new URL(path, API_BASE);
}

export async function apiFetch<T>(path: string, init: RequestInit = {}): Promise<T> {
  const base = API_BASE;
  const response = await fetch(new URL(path, base), {
    ...init,
    credentials: "include",
  });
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
  return JSON.parse(raw) as T;
}
