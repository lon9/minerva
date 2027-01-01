import { Code, ConnectError } from "@connectrpc/connect";
import type { ApiClients } from "@minerva/api-client";
import { screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { AiUsage } from "./ai-usage";

const day = (iso: string, feature: string, input: number, output: number, requests: number) => ({
  dayStartTime: { seconds: BigInt(Date.parse(iso) / 1000), nanos: 0 },
  feature,
  inputTokens: BigInt(input),
  outputTokens: BigInt(output),
  requests: BigInt(requests),
});

function clientsWith(getAiUsage: ReturnType<typeof vi.fn>): ApiClients {
  return { ai: { getAiUsage } } as unknown as ApiClients;
}

describe("AiUsage", () => {
  it("asks for the project's recent usage", async () => {
    const getAiUsage = vi.fn().mockResolvedValue({ days: [] });
    renderFeature(<AiUsage apiClients={clientsWith(getAiUsage)} projectId="project-1" />);

    await screen.findByText("No AI usage in the last 30 days");
    expect(getAiUsage).toHaveBeenCalledWith({ projectId: "project-1", days: 30 });
  });

  it("lists each day and feature with token counts and requests", async () => {
    const getAiUsage = vi.fn().mockResolvedValue({
      days: [
        day("2026-10-30T00:00:00Z", "analyze_failure", 1200, 300, 2),
        day("2026-10-31T00:00:00Z", "analyze_failure", 5000, 700, 1),
      ],
    });
    renderFeature(<AiUsage apiClients={clientsWith(getAiUsage)} projectId="project-1" />);

    const rows = await screen.findAllByRole("row");
    // header + 2 data rows
    expect(rows).toHaveLength(3);
    const last = within(rows[2]);
    expect(last.getByText("analyze_failure")).toBeTruthy();
    expect(last.getByText("5,000")).toBeTruthy();
    expect(last.getByText("700")).toBeTruthy();
  });

  it("totals the tokens across the period", async () => {
    const getAiUsage = vi.fn().mockResolvedValue({
      days: [
        day("2026-10-30T00:00:00Z", "analyze_failure", 1000, 200, 1),
        day("2026-10-31T00:00:00Z", "analyze_failure", 2000, 300, 1),
      ],
    });
    renderFeature(<AiUsage apiClients={clientsWith(getAiUsage)} projectId="project-1" />);

    expect(await screen.findByText("Total: 3,500 tokens in 2 requests")).toBeTruthy();
  });

  it("explains the missing permission instead of an error when usage cannot be read", async () => {
    const getAiUsage = vi.fn().mockRejectedValue(new ConnectError("denied", Code.PermissionDenied));
    renderFeature(<AiUsage apiClients={clientsWith(getAiUsage)} projectId="project-1" />);

    expect(await screen.findByText("You do not have permission to view AI usage")).toBeTruthy();
  });

  it("offers a retry when loading fails for another reason", async () => {
    const getAiUsage = vi.fn().mockRejectedValue(new ConnectError("boom", Code.Unavailable));
    renderFeature(<AiUsage apiClients={clientsWith(getAiUsage)} projectId="project-1" />);

    expect(await screen.findByText("Could not load AI usage")).toBeTruthy();
  });
});
