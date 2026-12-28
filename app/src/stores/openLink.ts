import { defineStore } from "pinia";
import { ref } from "vue";
import { getState, openSetupCode, pluginFailure, putState } from "../api";
import { clipboardLink, feedIdOf, openLinkFrom, openLinkLabel, parseOpenLink, sha256Hex, type OpenLink } from "../utils/openLink";
import { useFeedsStore } from "./feeds";
import { useSetupStore } from "./setup";
import { toast } from "./toast";

/** kv: false turns 「识别剪贴板里的链接」 off. Anything else (never set) is on. */
const WATCH_KEY = "clipboard_links";
/** localStorage: hashes of clipboard contents already offered or dealt with, newest last. Never the text. */
const SEEN_KEY = "ot.clipboardSeen";
const SEEN_MAX = 30;

function seenList(): string[] {
  try {
    const v = JSON.parse(localStorage.getItem(SEEN_KEY) ?? "[]");
    return Array.isArray(v) ? v.filter((x) => typeof x === "string") : [];
  } catch {
    return [];
  }
}

function remember(hash: string) {
  if (!hash) return;
  try {
    const next = seenList().filter((h) => h !== hash);
    next.push(hash);
    localStorage.setItem(SEEN_KEY, JSON.stringify(next.slice(-SEEN_MAX)));
  } catch {
    /* no storage: it is offered again next time */
  }
}

/** The parts of a setup code, as links: the sidecar opens it. Nothing is fetched. Throws when it is damaged. */
async function partsOf(code: string): Promise<OpenLink[]> {
  const v = await openSetupCode(code);
  const at = (action: "subscribe" | "import", url: string): OpenLink => ({ action, url, host: new URL(url).host });
  return [
    ...(v.subscribe ? [at("subscribe", v.subscribe)] : []),
    ...(v.import ? [at("import", v.import)] : []),
    ...(v.hasText ? [{ action: "import" as const, url: "", host: "", code }] : []),
  ];
}

/**
 * opentone:// links and the clipboard (docs/wiki/platform/open-link.md). Both end in a confirmation
 * the app already has — 订阅 (stores/feeds) or 导入 (stores/setup) — and neither does anything before
 * the user confirms there. A link the system hands over is opened at once (the user pressed it); what
 * the clipboard holds is only offered (a toast), and nothing is fetched until the offer is taken.
 */
export const useOpenLinkStore = defineStore("openLink", () => {
  /** 设置 → 识别剪贴板里的链接. */
  const watching = ref(true);
  let ready = false;
  let pending: string[] = [];
  let chain: Promise<void> = Promise.resolve();
  /** What is being looked at right now: the window gains focus more than once for one return. */
  let checking = "";

  /** The app is up (sidecar reachable, stores started): links that arrived before now are opened. */
  async function start() {
    try {
      watching.value = (await getState<boolean>(WATCH_KEY)) !== false;
    } catch {
      /* unreadable: stays on */
    }
    ready = true;
    const waiting = pending;
    pending = [];
    for (const raw of waiting) open(raw);
  }

  /** A link the system handed over. */
  function open(raw: string) {
    if (!ready) {
      pending.push(raw);
      return;
    }
    const links = parseOpenLink(raw);
    if (typeof links === "string") {
      toast(links === "unknown-action" ? "这个链接要做的事，这个版本的 OpenTone 还不认识" : "这个 OpenTone 链接不完整，打不开", { kind: "error" });
      return;
    }
    for (const link of links) void run(link);
  }

  /** One after another: two confirmations at once would have the second decline the first. */
  function run(link: OpenLink): Promise<void> {
    chain = chain.then(() => dispatch(link)).catch(() => {});
    return chain;
  }

  async function dispatch(link: OpenLink): Promise<void> {
    if (link.action === "code") {
      let parts: OpenLink[];
      try {
        parts = await partsOf(link.code ?? "");
      } catch (err) {
        toast(pluginFailure(err), { kind: "error" });
        return;
      }
      for (const part of parts) await dispatch(part);
      return;
    }
    if (link.action === "subscribe") {
      const out = await useFeedsStore().subscribe({ url: link.url });
      if (out.kind === "error") toast(`没能订阅 ${link.host}：${out.message}`, { kind: "error" });
      else if (out.kind === "ok") toast(`已订阅，载入 ${out.loaded} 个音源`, { kind: "success" });
      return;
    }
    // the import store shows its own result; a refused request has nowhere else to say so
    const setup = useSetupStore();
    const out = link.code ? await setup.inspectText(link.code, "link") : await setup.inspectURL(link.url, "link");
    if (out.kind === "failed") toast(`没能导入${link.host ? ` ${link.host}` : "配置码"}：${out.message}`, { kind: "error" });
  }

  /**
   * Looks at what the clipboard holds (the window came to the front). A link of ours that was not
   * offered before, and is not a subscription already here, is offered once: a toast that stays, with
   * the one button. Nothing is fetched before that button, and the content is remembered by its hash
   * only, so closing the toast is the end of it.
   */
  async function checkClipboard(text: string) {
    if (!ready || !watching.value) return;
    const found = clipboardLink(text);
    if (!found) return;
    const hash = await sha256Hex(text.trim());
    if (!hash || hash === checking || seenList().includes(hash)) return;
    checking = hash;
    try {
      // a subscription already here is not news; what is left of the link (a setup file) still is
      const links: OpenLink[] = [];
      let parts: OpenLink[];
      try {
        parts = (await Promise.all(found.map(async (l) => (l.action === "code" ? partsOf(l.code ?? "") : [l])))).flat();
      } catch (err) {
        remember(hash);
        toast(pluginFailure(err), { kind: "error" }); // cut short while copying: it is ours, so say so, once
        return;
      }
      for (const link of parts) {
        if (link.action === "subscribe") {
          const id = await feedIdOf(link.url);
          const feeds = useFeedsStore();
          if (!feeds.loaded) await feeds.load().catch(() => {});
          if (id && feeds.list.some((f) => f.id === id)) continue;
        }
        links.push(link);
      }
      remember(hash);
      if (!links.length || !watching.value) return;
      toast(`剪贴板里有一个 OpenTone ${openLinkLabel(links)}${found.some((l) => l.code) ? "" : "链接"}（${openLinkFrom(links)}）`, {
        sticky: true,
        actions: [{ label: links.some((l) => l.action === "subscribe") ? "订阅" : "导入", run: () => void links.forEach((l) => void run(l)) }],
      });
    } finally {
      checking = "";
    }
  }

  function setWatching(on: boolean) {
    watching.value = on;
    void putState(WATCH_KEY, on).catch(() => {});
  }

  return { watching, start, open, checkClipboard, setWatching };
});
