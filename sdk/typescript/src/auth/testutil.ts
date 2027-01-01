import type { FetchFn } from "./oauth.js";

export interface Call {
  url: string;
  body: string;
}

/** A fetch that replays canned responses and records requests. */
export function fakeFetch(responses: Array<{ status?: number; json?: unknown; text?: string } | Error>) {
  const calls: Call[] = [];
  const fn: FetchFn = async (input, init) => {
    calls.push({ url: String(input), body: String(init?.body ?? "") });
    const r = responses[Math.min(calls.length - 1, responses.length - 1)];
    if (r instanceof Error) throw r;
    return new Response(r.text ?? JSON.stringify(r.json ?? {}), { status: r.status ?? 200 });
  };
  return { fn, calls };
}
