// @vitest-environment jsdom
import { createPinia, setActivePinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createApp } from "vue";
import type { FeedInspect, FeedStatus } from "../../api";

/* 设置 → 订阅, mounted for real: state lines, the address field, the confirmation, cancelling a subscription. */
vi.stubGlobal("ResizeObserver", class {
  observe() {}
  unobserve() {}
  disconnect() {}
});

const srv = vi.hoisted(() => ({
  feeds: [] as unknown[],
  calls: [] as string[],
  inspected: [] as unknown[],
  inspectError: null as Error | null,
  toasts: [] as string[],
}));

vi.mock("../../api", async (orig) => ({
  ...(await orig<typeof import("../../api")>()),
  listFeeds: async () => ({ feeds: srv.feeds }),
  inspectFeed: async (input: unknown) => {
    srv.inspected.push(input);
    if (srv.inspectError) throw srv.inspectError;
    return inspect({ existing: "id" in (input as object) });
  },
  addFeed: async (stageId: string) => {
    srv.calls.push(`add ${stageId}`);
    srv.feeds = [status()];
    return status();
  },
  refreshFeed: async (id: string) => void srv.calls.push(`refresh ${id}`),
  removeFeed: async (id: string) => {
    srv.calls.push(`remove ${id}`);
    srv.feeds = [];
  },
  pluginFailure: (err: unknown) => (err as Error).message,
}));
vi.mock("../../stores/plugins", () => ({ usePluginsStore: () => ({ refresh: async () => {} }) }));
vi.mock("../../stores/toast", () => ({ toast: (m: string) => void srv.toasts.push(m) }));

import { confirmRequest } from "../../ui/confirmBar";
import { feedSubscribeRequest } from "../../ui/feedSubscribe";
import FeedSection from "./FeedSection.vue";

const SECRET = "https://feeds.example/s3cret-token/plugins.json";

function status(over: Partial<FeedStatus> = {}): FeedStatus {
  return {
    id: "f1",
    host: "feeds.example",
    state: "ok",
    attention: false,
    plugins: [
      { id: "a", name: "甲", version: "1.0.0", hosts: [], status: "loaded" },
      { id: "b", name: "乙", hosts: [], status: "needs_approval", message: "要访问新网站 x.example" },
      { name: "丙", hosts: [], status: "conflict", message: "同名" },
    ],
    ...over,
  };
}
function inspect(over: Partial<FeedInspect> = {}): FeedInspect {
  return { stageId: "s1", id: "f1", host: "feeds.example", existing: false, plugins: [], skipped: [], expiresAt: 0, ...over };
}

let app: { unmount: () => void } | null = null;
const q = <T extends Element = HTMLElement>(sel: string) => document.body.querySelector<T>(sel);
const qa = (sel: string) => Array.from(document.body.querySelectorAll<HTMLElement>(sel));
async function tick() {
  for (let i = 0; i < 6; i++) await new Promise((r) => setTimeout(r, 0));
}
async function mount() {
  setActivePinia(createPinia());
  const host = document.createElement("div");
  document.body.appendChild(host);
  const a = createApp(FeedSection);
  a.use(createPinia());
  a.mount(host);
  app = a;
  await tick();
}
async function type(el: HTMLInputElement, v: string) {
  el.value = v;
  el.dispatchEvent(new Event("input"));
  await tick(); // the button is enabled once the field has text
}

beforeEach(() => {
  Object.assign(srv, { feeds: [], calls: [], inspected: [], inspectError: null, toasts: [] });
  feedSubscribeRequest.value = null;
  confirmRequest.value = null;
  window.localStorage.clear();
});
afterEach(() => {
  app?.unmount();
  app = null;
  document.body.innerHTML = "";
});

