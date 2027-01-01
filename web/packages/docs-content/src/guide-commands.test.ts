import { existsSync, readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

// Every `minerva ...` command written in a handwritten guide must name a
// command, and flags, that the generated CLI reference (cli/cmd/minerva-docgen)
// knows. A guide that drifts from the CLI fails here.

const root = path.dirname(fileURLToPath(import.meta.url));
const contentDir = path.join(root, "..", "content");
const cliDir = path.join(root, "..", "generated", "cli");

/** Commands from the ```sh blocks, with backslash continuations joined. */
function commandsIn(markdown: string): string[] {
  const out: string[] = [];
  for (const block of markdown.matchAll(/```sh\n([\s\S]*?)```/g)) {
    const joined = block[1].replace(/\\\n\s*/g, " ");
    for (const raw of joined.split("\n")) {
      const line = raw.trim();
      if (/^minerva\s/.test(line)) out.push(line);
    }
  }
  return out;
}

interface Resolved {
  file: string | null;
  words: number;
  flags: string[];
}

function resolve(command: string): Resolved {
  const tokens = command.split(/\s+/).slice(1);
  const words: string[] = [];
  for (const t of tokens) {
    if (t.startsWith("-") || t.startsWith("<") || t.startsWith("#")) break;
    words.push(t);
  }
  let file: string | null = null;
  let matched = 0;
  for (let n = words.length; n >= 0; n--) {
    const name = `${["minerva", ...words.slice(0, n)].join("_")}.md`;
    if (existsSync(path.join(cliDir, name))) {
      file = name;
      matched = n;
      break;
    }
  }
  const flags = tokens.filter((t) => t.startsWith("--")).map((t) => t.replace(/^(--[a-z0-9-]+).*$/, "$1"));
  return { file, words: words.length - matched, flags };
}

const guides = readdirSync(contentDir).filter((f) => f.endsWith(".md"));

describe("commands in handwritten guides", () => {
  for (const guide of guides) {
    const commands = commandsIn(readFileSync(path.join(contentDir, guide), "utf8"));
    for (const command of commands) {
      it(`${guide}: ${command.slice(0, 80)}`, () => {
        const { file, flags } = resolve(command);
        expect(file, `no CLI command matches: ${command}`).not.toBeNull();
        const doc = readFileSync(path.join(cliDir, file as string), "utf8");
        for (const flag of flags) {
          expect(doc, `${file} has no ${flag}`).toContain(`${flag} `);
        }
      });
    }
  }

  it("finds the first-deployment commands in the tenant guide", () => {
    const body = readFileSync(path.join(contentDir, "getting-started-tenant.md"), "utf8");
    expect(commandsIn(body).length).toBeGreaterThan(10);
  });

  it("leaves a non-existent subcommand unmatched", () => {
    // `application` (singular) is not a command; only the root matches and
    // one word is left over.
    const r = resolve("minerva application create --name x");
    expect(r.file).toBe("minerva.md");
    expect(r.words).toBe(2);
  });
});
