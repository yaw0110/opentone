import { afterEach, describe, expect, it, vi } from "vitest";
import { debouncedSaver, withRetry } from "./saver";

afterEach(() => vi.useRealTimers());

describe("debouncedSaver", () => {
  it("coalesces a burst into one save of the latest value", async () => {
    vi.useFakeTimers();
    let value = 0;
    const sent: number[] = [];
    const s = debouncedSaver(async () => void sent.push(value), 100);
    for (value = 1; value <= 3; value++) s.schedule();
    value = 3;
    await vi.advanceTimersByTimeAsync(150);
    expect(sent).toEqual([3]);
  });

  it("keeps saves in order and retries after a failure", async () => {
    const log: string[] = [];
    let fail = true;
    let release!: () => void;
    const s = debouncedSaver(async () => {
      if (fail) {
        fail = false;
        log.push("fail");
        throw new Error("down");
      }
      log.push("start");
      await new Promise<void>((r) => (release = r));
      log.push("end");
    });
    s.schedule();
    await s.flush();
    expect(log).toEqual(["fail"]);
    s.schedule();
    const first = s.flush();
    s.schedule();
    const second = s.flush();
    await Promise.resolve();
    release();
    await first;
    await new Promise((r) => setTimeout(r, 0));
    release();
    await second;
    expect(log).toEqual(["fail", "start", "end", "start", "end"]);
  });
});

describe("withRetry", () => {
  it("retries until success, then gives up after the last attempt", async () => {
    let n = 0;
    await expect(withRetry(async () => (++n < 3 ? Promise.reject(new Error("x")) : n), 5, 0)).resolves.toBe(3);
    await expect(withRetry(async () => Promise.reject(new Error("never")), 2, 0)).rejects.toThrow("never");
  });
});
