import { describe, expect, test } from "vitest";
import css from "./styles.css?raw";

describe("prefers-reduced-motion", () => {
  test("disables animations and transitions for users who ask for reduced motion", () => {
    // Arrange
    const match = css.match(/@media \(prefers-reduced-motion: reduce\)\s*{([\s\S]*?)\n}\n/);

    // Act
    const block = match?.[1] ?? "";

    // Assert
    expect(match).not.toBeNull();
    expect(block).toMatch(/animation-duration:\s*0\.01ms\s*!important/);
    expect(block).toMatch(/animation-iteration-count:\s*1\s*!important/);
    expect(block).toMatch(/transition-duration:\s*0\.01ms\s*!important/);
    expect(block).toMatch(/scroll-behavior:\s*auto\s*!important/);
  });
});
