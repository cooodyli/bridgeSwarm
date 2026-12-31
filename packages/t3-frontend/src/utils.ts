export function cn(...parts: ReadonlyArray<string | false | null | undefined>): string {
  return parts.filter(Boolean).join(" ");
}

const EXPLICIT_SIZE_CLASS_RE = /(?:^|\s)(?:[a-z0-9-]+:)*!?(?:size|w|h)-(?:\S+)/;

/**
 * Resolves the outer container class list for SwarmGlyph.
 * Applies a default `size-4` whenever the caller does not pass an explicit `size-*`, `w-*`, or `h-*` class,
 * so `<SwarmGlyph />` never expands to full container width inside Base UI / shadcn MenuItems.
 */
export function resolveSwarmGlyphClassName(className?: string): string {
  const hasExplicitSize = typeof className === "string" && EXPLICIT_SIZE_CLASS_RE.test(className);
  return cn(
    "relative inline-flex shrink-0 items-center justify-center",
    !hasExplicitSize && "size-4",
    className,
  );
}
