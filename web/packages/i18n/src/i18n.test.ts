import i18next from "i18next";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { detectLocale, initializeI18n, LOCALE_STORAGE_KEY, setLocale } from "./index";

beforeAll(() => initializeI18n());
beforeEach(() => {
  localStorage.clear();
});
afterEach(async () => {
  await setLocale("en");
});

describe("detectLocale", () => {
  it("prefers the stored locale", () => {
    localStorage.setItem(LOCALE_STORAGE_KEY, "ja");
    expect(detectLocale(["en-US"])).toBe("ja");
  });
  it("matches the browser language by primary subtag", () => {
    expect(detectLocale(["ja-JP", "en"])).toBe("ja");
  });
  it("falls back to en for unsupported languages", () => {
    expect(detectLocale(["fr-FR"])).toBe("en");
  });
  it("ignores an unsupported stored value", () => {
    localStorage.setItem(LOCALE_STORAGE_KEY, "xx");
    expect(detectLocale(["ja"])).toBe("ja");
  });
  it("falls back to en when storage throws", () => {
    const spy = vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    expect(detectLocale([])).toBe("en");
    spy.mockRestore();
  });
});

describe("setLocale", () => {
  it("switches translations, persists, and updates <html lang>", async () => {
    await setLocale("ja");
    expect(i18next.t("common.loading")).toBe("読み込み中...");
    expect(localStorage.getItem(LOCALE_STORAGE_KEY)).toBe("ja");
    expect(document.documentElement.lang).toBe("ja");
  });
});

describe("plural forms", () => {
  it.each([
    ["projectList.environmentCount", 1, "1 environment"],
    ["projectList.environmentCount", 0, "0 environments"],
    ["projectList.environmentCount", 3, "3 environments"],
    ["pubsub.topics.days", 1, "1 day"],
    ["pubsub.topics.days", 7, "7 days"],
    ["storage.browser.uploadedCount", 1, "Uploaded 1 file"],
    ["storage.browser.uploadedCount", 2, "Uploaded 2 files"],
    ["graph.moreRoles", 1, "1 more role — click the node to see all"],
  ])("renders %s with count %i in English", (key, count, expected) => {
    expect(i18next.t(key, { count })).toBe(expected);
  });

  it("renders the single Japanese form for every count", async () => {
    await setLocale("ja");
    expect(i18next.t("projectList.environmentCount", { count: 1 })).toBe("Environment 1件");
    expect(i18next.t("projectList.environmentCount", { count: 5 })).toBe("Environment 5件");
  });
});
