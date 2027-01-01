// Inline function source (ADR-0114): the limits, per-runtime starters and the
// checks the editor runs before it calls DeployFunction. The rules mirror the
// server's (services/build/validation_inline.go), which stays authoritative;
// checking here only saves a round trip and names the file at fault.

import type { Translate } from "../configs/env-text";

export const INLINE_MAX_FILES = 16;
export const INLINE_MAX_BYTES = 64 * 1024;
export const INLINE_MAX_PATH = 128;

export interface InlineFileDraft {
  path: string;
  content: string;
}

// None of the starters depends on the Functions Framework: the Buildpacks
// inject it for Node.js and Python, and the Go starter is a plain net/http
// handler (the Framework's go.sum of about 170 KB would not fit
// INLINE_MAX_BYTES), so it needs no go.sum.
export const INLINE_RUNTIMES = ["nodejs", "python", "go"] as const;
export type InlineRuntime = (typeof INLINE_RUNTIMES)[number];

export interface RuntimeTemplate {
  entryPoint: string;
  files: InlineFileDraft[];
}

export const RUNTIME_TEMPLATES: Record<InlineRuntime, RuntimeTemplate> = {
  nodejs: {
    entryPoint: "helloHttp",
    files: [
      {
        path: "index.js",
        content: `exports.helloHttp = (req, res) => {
  res.send("Hello, World!");
};
`,
      },
      {
        path: "package.json",
        content: `{
  "name": "function",
  "version": "1.0.0",
  "main": "index.js"
}
`,
      },
    ],
  },
  python: {
    entryPoint: "hello_http",
    files: [
      {
        path: "main.py",
        content: `def hello_http(request):
    return "Hello, World!"
`,
      },
      { path: "requirements.txt", content: "# Add your dependencies here.\n" },
    ],
  },
  go: {
    entryPoint: "Hello",
    files: [
      {
        path: "function.go",
        content: `package function

import (
	"fmt"
	"net/http"
)

func Hello(w http.ResponseWriter, r *http.Request) {
	fmt.Fprint(w, "Hello, World!")
}
`,
      },
      { path: "go.mod", content: "module example.com/function\n\ngo 1.23\n" },
    ],
  },
};

const encoder = new TextEncoder();

export function totalBytes(files: readonly InlineFileDraft[]): number {
  return files.reduce((sum, f) => sum + encoder.encode(f.content).length, 0);
}

function pathProblem(path: string, t: Translate): string | undefined {
  if (path === "" || path.length > INLINE_MAX_PATH) {
    return t("functions.source.problems.pathLength", { path, max: INLINE_MAX_PATH });
  }
  if (path.includes("\\") || path.includes("\0")) {
    return t("functions.source.problems.pathCharacters", { path });
  }
  // A ConfigMap volume refuses an item path that starts with "..", so no element may.
  if (path.split("/").some((part) => part === "" || part === "." || part.startsWith(".."))) {
    return t("functions.source.problems.pathNotRelative", { path });
  }
  return undefined;
}

// Returns one message per problem; empty means the files can be deployed.
export function validateInlineFiles(files: readonly InlineFileDraft[], t: Translate): string[] {
  const messages: string[] = [];
  if (files.length === 0) {
    return [t("functions.source.problems.noFiles")];
  }
  if (files.length > INLINE_MAX_FILES) {
    messages.push(t("functions.source.problems.tooManyFiles", { max: INLINE_MAX_FILES }));
  }
  const seen = new Set<string>();
  for (const f of files) {
    const problem = pathProblem(f.path, t);
    if (problem) messages.push(problem);
    if (seen.has(f.path)) messages.push(t("functions.source.problems.duplicatePath", { path: f.path }));
    seen.add(f.path);
    if (f.content.includes("\0")) messages.push(t("functions.source.problems.binaryContent", { path: f.path }));
  }
  for (const f of files) {
    // "a" and "a/b.js" cannot both be written out.
    let slash = f.path.indexOf("/");
    while (slash !== -1) {
      const parent = f.path.slice(0, slash);
      if (seen.has(parent)) messages.push(t("functions.source.problems.fileAndDirectory", { path: parent }));
      slash = f.path.indexOf("/", slash + 1);
    }
  }
  if (totalBytes(files) > INLINE_MAX_BYTES) {
    messages.push(t("functions.source.problems.tooLarge", { kib: INLINE_MAX_BYTES / 1024 }));
  }
  return messages;
}
