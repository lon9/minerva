import { ActorType, Outcome } from "@minerva/api-client";
import { render } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { AuditFilterForm } from "./audit-filters";
import type { AuditFilters } from "./audit-model";

const EMPTY: AuditFilters = {
  actorId: "",
  actorType: ActorType.UNSPECIFIED,
  action: "",
  resourceType: "",
  resourceId: "",
  outcome: Outcome.UNSPECIFIED,
  from: "",
  to: "",
  operatorOnly: false,
};

function secondary(container: HTMLElement): HTMLDetailsElement {
  const details = container.querySelector("details");
  if (!details) throw new Error("no details element");
  return details;
}

describe("AuditFilterForm", () => {
  it("always shows the period and outcome and folds the rest away", () => {
    const { container } = render(<AuditFilterForm filters={EMPTY} onChange={vi.fn()} />);

    const folded = secondary(container);
    expect(folded.open).toBe(false);
    expect(folded.querySelector('input[type="date"]')).toBeNull();
    expect(container.querySelectorAll('input[type="date"]')).toHaveLength(2);
    expect(folded.querySelectorAll("input[type=text]").length).toBe(4);
  });

  it("opens the folded filters when one of them is active, so a hidden filter never narrows the list silently", () => {
    const { container } = render(<AuditFilterForm filters={{ ...EMPTY, resourceType: "build" }} onChange={vi.fn()} />);

    expect(secondary(container).open).toBe(true);
  });

  it("keeps the folded filters closed when only the always-visible ones are active", () => {
    const { container } = render(
      <AuditFilterForm filters={{ ...EMPTY, outcome: Outcome.DENIED, from: "2026-11-01" }} onChange={vi.fn()} />,
    );

    expect(secondary(container).open).toBe(false);
  });
});
