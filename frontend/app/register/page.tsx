import { Suspense } from "react";

import { AuthForm } from "@/components/auth/AuthForm";

export const metadata = { title: "Create account · Live Auction" };

export default function RegisterPage() {
  return (
    <div className="flex min-h-[70vh] items-center justify-center px-6 py-12">
      <Suspense>
        <AuthForm mode="register" />
      </Suspense>
    </div>
  );
}
