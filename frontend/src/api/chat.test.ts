import { afterEach, describe, expect, it, vi } from "vitest";

vi.stubGlobal("localStorage", { getItem: () => "t", setItem: () => {} });
vi.mock("./client", () => ({ default: {} }));

import { streamChat } from "./chat";

afterEach(() => vi.unstubAllGlobals());

describe("streamChat", () => {
  it("passes on the ids the turn is saved under", async () => {
    vi.stubGlobal("localStorage", { getItem: () => "t" });
    const events = [
      { type: "turn", data: { question_id: "q1", answer_id: "a1" } },
      { type: "stream", data: { content: "Seven days" } },
      { type: "complete", data: { done: true } },
    ];
    const body = events
      .map((e) => `event: message\ndata: ${JSON.stringify(e)}\n\n`)
      .join("");
    vi.stubGlobal("fetch", async () => new Response(body));
    const onTurn = vi.fn();
    const onStream = vi.fn();
    await new Promise<void>((resolve, reject) =>
      streamChat(
        "s1",
        { query: "q", knowledge_base_ids: [] },
        {
          onTurn,
          onStream,
          onReferences: () => {},
          onComplete: resolve,
          onError: reject,
        },
      ),
    );
    expect(onTurn).toHaveBeenCalledWith({ question_id: "q1", answer_id: "a1" });
    expect(onStream).toHaveBeenCalledWith("Seven days");
  });
});
