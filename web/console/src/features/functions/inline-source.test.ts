import { describe, expect, it } from "vitest";
import {
  INLINE_MAX_BYTES,
  INLINE_MAX_FILES,
  INLINE_RUNTIMES,
  RUNTIME_TEMPLATES,
  totalBytes,
  validateInlineFiles as validate,
} from "./inline-source";

// Messages are looked up by key; the stub keeps the key and its values so the tests can see which path is named.
const t = (key: string, options?: Record<string, unknown>): string => `${key} ${JSON.stringify(options ?? {})}`;
const validateInlineFiles = (files: Parameters<typeof validate>[0]): string[] => validate(files, t);

const file = (path: string, content = "x") => ({ path, content });

describe("RUNTIME_TEMPLATES", () => {
  it("offers nodejs, python and go", () => {
    expect([...INLINE_RUNTIMES]).toEqual(["nodejs", "python", "go"]);
    expect(Object.keys(RUNTIME_TEMPLATES).sort()).toEqual(["go", "nodejs", "python"]);
  });

  it.each(INLINE_RUNTIMES)("gives %s a starter that passes its own validation", (runtime) => {
    const template = RUNTIME_TEMPLATES[runtime];

    expect(template.entryPoint).not.toBe("");
    expect(template.files.length).toBeGreaterThan(0);
    expect(validateInlineFiles(template.files)).toEqual([]);
  });

  it("registers the entry point in the starter code", () => {
    const js = RUNTIME_TEMPLATES.nodejs.files.find((f) => f.path === "index.js");
    const py = RUNTIME_TEMPLATES.python.files.find((f) => f.path === "main.py");
    const go = RUNTIME_TEMPLATES.go.files.find((f) => f.path === "function.go");

    expect(js?.content).toContain(RUNTIME_TEMPLATES.nodejs.entryPoint);
    expect(py?.content).toContain(RUNTIME_TEMPLATES.python.entryPoint);
    expect(go?.content).toContain(`func ${RUNTIME_TEMPLATES.go.entryPoint}(`);
  });

  it("gives go a plain net/http starter with a go.mod and no go.sum", () => {
    const paths = RUNTIME_TEMPLATES.go.files.map((f) => f.path);

    expect(paths).toContain("go.mod");
    expect(paths).not.toContain("go.sum");
    expect(RUNTIME_TEMPLATES.go.files.find((f) => f.path === "function.go")?.content).not.toContain(
      "functions-framework",
    );
  });
});

describe("RUNTIME_TEMPLATES without the Functions Framework", () => {
  it.each(INLINE_RUNTIMES)("does not mention the Functions Framework in the %s starter", (runtime) => {
    const mentions = RUNTIME_TEMPLATES[runtime].files.filter((f) => /functions[-_]framework/i.test(f.content));

    expect(mentions).toEqual([]);
  });

  it("exports the node entry point as a plain function", () => {
    const js = RUNTIME_TEMPLATES.nodejs.files.find((f) => f.path === "index.js");

    expect(js?.content).toContain(`exports.${RUNTIME_TEMPLATES.nodejs.entryPoint} =`);
  });
});

describe("totalBytes", () => {
  it("counts UTF-8 bytes, not characters", () => {
    expect(totalBytes([file("a", "abc"), file("b", "こ")])).toBe(6);
  });
});

describe("validateInlineFiles", () => {
  it("accepts files at the limits", () => {
    const sixteen = Array.from({ length: INLINE_MAX_FILES }, (_, i) =>
      file(`d/f${i}.js`, "a".repeat(INLINE_MAX_BYTES / INLINE_MAX_FILES)),
    );

    expect(validateInlineFiles(sixteen)).toEqual([]);
    expect(validateInlineFiles([file("a".repeat(128))])).toEqual([]);
    expect(validateInlineFiles([file(".gcloudignore"), file("a..b/c.js"), file("empty.txt", "")])).toEqual([]);
  });

  it.each([
    ["no files", []],
    ["seventeen files", Array.from({ length: INLINE_MAX_FILES + 1 }, (_, i) => file(`f${i}.js`))],
    ["a total above 64 KiB", [file("a", "a".repeat(33 * 1024)), file("b", "a".repeat(33 * 1024))]],
    ["multibyte content that exceeds 64 KiB in bytes", [file("a", "こ".repeat(INLINE_MAX_BYTES / 3 + 1))]],
    ["an empty path", [file("")]],
    ["a path above 128 characters", [file("a".repeat(129))]],
    ["a parent directory element", [file("../x.js")]],
    ["a parent directory in the middle", [file("a/../x.js")]],
    ["a leading slash", [file("/etc/passwd")]],
    ["a backslash", [file("a\\b.js")]],
    ["a dot element", [file("./a.js")]],
    ["an empty element", [file("a//b.js")]],
    ["a trailing slash", [file("a/")]],
    ["an element starting with two dots", [file("..hidden/a.js")]],
    ["a duplicate path", [file("a.js"), file("a.js")]],
    ["a file that is also a directory", [file("a"), file("a/b.js")]],
    ["a NUL in the content", [file("a.js", "a\0b")]],
    ["a NUL in the path", [file("a\0.js")]],
  ])("rejects %s", (_name, files) => {
    expect(validateInlineFiles(files).length).toBeGreaterThan(0);
  });

  it("names the offending path so the editor can point at it", () => {
    const messages = validateInlineFiles([file("ok.js"), file("../bad.js")]);

    expect(messages.join(" ")).toContain("../bad.js");
  });
});
