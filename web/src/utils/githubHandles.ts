const MISSING_MARKERS = new Set(["", "github_missing"]);

// normalizeHandle returns a bare GitHub handle (no leading @, no spaces), or
// "" when the record has none (including the GITHUB_MISSING placeholder).
export function normalizeHandle(handle?: string | null): string {
  const bare = (handle ?? "").trim().replace(/^@+/, "");
  return MISSING_MARKERS.has(bare.toLowerCase()) ? "" : bare;
}

// initialsFor derives up to two letters from a person's name for the avatar
// fallback; the handle is used when the name is empty.
export function initialsFor(name?: string | null, handle?: string | null): string {
  const source = (name ?? "").trim() || normalizeHandle(handle);
  if (!source) return "?";
  const parts = source.split(/\s+/);
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
  return (parts[0][0] + parts[parts.length - 1][0]).toUpperCase();
}
