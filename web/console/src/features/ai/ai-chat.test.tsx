import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, ChatRole } from "@minerva/api-client";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { AiChat } from "./ai-chat";

type Ev = { event: { case: string; value: unknown } };

const toolCall = (tool: string): Ev => ({ event: { case: "toolCall", value: { tool } } });
const toolResult = (tool: string, isError = false): Ev => ({ event: { case: "toolResult", value: { tool, isError } } });
const done = (text: string): Ev => ({ event: { case: "done", value: { text, inputTokens: 1n, outputTokens: 1n } } });

async function* stream(events: Ev[], failWith?: Error): AsyncGenerator<Ev> {
  for (const e of events) yield e;
  if (failWith) throw failWith;
}

function clientsWith(chat: ReturnType<typeof vi.fn>): ApiClients {
  return { ai: { chat } } as unknown as ApiClients;
}

describe("AiChat", () => {
  it("sends the question with the project and shows the final answer", async () => {
    const chat = vi
      .fn()
      .mockReturnValue(
        stream([toolCall("build_list_builds"), toolResult("build_list_builds"), done("Two builds failed.")]),
      );
    renderFeature(<AiChat apiClients={clientsWith(chat)} projectId="project-1" />);

    await userEvent.type(screen.getByRole("textbox"), "What failed?");
    await userEvent.click(screen.getByRole("button", { name: "Send" }));

    expect(await screen.findByText("Two builds failed.")).toBeTruthy();
    expect(screen.getByText("What failed?")).toBeTruthy();
    expect(chat.mock.calls[0][0]).toEqual({
      projectId: "project-1",
      messages: [{ role: ChatRole.USER, text: "What failed?" }],
    });
  });

  it("shows which tools were used without their arguments or output", async () => {
    const chat = vi
      .fn()
      .mockReturnValue(stream([toolCall("build_list_builds"), toolResult("build_list_builds", true), done("ok")]));
    renderFeature(<AiChat apiClients={clientsWith(chat)} projectId="project-1" />);

    await userEvent.type(screen.getByRole("textbox"), "q");
    await userEvent.click(screen.getByRole("button", { name: "Send" }));

    expect(await screen.findByText(/build_list_builds/)).toBeTruthy();
  });

  it("carries earlier turns as history in the next question", async () => {
    const chat = vi
      .fn()
      .mockReturnValueOnce(stream([done("first answer")]))
      .mockReturnValueOnce(stream([done("second answer")]));
    renderFeature(<AiChat apiClients={clientsWith(chat)} projectId="project-1" />);

    await userEvent.type(screen.getByRole("textbox"), "one");
    await userEvent.click(screen.getByRole("button", { name: "Send" }));
    await screen.findByText("first answer");
    await userEvent.type(screen.getByRole("textbox"), "two");
    await userEvent.click(screen.getByRole("button", { name: "Send" }));
    await screen.findByText("second answer");

    expect(chat.mock.calls[1][0].messages).toEqual([
      { role: ChatRole.USER, text: "one" },
      { role: ChatRole.ASSISTANT, text: "first answer" },
      { role: ChatRole.USER, text: "two" },
    ]);
  });

  it("does not send an empty question", async () => {
    const chat = vi.fn();
    renderFeature(<AiChat apiClients={clientsWith(chat)} projectId="project-1" />);

    await userEvent.type(screen.getByRole("textbox"), "   ");

    expect((screen.getByRole("button", { name: "Send" }) as HTMLButtonElement).disabled).toBe(true);
    expect(chat).not.toHaveBeenCalled();
  });

  it("reports a failed turn and leaves it out of the history", async () => {
    const chat = vi
      .fn()
      .mockReturnValueOnce(stream([], new ConnectError("boom", Code.Unavailable)))
      .mockReturnValueOnce(stream([done("fine")]));
    renderFeature(<AiChat apiClients={clientsWith(chat)} projectId="project-1" />);

    await userEvent.type(screen.getByRole("textbox"), "bad");
    await userEvent.click(screen.getByRole("button", { name: "Send" }));
    expect((await screen.findByRole("alert")).textContent).toContain("boom");

    await userEvent.type(screen.getByRole("textbox"), "good");
    await userEvent.click(screen.getByRole("button", { name: "Send" }));
    await screen.findByText("fine");

    expect(chat.mock.calls[1][0].messages).toEqual([{ role: ChatRole.USER, text: "good" }]);
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
  });
});
