// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { createApp } from "vue";
import type { FeedInspect, PluginPreview } from "../api";

/* The subscribe confirmation, mounted for real: what the user reads before the whole subscription is accepted. */
vi.stubGlobal("ResizeObserver", class {
  observe() {}
  unobserve() {}
  disconnect() {}
});

import FeedSubscribeDialog from "./FeedSubscribeDialog.vue";
import { askFeedSubscribe, feedSubscribeRequest } from "./feedSubscribe";

function plugin(id: string, over: Partial<PluginPreview> = {}): PluginPreview {
  return {
    stageId: "",
    expiresAt: 0,
    id,
    name: `音源 ${id}`,
    version: "1.2.0",
    description: `${id} 的说明`,
    hosts: [],
    newHosts: [],
    caps: { search: true, toplist: false, lyrics: true, url: true, download: false },
    settings: [],
    sha256: "0123456789abcdef",
    size: 10,
    origin: "feed",
    kind: "install",
    ...over,
  } as PluginPreview;
}

function inspect(over: Partial<FeedInspect> = {}): FeedInspect {
  return { stageId: "s1", id: "f1", host: "feeds.example", existing: false, plugins: [], skipped: [], expiresAt: 0, ...over };
}

let app: { unmount: () => void } | null = null;
function mount() {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const a = createApp(FeedSubscribeDialog);
  a.mount(host);
  app = a;
}
const text = () => document.body.textContent ?? "";
const dialog = () => document.body.querySelector<HTMLElement>('[data-testid="feed-dialog"]');
/** Opens the confirmation and mounts the dialog; `done` is what the store would be awaiting. */
async function open(i: FeedInspect) {
  const done = askFeedSubscribe(i);
  mount();
  for (let n = 0; n < 5; n++) await new Promise((r) => setTimeout(r, 0));
  return { done };
}

afterEach(() => {
  app?.unmount();
  app = null;
  feedSubscribeRequest.value = null;
  document.body.innerHTML = "";
});

describe("the subscribe confirmation", () => {
  it("titles it by host and states how the subscription is kept", async () => {
    await open(inspect({ plugins: [plugin("a")] }));
    expect(dialog()?.getAttribute("aria-label")).toBe("订阅 feeds.example");
    expect(text()).toContain("只放在内存里，不保存到这台设备");
    expect(text()).toContain("每次启动都会重新获取，退出后清除");
    expect(text()).toContain("订阅方可以随时更换插件代码");
    expect(text()).toContain("只有当它要访问新的网站时才会再问你");
  });

  it("a subscription already held says it is a re-confirmation", async () => {
    await open(inspect({ existing: true, plugins: [plugin("a")] }));
    expect(dialog()?.getAttribute("aria-label")).toBe("重新确认订阅 feeds.example");
  });

  it("the first subscription marks no site as new: everything is", async () => {
    await open(inspect({ plugins: [plugin("a", { hosts: ["old.example", "new.example"], newHosts: ["old.example", "new.example"] })] }));
    expect(document.body.querySelector('[data-testid="feed-dialog-plugin"]')?.textContent).not.toContain("新增");
  });

  it("lists each plugin with its sites (new ones marked), settings and abilities", async () => {
    await open(
      inspect({
        existing: true,
        plugins: [
          plugin("a", { hosts: ["old.example", "new.example"], newHosts: ["new.example"], settings: [{ key: "cookie", label: "Cookie", type: "password" }] }),
          plugin("b"),
        ],
      }),
    );
    const items = document.body.querySelectorAll('[data-testid="feed-dialog-plugin"]');
    expect(items).toHaveLength(2);
    const a = items[0].textContent ?? "";
    expect(a).toContain("音源 a");
    expect(a).toContain("1.2.0");
    expect(a).toContain("a 的说明");
    expect(a).toContain("old.example");
    expect(a).toContain("new.example");
    expect(a.match(/新增/g)).toHaveLength(1);
    expect(items[0].querySelector(".fresh")?.textContent).toContain("new.example");
    expect(a).toContain("Cookie（凭证）");
    expect(a).toContain("搜索、播放与下载、歌词");
    expect(items[1].textContent).toContain("不联网");
  });

  it("lists each source of a plugin that brings several, with its own sites", async () => {
    await open(
      inspect({
        existing: true,
        plugins: [
          plugin("pack", {
            hosts: ["api.alpha.example", "beta.example"],
            sources: [
              {
                id: "alpha",
                name: "甲音源",
                hosts: ["api.alpha.example", "cdn.alpha.example"],
                caps: { search: true, url: true, toplist: false, lyrics: false, download: false },
                settings: [{ key: "cookie", label: "Cookie", type: "password" }],
                newHosts: ["cdn.alpha.example"],
              },
              { id: "beta", name: "乙音源", hosts: ["beta.example"], caps: { search: true, url: false, toplist: false, lyrics: false, download: false }, settings: [], newHosts: [] },
            ],
          }),
        ],
      }),
    );
    const alpha = document.body.querySelector('[data-testid="feed-source-alpha"]');
    const beta = document.body.querySelector('[data-testid="feed-source-beta"]');
    expect(alpha?.textContent).toContain("甲音源");
    expect(alpha?.querySelector(".fresh")?.textContent).toContain("cdn.alpha.example");
    expect(alpha?.textContent).toContain("Cookie（凭证）");
    expect(beta?.textContent).toContain("乙音源");
    expect(beta?.textContent).toContain("beta.example");
    expect(beta?.querySelector(".fresh")).toBeNull();
  });

  it("says which entries will not load, and why", async () => {
    await open(
      inspect({
        plugins: [plugin("a")],
        skipped: [
          { name: "撞名", hosts: [], status: "conflict", message: "已有同名音源「netease」" },
          { name: "坏的", hosts: [], status: "error", message: "第 3 行语法错误" },
        ],
      }),
    );
    const rows = Array.from(document.body.querySelectorAll('[data-testid="feed-dialog-skipped"]')).map((e) => e.textContent ?? "");
    expect(rows).toHaveLength(2);
    expect(rows[0]).toContain("同名冲突");
    expect(rows[0]).toContain("已有同名音源");
    expect(rows[1]).toContain("第 3 行语法错误");
  });

  it("has no per-plugin boxes, and confirm / cancel settle the request", async () => {
    const { done: yes } = await open(inspect({ plugins: [plugin("a"), plugin("b")] }));
    expect(document.body.querySelectorAll('input[type="checkbox"]')).toHaveLength(0);
    document.body.querySelector<HTMLButtonElement>('[data-testid="feed-dialog-confirm"]')!.click();
    await expect(yes).resolves.toBe(true);

    const { done: no } = await open(inspect({ plugins: [plugin("a")] }));
    document.body.querySelector<HTMLButtonElement>('[data-testid="feed-dialog-cancel"]')!.click();
    await expect(no).resolves.toBe(false);
    expect(feedSubscribeRequest.value).toBeNull();
  });
});
