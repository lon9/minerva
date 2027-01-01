import { describe, expect, test } from "vitest";
import { parseEndpoint } from "./endpoint.js";

describe("parseEndpoint", () => {
  test.each([
    ["https://api.example.com", "https://api.example.com:443", true],
    ["https://api.example.com:8443", "https://api.example.com:8443", true],
    ["http://127.0.0.1:8000", "http://127.0.0.1:8000", false],
    ["http://127.0.0.1:8000/", "http://127.0.0.1:8000", false],
    ["localhost:8000", "http://localhost:8000", false],
  ])("%s -> %s", (input, baseUrl, tls) => {
    expect(parseEndpoint(input)).toEqual({ baseUrl, tls });
  });

  test.each(["https://user@host", "https://host/path", "https://host?x=1", "https://host#frag", "https://", ""])(
    "rejects %j",
    (input) => {
      expect(() => parseEndpoint(input)).toThrow();
    },
  );
});
