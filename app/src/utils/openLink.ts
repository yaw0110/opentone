/**
 * opentone:// links (docs/wiki/platform/open-link.md): what a link the system handed over, or the
 * clipboard holds, asks for. Only the shape is judged here; whether the address may be fetched is the
 * sidecar's rule (plugin.LinkAllowed), applied when the confirmation is prepared.
 *
 *   opentone://subscribe?url=<address of a plugins.json>   → the subscribe confirmation
 *   opentone://import?url=<address of a setup file>        → the import confirmation (models, plugins)
 *   opentone://setup?subscribe=<…>&import=<…>              → both, one confirmation after the other
 */
export type OpenAction = "subscribe" | "import";

export interface OpenLink {
  action: OpenAction;
  /** The address to hand to the sidecar. A subscription address is a secret: never log or show it whole. */
  url: string;
  /** What may be shown of it. */
  host: string;
}

export type OpenLinkError = "not-a-link" | "unknown-action" | "bad-address";

/** An address longer than this is nobody's subscription. */
export const MAX_LINK_CHARS = 4096;

const SCHEME = /^opentone:(?:\/\/)?([a-z][a-z0-9-]*)\/?(?:\?(.*))?$/i;
const ACTIONS: Record<string, OpenAction> = { subscribe: "subscribe", import: "import" };

/** The address a link may carry: http(s), a host, no user or password. */
function address(raw: string): { url: string; host: string } | null {
  const s = raw.trim();
  if (!s || s.length > MAX_LINK_CHARS) return null;
  let u: URL;
  try {
    u = new URL(s);
  } catch {
    return null;
  }
  if (u.protocol !== "https:" && u.protocol !== "http:") return null;
  if (!u.hostname || u.username || u.password) return null;
  return { url: s, host: u.host };
}

/**
 * Reads an opentone:// link: what it asks for, in the order it is done (sources before models). A link
 * with one part that does not read is refused whole — half of what the sender meant is not it.
 */
export function parseOpenLink(raw: string): OpenLink[] | OpenLinkError {
  const s = (raw ?? "").trim();
  if (s.length > 2 * MAX_LINK_CHARS + 64) return "not-a-link";
  const m = SCHEME.exec(s);
  if (!m) return "not-a-link";
  const verb = m[1].toLowerCase();
  const q = new URLSearchParams(m[2] ?? "");
  const wanted: [OpenAction, string | null][] =
    verb === "setup" ? [["subscribe", q.get("subscribe")], ["import", q.get("import")]] : ACTIONS[verb] ? [[ACTIONS[verb], q.get("url") ?? ""]] : [];
  if (!wanted.length) return "unknown-action";
  const out: OpenLink[] = [];
  for (const [action, target] of wanted) {
    if (target === null) continue; // setup: this part was not given
    const a = address(target);
    if (!a) return "bad-address";
    out.push({ action, ...a });
  }
  return out.length ? out : "bad-address";
}

/**
 * What the clipboard holds, when it is something to offer: an opentone:// link, or the bare https
 * address of a plugins.json (a subscription). Anything else — including a link that does not read — is
 * nothing: the clipboard is the user's, and most of what passes through it is not ours to comment on.
 */
export function clipboardLink(text: string): OpenLink[] | null {
  const s = (text ?? "").trim();
  if (!s || s.length > 2 * MAX_LINK_CHARS + 64 || /\s/.test(s)) return null;
  if (/^opentone:/i.test(s)) {
    const l = parseOpenLink(s);
    return typeof l === "string" ? null : l;
  }
  if (!/^https:\/\//i.test(s)) return null;
  const a = address(s);
  if (!a) return null;
  let path = "";
  try {
    path = new URL(a.url).pathname;
  } catch {
    return null;
  }
  return path.toLowerCase().endsWith("/plugins.json") ? [{ action: "subscribe", ...a }] : null;
}

/** The link to share for an address. */
export function buildOpenLink(action: OpenAction, url: string): string {
  return `opentone://${action}?url=${encodeURIComponent(url.trim())}`;
}

/** The link to share for a subscription and a setup file together. */
export function buildSetupLink(subscribe: string, setup: string): string {
  return `opentone://setup?subscribe=${encodeURIComponent(subscribe.trim())}&import=${encodeURIComponent(setup.trim())}`;
}

/** What a link is, in the words the offer and the toasts use. */
export function openLinkLabel(links: OpenLink[]): string {
  const sub = links.some((l) => l.action === "subscribe");
  const imp = links.some((l) => l.action === "import");
  return sub && imp ? "音源订阅和配置" : sub ? "音源订阅" : "配置";
}

/** plugin.FeedID: the id the sidecar gives the subscription of an address ("" where SubtleCrypto is missing). */
export async function feedIdOf(url: string): Promise<string> {
  return (await sha256Hex(url.trim())).slice(0, 12);
}

/** Hex SHA-256 of a text, "" where SubtleCrypto is missing (a page that is not a secure context). */
export async function sha256Hex(text: string): Promise<string> {
  try {
    const d = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(text));
    return Array.from(new Uint8Array(d), (b) => b.toString(16).padStart(2, "0")).join("");
  } catch {
    return "";
  }
}
