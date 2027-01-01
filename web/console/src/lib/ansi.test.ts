import { describe, expect, test } from "vitest";
import { stripAnsi } from "./ansi";

const ESC = "\u001b";

describe("stripAnsi", () => {
  test("removes colour and cursor sequences and keeps the text", () => {
    expect(stripAnsi(`${ESC}[31;1mERROR: ${ESC}[0mfailed ${ESC}[2K[step 1]`)).toBe("ERROR: failed [step 1]");
  });

  test("leaves a line without sequences as it is", () => {
    expect(stripAnsi("items[0m] = 1")).toBe("items[0m] = 1");
  });
});
