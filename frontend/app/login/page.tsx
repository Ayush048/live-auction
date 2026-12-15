import { Suspense } from "react";

import { AuthForm } from "@/components/auth/AuthForm";

export const metadata = { title: "Sign in · Live Auction" };

export default function LoginPage() {
  return (
    <div className="flex min-h-[70vh] items-center justify-center px-6 py-12">
      <Suspense>
        <AuthForm mode="login" />
      </Suspense>
    </div>
  );
}
