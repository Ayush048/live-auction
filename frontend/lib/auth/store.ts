"use client";

import { create } from "zustand";

import { apiFetch } from "@/lib/api/client";
import { registerRefresher, setAccessToken } from "@/lib/auth/token";
import { socketManager } from "@/lib/realtime/socket-manager";

export interface Account {
  id: string;
  email: string;
  displayName: string;
}

interface SessionResponse {
  user: Account;
  accessToken: string;
  expiresAt: string;
}

type Status = "loading" | "authenticated" | "anonymous";

interface AuthState {
  user: Account | null;
  status: Status;
  login: (email: string, password: string) => Promise<void>;
  register: (email: string, password: string, displayName: string) => Promise<void>;
  logout: () => Promise<void>;
  /** Attempts to restore a session from the refresh cookie on first load. */
  restore: () => Promise<void>;
}

export const useAuth = create<AuthState>((set) => {
  const adopt = (session: SessionResponse) => {
    setAccessToken(session.accessToken);
    set({ user: session.user, status: "authenticated" });
  };

  const clear = () => {
    setAccessToken(null);
    // The socket authenticates as a specific user, so it must not outlive the session.
    socketManager.stop();
    set({ user: null, status: "anonymous" });
  };

  // The API client calls this when a request comes back 401.
  registerRefresher(async () => {
    try {
      adopt(await apiFetch<SessionResponse>("/api/auth/refresh", { method: "POST" }));
      return true;
    } catch {
      clear();
      return false;
    }
  });

  return {
    user: null,
    status: "loading",

    login: async (email, password) => {
      adopt(
        await apiFetch<SessionResponse>("/api/auth/login", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ email, password }),
        }),
      );
    },

    register: async (email, password, displayName) => {
      adopt(
        await apiFetch<SessionResponse>("/api/auth/register", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ email, password, displayName }),
        }),
      );
    },

    logout: async () => {
      try {
        await apiFetch<void>("/api/auth/logout", { method: "POST" });
      } finally {
        clear();
      }
    },

    restore: async () => {
      try {
        adopt(await apiFetch<SessionResponse>("/api/auth/refresh", { method: "POST" }));
      } catch {
        // No cookie, or it has expired. Being signed out is the expected outcome here.
        clear();
      }
    },
  };
});
