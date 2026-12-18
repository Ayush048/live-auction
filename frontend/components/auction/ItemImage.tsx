import Image from "next/image";

type Props = {
  src?: string;
  alt: string;
  /** Hints the browser about layout; matches the container width at each breakpoint. */
  sizes: string;
  priority?: boolean;
  className?: string;
};

/**
 * An item photo, or a placeholder when the listing has none.
 *
 * Listings are not required to carry an image, and rendering nothing leaves an empty
 * panel that reads as a broken or still-loading image rather than a deliberate absence.
 */
export function ItemImage({ src, alt, sizes, priority, className = "" }: Props) {
  if (src) {
    return <Image src={src} alt={alt} fill sizes={sizes} priority={priority} className={className} />;
  }

  return (
    <div className="absolute inset-0 grid place-items-center bg-bg-raised" role="img" aria-label="No photo provided">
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
        <span className="text-xs tracking-[0.06em] uppercase">No photo</span>
      </div>
    </div>
  );
}
