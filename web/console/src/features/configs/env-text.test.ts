import { useTranslation } from "@minerva/i18n";
import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { parseEnvText as parse } from "./env-text";

// The test setup initializes i18n in English, so the messages below are the real ones.
function parseEnvText(text: string) {
  const { result } = renderHook(() => useTranslation());
  return parse(text, result.current.t);
}

describe("parseEnvText", () => {
  it("parses one NAME=VALUE per line, splitting on the first '='", () => {
    const result = parseEnvText("A=1\nURL=http://x?a=b");

    expect(result).toEqual({
      ok: true,
      pairs: [
        { name: "A", value: "1" },
        { name: "URL", value: "http://x?a=b" },
      ],
    });
  });

  it("skips blank lines and tolerates CRLF", () => {
    const result = parseEnvText("A=1\r\n\r\n  \r\nB=\r\n");

    expect(result).toEqual({
      ok: true,
      pairs: [
        { name: "A", value: "1" },
        { name: "B", value: "" },
      ],
    });
  });

  it("returns no pairs for empty text", () => {
    expect(parseEnvText("")).toEqual({ ok: true, pairs: [] });
  });

  it.each([
    ["a line without '='", "NOEQ", /line 1.*NAME=VALUE/],
    ["an empty name", "=x", /line 1.*NAME=VALUE/],
    ["a name starting with a digit", "A=1\n1BAD=x", /line 2.*1BAD/],
    ["a name with a dash", "A-B=1", /line 1.*A-B/],
    ["a repeated name", "A=1\nA=2", /line 2.*A.*more than once/],
  ])("rejects %s with the offending line number", (_label, text, message) => {
    const result = parseEnvText(text);

    expect(result.ok).toBe(false);
    if (!result.ok) expect(result.error).toMatch(message);
  });
});
