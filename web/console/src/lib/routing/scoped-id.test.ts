import { describe, expect, it } from "vitest";
import { formatScopedParam, nameFromScopedParam, parseScopedParam } from "./scoped-id";

const ID = "0b9f3a3e-6c1d-4c53-9a8e-2f6f4f0e7d11";

describe("formatScopedParam", () => {
  it("joins the name and the full id", () => {
    expect(formatScopedParam("acme", ID)).toBe(`acme-${ID}`);
  });

  it("replaces characters that are unsafe in a path segment", () => {
    expect(formatScopedParam("My App/Prod", ID)).toBe(`My-App-Prod-${ID}`);
  });

  it("collapses repeated separators and trims them", () => {
    expect(formatScopedParam("  a  /  b  ", ID)).toBe(`a-b-${ID}`);
  });

  it("falls back to the bare id when the name has nothing usable", () => {
    expect(formatScopedParam("///", ID)).toBe(ID);
    expect(formatScopedParam("", ID)).toBe(ID);
  });
});

describe("parseScopedParam", () => {
  it("extracts the trailing id", () => {
    expect(parseScopedParam(`acme-${ID}`)).toBe(ID);
  });

  it("accepts a bare id", () => {
    expect(parseScopedParam(ID)).toBe(ID);
  });

  it("keeps names that themselves contain dashes and uuid-like prefixes", () => {
    expect(parseScopedParam(`my-cool-app-${ID}`)).toBe(ID);
  });

  it("lowercases the id so a pasted upper-case link still resolves", () => {
    expect(parseScopedParam(`acme-${ID.toUpperCase()}`)).toBe(ID);
  });

  it("returns null when the segment does not end in an id", () => {
    expect(parseScopedParam("acme")).toBeNull();
    expect(parseScopedParam(`${ID}-acme`)).toBeNull();
    expect(parseScopedParam("")).toBeNull();
    expect(parseScopedParam(undefined)).toBeNull();
  });

  it("extracts workload ids such as fn-<10 chars> (pkg/workloadid)", () => {
    expect(parseScopedParam("sample-fn-uxq7hh847n")).toBe("fn-uxq7hh847n");
    expect(parseScopedParam("web-app-0123456789")).toBe("app-0123456789");
    expect(parseScopedParam("app-0123456789")).toBe("app-0123456789");
  });

  it("extracts a KVStore id such as kv-<10 chars> (pkg/workloadid)", () => {
    expect(parseScopedParam("Session-cache-kv-l072wo5g0t")).toBe("kv-l072wo5g0t");
    expect(parseScopedParam("kv-l072wo5g0t")).toBe("kv-l072wo5g0t");
  });

  it("does not take a workload id with the wrong suffix length", () => {
    expect(parseScopedParam("sample-fn-uxq7hh847")).toBeNull();
    expect(parseScopedParam("sample-fn-uxq7hh847nn")).toBeNull();
  });

  it("does not take an id glued to the name without a separator", () => {
    expect(parseScopedParam(`acme${ID}`)).toBeNull();
  });
});

describe("nameFromScopedParam", () => {
  it("returns the readable part of the segment", () => {
    expect(nameFromScopedParam(`my-cool-app-${ID}`)).toBe("my-cool-app");
  });

  it("returns the readable part before a workload id", () => {
    expect(nameFromScopedParam("sample-fn-uxq7hh847n")).toBe("sample");
  });

  it("is empty for a bare id or a segment without one", () => {
    expect(nameFromScopedParam(ID)).toBe("");
    expect(nameFromScopedParam("acme")).toBe("");
    expect(nameFromScopedParam(undefined)).toBe("");
  });
});
