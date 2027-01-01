// Fails when a production bundle contains any mock code. Usage: node assert-no-mock-in-dist.mjs <dist dir>...
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";

const MARKERS = ["mockServiceWorker", "__minervaMock", "minerva-mock", "setupWorker", "mock-access-token"];

function* files(dir) {
  for (const name of readdirSync(dir)) {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) yield* files(path);
    else if (!path.endsWith(".map")) yield path;
  }
}

const dirs = process.argv.slice(2);
if (dirs.length === 0) {
  console.error("usage: assert-no-mock-in-dist.mjs <dist dir>...");
  process.exit(2);
}
let leaks = 0;
for (const dir of dirs) {
  for (const file of files(dir)) {
    const text = readFileSync(file, "utf8");
    for (const marker of MARKERS) {
      if (text.includes(marker)) {
        console.error(`LEAK: ${file} contains "${marker}"`);
        leaks++;
      }
    }
  }
}
if (leaks > 0) process.exit(1);
console.log(`ok: no mock code in ${dirs.join(", ")}`);
