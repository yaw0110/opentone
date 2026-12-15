import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearToasts, dismissToast, pauseToast, resumeToast, toast, toasts, TOAST_MS } from "./toast";

const ids = () => toasts.value.map((t) => t.id);

beforeEach(() => {
  vi.useFakeTimers();
  clearToasts();
});
afterEach(() => {
  clearToasts();
  vi.useRealTimers();
});

describe("toast timing", () => {
  it("plain toasts go after the normal time, ones with a button and errors later", () => {
    const plain = toast("a");
    const undo = toast("b", { actions: [{ label: "撤销", run: () => {} }] });
    const err = toast("c", { kind: "error" });
    vi.advanceTimersByTime(TOAST_MS.normal);
    expect(ids()).toEqual([undo, err]);
    expect(plain).toBeLessThan(undo);
    vi.advanceTimersByTime(TOAST_MS.action - TOAST_MS.normal);
    expect(ids()).toEqual([]);
  });

  it("keeps an explicit ms", () => {
    toast("short", { ms: 2000 });
    vi.advanceTimersByTime(1999);
    expect(toasts.value).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(toasts.value).toHaveLength(0);
  });

  it("never times out a sticky toast", () => {
    toast("stays", { kind: "error", sticky: true });
    vi.advanceTimersByTime(TOAST_MS.error * 10);
    expect(toasts.value).toHaveLength(1);
  });

  it("pauses while hovered and gives a short countdown after", () => {
    const id = toast("a");
    vi.advanceTimersByTime(4000);
    pauseToast(id);
    vi.advanceTimersByTime(60_000);
    expect(ids()).toEqual([id]);
    resumeToast(id);
    vi.advanceTimersByTime(TOAST_MS.resume - 1);
    expect(ids()).toEqual([id]);
    vi.advanceTimersByTime(1);
    expect(ids()).toEqual([]);
  });

  it("resuming a sticky toast does not start a countdown", () => {
    const id = toast("stays", { sticky: true });
    pauseToast(id);
    resumeToast(id);
    vi.advanceTimersByTime(60_000);
    expect(ids()).toEqual([id]);
  });

  it("resume without a pause changes nothing", () => {
    const id = toast("a");
    vi.advanceTimersByTime(1000);
    resumeToast(id);
    vi.advanceTimersByTime(TOAST_MS.normal - 1001);
    expect(ids()).toEqual([id]);
  });
});

describe("clearing", () => {
  it("全部清除 removes every toast, sticky ones too, and their timers", () => {
    toast("a");
    toast("b", { sticky: true });
    toast("c", { kind: "error" });
    clearToasts();
    expect(toasts.value).toEqual([]);
    const id = toast("d");
    vi.advanceTimersByTime(TOAST_MS.normal - 1);
    expect(ids()).toEqual([id]);
  });

  it("closing a toast never runs its action", () => {
    const run = vi.fn();
    const id = toast("已删除", { actions: [{ label: "撤销", run }] });
    dismissToast(id);
    clearToasts();
    vi.runAllTimers();
    expect(run).not.toHaveBeenCalled();
  });

  it("keeps the newest when very many pile up", () => {
    for (let i = 0; i < 40; i++) toast(`t${i}`, { sticky: true });
    expect(toasts.value).toHaveLength(30);
    expect(toasts.value.at(-1)?.message).toBe("t39");
  });
});
