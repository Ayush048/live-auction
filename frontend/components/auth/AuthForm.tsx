"use client";

import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useState } from "react";

import { EdgeLitPanel } from "@/components/fx/EdgeLitPanel";
import { ApiError } from "@/lib/api/client";
import { useAuth } from "@/lib/auth/store";
import type { ErrorPayload } from "@/lib/types/protocol";

function messageFor(error: unknown): string {
  if (error instanceof ApiError) {
    const body = error.body as Partial<ErrorPayload> | null;
    if (body?.message) return body.message;
  }
  return "Something went wrong. Please try again.";
}

type Props = { mode: "login" | "register" };

export function AuthForm({ mode }: Props) {
  const router = useRouter();
  const params = useSearchParams();
  const { login, register } = useAuth();

  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [pending, setPending] = useState(false);

  const isRegister = mode === "register";
  const field =
    "focus-ring w-full rounded-xl border border-border bg-bg-raised px-3 py-2.5 outline-none placeholder:text-text-muted";

  return (
    <EdgeLitPanel glow="subtle" className="w-full max-w-md p-7 sm:p-8">
      <h1 className="text-2xl font-medium tracking-tight">{isRegister ? "Create an account" : "Sign in"}</h1>
      <p className="mt-2 mb-7 text-sm text-text-muted">
        {isRegister ? "You need an account to place bids." : "Welcome back."}
      </p>

      <form
        onSubmit={async (event) => {
          event.preventDefault();
          setPending(true);
          setError(null);
          try {
            if (isRegister) {
              await register(email, password, displayName);
            } else {
              await login(email, password);
            }
            // The destination may be server-rendered with auth-dependent content.
            router.replace(params.get("next") ?? "/auctions");
            router.refresh();
          } catch (caught) {
            setError(messageFor(caught));
          } finally {
            setPending(false);
          }
        }}
        className="space-y-4"
      >
        {isRegister ? (
          <div>
            <label htmlFor="displayName" className="mb-1.5 block text-sm text-text-secondary">
              Display name
            </label>
            <input
              id="displayName"
              value={displayName}
              onChange={(event) => setDisplayName(event.target.value)}
              required
              autoComplete="nickname"
              placeholder="How others see you"
              className={field}
            />
          </div>
        ) : null}

        <div>
          <label htmlFor="email" className="mb-1.5 block text-sm text-text-secondary">
            Email
          </label>
          <input
            id="email"
            type="email"
            value={email}
            onChange={(event) => setEmail(event.target.value)}
            required
            autoComplete="email"
            placeholder="you@example.com"
            className={field}
          />
        </div>

        <div>
          <label htmlFor="password" className="mb-1.5 block text-sm text-text-secondary">
            Password
          </label>
          <input
            id="password"
            type="password"
            value={password}
            onChange={(event) => setPassword(event.target.value)}
            required
            minLength={isRegister ? 8 : undefined}
            autoComplete={isRegister ? "new-password" : "current-password"}
            placeholder={isRegister ? "At least 8 characters" : ""}
            className={field}
          />
        </div>

        {error ? (
          <p role="alert" className="rounded-lg border border-down/40 px-3 py-2 text-sm text-down">
            {error}
          </p>
        ) : null}

        <button
          type="submit"
          disabled={pending}
          className="focus-ring w-full rounded-xl bg-accent py-3 font-medium text-bg-base disabled:opacity-60"
        >
          {pending ? "Please wait…" : isRegister ? "Create account" : "Sign in"}
        </button>
      </form>

      <p className="mt-6 text-sm text-text-muted">
        {isRegister ? "Already have an account? " : "No account yet? "}
        <Link href={isRegister ? "/login" : "/register"} className="focus-ring text-accent">
          {isRegister ? "Sign in" : "Create one"}
        </Link>
      </p>
    </EdgeLitPanel>
  );
}