describe("设置 → 订阅", () => {
  it("shows each subscription by host with its state and every plugin's status", async () => {
    srv.feeds = [status()];
    await mount();
    expect(qa('[data-testid="feed-block"]')).toHaveLength(1);
    expect(q('[data-testid="feed-host"]')?.textContent).toBe("feeds.example");
    expect(q('[data-testid="feed-state"]')?.textContent).toBe("已载入 1 个音源");
    const rows = qa('[data-testid="feed-plugin"]').map((e) => e.textContent ?? "");
    expect(rows[0]).toContain("甲");
    expect(rows[0]).toContain("已载入");
    expect(rows[1]).toContain("待确认");
    expect(rows[1]).toContain("要访问新网站 x.example");
    expect(rows[2]).toContain("同名冲突");
    expect(q('[data-testid="feed-attention"]')).toBeNull();
  });

  it("loading and error states read as such, an error says it retries", async () => {
    srv.feeds = [status({ id: "l", state: "loading", plugins: [] }), status({ id: "e", state: "error", error: "连不上", attempt: 2, plugins: [] })];
    await mount();
    const lines = qa('[data-testid="feed-state"]').map((e) => e.textContent ?? "");
    expect(lines[0]).toBe("正在获取…");
    expect(lines[1]).toContain("连不上");
    expect(lines[1]).toContain("会自动重试，也可以点刷新");
    expect(lines[1]).toContain("第 2 次");
    // 刷新 is not offered while a fetch is already running
    expect((qa('[data-testid="feed-refresh"]')[0] as HTMLButtonElement).disabled).toBe(true);
  });

  it("an attention flag shows the notice and 重新确认 goes through the confirmation by id", async () => {
    srv.feeds = [status({ attention: true })];
    await mount();
    expect(q('[data-testid="feed-attention"]')?.textContent).toContain("有音源需要你确认");
    q<HTMLButtonElement>('[data-testid="feed-reconfirm"]')!.click();
    await tick();
    expect(srv.inspected).toEqual([{ id: "f1" }]);
    expect(feedSubscribeRequest.value?.inspect.existing).toBe(true);
    feedSubscribeRequest.value!.choose(false);
    await tick();
    expect(srv.calls).toEqual([]);
  });

  it("adding: a password-style field, inspect with the address, confirm, toast, and the address is dropped", async () => {
    await mount();
    expect(q('[data-testid="feed-url"]')).toBeNull();
    q<HTMLButtonElement>('[data-testid="feed-add"]')!.click();
    await tick();
    const input = q<HTMLInputElement>('[data-testid="feed-url"]')!;
    expect(input.type).toBe("password");
    expect(input.autocomplete).toBe("off");
    await type(input, SECRET);
    q<HTMLButtonElement>('[data-testid="feed-url-submit"]')!.click();
    await tick();
    expect(srv.inspected).toEqual([{ url: SECRET }]);
    expect(feedSubscribeRequest.value?.inspect.host).toBe("feeds.example");
    feedSubscribeRequest.value!.choose(true);
    await tick();
    expect(srv.calls).toEqual(["add s1"]);
    expect(srv.toasts).toEqual(["已订阅，载入 1 个音源"]);
    expect(q('[data-testid="feed-url"]')).toBeNull();
    expect(qa('[data-testid="feed-block"]')).toHaveLength(1);
    // the address is nowhere: not in the page, not in a toast, not in storage, not in the URL
    expect(document.body.innerHTML).not.toContain("s3cret");
    expect(srv.toasts.join()).not.toContain("s3cret");
    expect(JSON.stringify(Object.entries(window.localStorage))).not.toContain("s3cret");
    expect(window.location.href).not.toContain("s3cret");
  });

  it("a failed check shows the reason and keeps the field for correcting; cancelling the confirmation closes it", async () => {
    await mount();
    q<HTMLButtonElement>('[data-testid="feed-add"]')!.click();
    await tick();
    srv.inspectError = new Error("地址必须是 https");
    await type(q<HTMLInputElement>('[data-testid="feed-url"]')!, "http://feeds.example/p.json");
    q<HTMLButtonElement>('[data-testid="feed-url-submit"]')!.click();
    await tick();
    expect(q('[data-testid="feed-error"]')?.textContent).toBe("地址必须是 https");
    expect(q<HTMLInputElement>('[data-testid="feed-url"]')!.value).toBe("http://feeds.example/p.json");
    expect(feedSubscribeRequest.value).toBeNull();

    srv.inspectError = null;
    q<HTMLButtonElement>('[data-testid="feed-url-submit"]')!.click();
    await tick();
    feedSubscribeRequest.value!.choose(false);
    await tick();
    expect(srv.calls).toEqual([]);
    expect(q('[data-testid="feed-url"]')).toBeNull();
    expect(srv.toasts).toEqual([]);
  });

  it("刷新 starts a fetch; 取消订阅 asks first and says it removes the sources", async () => {
    srv.feeds = [status()];
    await mount();
    q<HTMLButtonElement>('[data-testid="feed-refresh"]')!.click();
    await tick();
    expect(srv.calls).toEqual(["refresh f1"]);

    q<HTMLButtonElement>('[data-testid="feed-remove"]')!.click();
    await tick();
    expect(confirmRequest.value?.message).toContain("会移除它提供的所有音源");
    expect(confirmRequest.value?.message).toContain("feeds.example");
    expect(srv.calls).toEqual(["refresh f1"]);
    confirmRequest.value!.choose(true);
    await tick();
    expect(srv.calls).toEqual(["refresh f1", "remove f1"]);
    expect(qa('[data-testid="feed-block"]')).toHaveLength(0);
    expect(srv.toasts).toEqual(["已取消订阅 feeds.example"]);
  });

  it("declining the confirmation keeps the subscription", async () => {
    srv.feeds = [status()];
    await mount();
    q<HTMLButtonElement>('[data-testid="feed-remove"]')!.click();
    await tick();
    confirmRequest.value!.choose(false);
    await tick();
    expect(srv.calls).toEqual([]);
    expect(qa('[data-testid="feed-block"]')).toHaveLength(1);
  });
});
