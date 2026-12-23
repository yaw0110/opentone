import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { effectScope, nextTick, ref, type EffectScope } from "vue";
import { coverProxyUrl, setSidecar } from "../api";
import { MAX_PROXIED, SLOW_MS, useCover } from "./cover";

let scopes: EffectScope[] = [];
let n = 0;
/** A host no other test has marked slow. */
const fresh = () => `https://h${++n}.example/a.jpg`;
function mount(src: string, visible = true) {
  const s = ref(src);
  const near = ref(visible);
  const scope = effectScope();
  scopes.push(scope);
  const c = scope.run(() => useCover(() => s.value, near))!;
  return { s, near, scope, ...c };
}

describe("useCover", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    setSidecar("http://127.0.0.1:18765", "dev");
  });
  afterEach(() => {
    scopes.forEach((x) => x.stop());
    scopes = [];
    vi.useRealTimers();
  });

  it("shows the next song's cover after a broken one", async () => {
    const c = mount(fresh());
    c.onError(); // direct
    c.onError(); // through the sidecar
    expect(c.show.value).toBe(false);
    const next = fresh();
    c.s.value = next;
    await nextTick();
    expect(c.show.value).toBe(true);
    expect(c.url.value).toBe(next);
  });

  it("tries the sidecar when the direct load fails or hangs, and starts there for that host afterwards", () => {
    const failed = fresh();
    const a = mount(failed);
    a.onError();
    expect(a.url.value).toBe(coverProxyUrl(failed));
    a.onLoad();

    const slow = fresh();
    const b = mount(slow);
    expect(b.url.value).toBe(slow);
    vi.advanceTimersByTime(SLOW_MS);
    expect(b.url.value).toBe(coverProxyUrl(slow));
    b.onLoad();
    expect(mount(slow).url.value).toBe(coverProxyUrl(slow));
  });

  it("goes back to a slow direct address when the sidecar cannot fetch it", () => {
    const src = fresh();
    const c = mount(src);
    vi.advanceTimersByTime(SLOW_MS);
    c.onError();
    expect(c.url.value).toBe(src);
    vi.advanceTimersByTime(SLOW_MS * 4);
    expect(c.url.value).toBe(src);
    c.onError();
    expect(c.show.value).toBe(false);
  });

  it("leaves a loaded cover alone and does not start before it is near the screen", async () => {
    const src = fresh();
    const c = mount(src, false);
    vi.advanceTimersByTime(SLOW_MS * 2);
    expect(c.show.value).toBe(true);
    expect(c.url.value).toBe("");
    c.near.value = true;
    await nextTick();
    expect(c.url.value).toBe(src);
    c.onLoad();
    vi.advanceTimersByTime(SLOW_MS * 2);
    expect(c.url.value).toBe(src);
  });

  it("loads a few covers at a time through the sidecar and frees the slot of an unmounted one", () => {
    const all = Array.from({ length: MAX_PROXIED + 2 }, (_, i) => mount(`http://plain.example/${i}.jpg`));
    const started = () => all.filter((c) => c.url.value).length;
    expect(started()).toBe(MAX_PROXIED);
    all.at(-1)!.scope.stop(); // still waiting: must not take a slot later
    all[0].onLoad();
    expect(started()).toBe(MAX_PROXIED + 1);
    all[1].scope.stop();
    expect(started()).toBe(MAX_PROXIED + 1);
  });

  it("gives up on a local cover that cannot be read", () => {
    const c = mount("otlocal:cover/ab12");
    expect(c.url.value).toContain("/api/local/cover/ab12");
    c.onError();
    expect(c.show.value).toBe(false);
  });
});
