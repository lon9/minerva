import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { BrandLogo } from "./brand-logo";

describe("BrandLogo", () => {
  it("is hidden from assistive tech because the product name sits next to it", () => {
    const { container } = render(<BrandLogo />);

    const svg = container.querySelector("svg");
    expect(svg?.getAttribute("aria-hidden")).toBe("true");
    expect(svg?.getAttribute("focusable")).toBe("false");
  });

  it("draws two eyes with pupils and two ear tufts", () => {
    const { container } = render(<BrandLogo />);

    expect(container.querySelectorAll("circle")).toHaveLength(4);
    expect(container.querySelectorAll("path")).toHaveLength(1);
  });

  it("uses the primary tile for the tenant variant", () => {
    const { container } = render(<BrandLogo />);

    expect(container.querySelector("rect")?.getAttribute("class")).toContain("fill-primary");
  });

  it("uses a neutral tile for the operator variant so the two consoles are distinguishable", () => {
    const { container } = render(<BrandLogo variant="operator" />);

    const tile = container.querySelector("rect")?.getAttribute("class");
    expect(tile).toContain("fill-foreground");
    expect(tile).not.toContain("fill-primary");
  });

  it("forwards className to the svg for sizing", () => {
    const { container } = render(<BrandLogo className="size-7" />);

    expect(container.querySelector("svg")?.getAttribute("class")).toContain("size-7");
  });
});
