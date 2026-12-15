import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { approvalSender, type SendState } from "./approvalSend";

describe("approval card answer (F9)", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  function make(send: (allow: boolean) => Promise<void>, pending = { v: true }) {
    const seen: SendState[] = [];
    const s = approvalSender({ send, stillPending: () => pending.v, onChange: (x) => seen.push(x) });
    return { s, seen, pending };
  }

  it("a failed POST brings the buttons back with a retry note", async () => {
    const { s } = make(() => Promise.reject(new Error("net")));
    await s.answer(true);
    expect(s.state).toEqual({ sent: "", failed: true });
  });

  it("no result within 10 s: buttons come back", async () => {
    const { s } = make(() => Promise.resolve());
    await s.answer(true);
    expect(s.state.sent).toBe("allow");
    vi.advanceTimersByTime(9_999);
    expect(s.state.sent).toBe("allow");
    vi.advanceTimersByTime(1);
    expect(s.state).toEqual({ sent: "", failed: true });
    // and a retry works
    await s.answer(false);
    expect(s.state).toEqual({ sent: "deny", failed: false });
  });

  it("an answer that arrives in time keeps the card settled", async () => {
    const { s, pending } = make(() => Promise.resolve());
    await s.answer(true);
    pending.v = false;
    s.settled();
    vi.advanceTimersByTime(20_000);
    expect(s.state).toEqual({ sent: "allow", failed: false });
  });

  it("a second click while sending is ignored", async () => {
    const send = vi.fn(() => Promise.resolve());
    const { s } = make(send);
    await s.answer(true);
    await s.answer(false);
    expect(send).toHaveBeenCalledTimes(1);
  });
});
