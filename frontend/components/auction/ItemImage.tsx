"use client";

import Image from "next/image";
import { useState } from "react";

type Props = {
  src?: string;
  alt: string;
  /** Hints the browser about layout; matches the container width at each breakpoint. */
  sizes: string;
  priority?: boolean;
  className?: string;
};

function Placeholder({ label }: { label: string }) {
  return (
    <div className="absolute inset-0 grid place-items-center bg-bg-raised" role="img" aria-label={label}>
      <div className="flex flex-col items-center gap-2 text-text-muted">
        <svg
          aria-hidden="true"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.25"
          className="size-8 opacity-70"
        >
          <rect x="3" y="4" width="18" height="16" rx="2" />
          <circle cx="8.5" cy="9.5" r="1.5" />
          <path d="m3 16 4.5-4.5a2 2 0 0 1 2.8 0L15 16" />
          <path d="m14 14 2-2a2 2 0 0 1 2.8 0L21 14.2" />
        </svg>
        <span className="text-xs tracking-[0.06em] uppercase">{label}</span>
      </div>
    </div>
  );
}

/**
 * An item photo, or a placeholder when the listing has none or the link is broken.
 *
 * Rendered unoptimized so the browser fetches the image directly. Routing seller
 * supplied URLs through Next's optimizer would mean our server fetching arbitrary
 * hosts, which costs bandwidth and is a request-forgery surface; it would also require
 * every host to be configured up front, which is unworkable when sellers paste links
 * from anywhere.
 *
 * The trade is no automatic resizing or format conversion. Phase 7's upload support is
 * what makes optimization possible again, because the images would then be ours.
 */
export function ItemImage({ src, alt, sizes, priority, className = "" }: Props) {
  const [failed, setFailed] = useState(false);

  if (!src) return <Placeholder label="No photo" />;

  return (
    <>
      {failed ? <Placeholder label="Photo unavailable" /> : null}
      <Image
        src={src}
        alt={alt}
        fill
        sizes={sizes}
        priority={priority}
        unoptimized
        // A link can be valid and still not load: wrong URL, removed file, or a host
        // that blocks hotlinking. Showing the placeholder beats a broken-image icon.
        onError={() => setFailed(true)}
        className={`${className} ${failed ? "opacity-0" : ""}`}
      />
    </>
  );
}
