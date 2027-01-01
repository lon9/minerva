import type { InlineFileDraft } from "./inline-source";

// An unsent editor draft, kept in this browser only (ADR-0114): a per-viewer
// convenience, never a source of truth. Storage can be missing or throw (private
// windows, blocked site data), so every access is guarded and the editor works
// without it.
export interface SourceDraft {
  runtime: string;
  entryPoint: string;
  files: InlineFileDraft[];
}

const storageKey = (functionId: string): string => `minerva.function-source-draft.${functionId}`;

function isFileDraft(value: unknown): value is InlineFileDraft {
  if (typeof value !== "object" || value === null) return false;
  const record = value as Record<string, unknown>;
  return typeof record.path === "string" && typeof record.content === "string";
}

// The stored text came from this browser's storage, which another script or an
// older version of the editor may have written: check its shape before use.
function isSourceDraft(value: unknown): value is SourceDraft {
  if (typeof value !== "object" || value === null) return false;
  const record = value as Record<string, unknown>;
  return (
    typeof record.runtime === "string" &&
    typeof record.entryPoint === "string" &&
    Array.isArray(record.files) &&
    record.files.every(isFileDraft)
  );
}

export function loadDraft(functionId: string): SourceDraft | undefined {
  try {
    const raw = window.localStorage.getItem(storageKey(functionId));
    if (raw === null) return undefined;
    const parsed: unknown = JSON.parse(raw);
    return isSourceDraft(parsed) ? parsed : undefined;
  } catch {
    return undefined;
  }
}

export function saveDraft(functionId: string, draft: SourceDraft): void {
  try {
    window.localStorage.setItem(storageKey(functionId), JSON.stringify(draft));
  } catch {
    // Quota or blocked storage: the draft is only a convenience.
  }
}

export function clearDraft(functionId: string): void {
  try {
    window.localStorage.removeItem(storageKey(functionId));
  } catch {
    // Nothing to clean up when storage is unavailable.
  }
}
