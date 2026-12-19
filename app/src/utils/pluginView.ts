/**
 * How 音源插件 read in the interface: capability names, install titles, who asked, where from.
 * Pure, so the install confirmation and the settings list say the same words.
 */
import type {
  FeedPluginResult,
  FeedStatus,
  PlatformCaps,
  PluginInstallKind,
  PluginPreview,
  PluginSettingDecl,
  PluginSourceInfo,
  PluginSourceRef,
} from "../api";

const CAP_LABELS: [keyof PlatformCaps, string][] = [
  ["search", "搜索"],
  ["url", "播放与下载"],
  ["lyrics", "歌词"],
  ["toplist", "榜单"],
  ["playlist", "歌单"],
  ["playlistSearch", "搜歌单"],
  ["playlistCategory", "歌单分类"],
  ["album", "专辑"],
];

/** 「搜索」「播放与下载」…, in a fixed order; download is folded into 播放与下载. */
export function capLabels(caps?: Partial<PlatformCaps>): string[] {
  if (!caps) return [];
  return CAP_LABELS.filter(([k]) => caps[k]).map(([, v]) => v);
}

/** Dialog title for an install of this kind. */
export function installTitle(p: Pick<PluginPreview, "kind" | "name" | "version" | "oldVersion">): string {
  const name = `「${p.name}」`;
  switch (p.kind as PluginInstallKind) {
    case "upgrade":
      return `升级${name} ${p.oldVersion ?? ""} → ${p.version}`;
    case "downgrade":
      return `降级${name} ${p.oldVersion ?? ""} → ${p.version}`;
    case "reinstall":
      return `重新安装${name} ${p.version}`;
    default:
      return `安装音源${name}`;
  }
}

/** The confirm button: 安装 / 升级 / 降级 / 重新安装. */
export function installVerb(kind: PluginInstallKind): string {
  return { install: "安装", upgrade: "升级", downgrade: "降级", reinstall: "重新安装" }[kind] ?? "安装";
}

/** Who asked for the install, shown above the details; nothing for the user's own install. */
export function requester(source?: string): string {
  if (source === "app") return "助手请求安装这个音源插件";
  if (source === "mcp" || source === "cli") return "外部 agent 请求安装这个音源插件";
  return "";
}

/** Where the code came from. */
export function originLabel(origin: string, sourceUrl?: string): string {
  if (origin === "builtin") return "随 OpenTone 附带";
  if (origin === "url") return sourceUrl ? `链接 ${sourceUrl}` : "链接";
  if (origin === "file") return "本机文件";
  if (origin === "feed") return "订阅（只放在内存里，不保存到这台设备）";
  return "AI 提交的代码";
}

/** True when version a is older than b (x.y.z[-pre]); enough for the builtin's update hint. */
export function versionOlder(a: string, b: string): boolean {
  const cut = (v: string) => v.split("-")[0].split(".").map((n) => parseInt(n, 10) || 0);
  const x = cut(a);
  const y = cut(b);
  for (let i = 0; i < Math.max(x.length, y.length); i++) {
    const d = (x[i] ?? 0) - (y[i] ?? 0);
    if (d) return d < 0;
  }
  return false;
}

/** Settings a plugin declares, as one line: 「Cookie（凭证）、地区」. */
export function settingsLine(settings: PluginSettingDecl[]): string {
  return settings.map((s) => (s.type === "password" ? `${s.label}（凭证）` : s.label)).join("、");
}

/** The first 12 hex digits of a sha256, for people to compare. */
export function shortSha(sha: string): string {
  return sha.slice(0, 12);
}

/** Hosts with the new ones marked, for the 「将访问的网站」 list. */
export function hostRows(hosts: string[], newHosts: string[], kind: PluginInstallKind): { host: string; isNew: boolean }[] {
  const fresh = new Set(kind === "install" ? [] : newHosts);
  return hosts.map((host) => ({ host, isNew: fresh.has(host) }));
}

/** The subscription dialog's title: 「订阅 host」, or 「重新确认订阅 host」 for one already subscribed. */
export function feedTitle(host: string, existing: boolean): string {
  return existing ? `重新确认订阅 ${host}` : `订阅 ${host}`;
}

/** Hosts for a subscription's plugin: whatever the sidecar lists as new is marked (docs/wiki/platform/plugins.md「订阅」). */
export function feedHostRows(hosts: string[], newHosts: string[]): { host: string; isNew: boolean }[] {
  const fresh = new Set(newHosts);
  return hosts.map((host) => ({ host, isNew: fresh.has(host) }));
}

/** One subscription's state, as the line under its host. */
export function feedStateLine(f: Pick<FeedStatus, "state" | "error" | "attempt" | "plugins">): string {
  if (f.state === "loading") return "正在获取…";
  if (f.state === "error") {
    const n = f.attempt && f.attempt > 1 ? `（第 ${f.attempt} 次）` : "";
    return `${f.error || "获取失败"}${n}。会自动重试，也可以点刷新。`;
  }
  return `已载入 ${feedLoadedCount(f)} 个音源`;
}

export function feedLoadedCount(f: Pick<FeedStatus, "plugins">): number {
  return f.plugins.filter((p) => p.status === "loaded").length;
}

/** The status word of one plugin of a subscription. */
export function feedPluginStatus(p: Pick<FeedPluginResult, "status">): string {
  return { loaded: "已载入", needs_approval: "待确认", conflict: "未载入：同名冲突", error: "出错" }[p.status] ?? p.status;
}

/** A plugin a subscription provides: in memory only, so it has no switch and cannot be uninstalled. */
export function isFeedPlugin(p: { origin: string; feed?: string }): boolean {
  return p.origin === "feed" || !!p.feed;
}

// ---- several 音源 in one plugin (PLUGIN-SPEC §2) ----

/** One line of the plugin card: a source of an installed plugin. */
export interface PluginSourceLine {
  id: string;
  name: string;
  caps: string[];
  hosts: string[];
  error?: string;
  running: boolean;
  settings: PluginSettingDecl[];
  /** Settings that still have no value (a password not filled in yet). */
  missing: string[];
}

/** The sources of an installed plugin, in file order; an @api 1 plugin has exactly one. */
export function sourceLines(p: { sources?: PluginSourceInfo[] }): PluginSourceLine[] {
  return (p.sources ?? []).map((s) => ({
    id: s.id,
    name: s.name,
    caps: capLabels(s.caps),
    hosts: s.hosts,
    error: s.error,
    running: s.running,
    settings: s.settings,
    missing: s.settings.filter((x) => x.type === "password" && !x.set).map((x) => x.label),
  }));
}

/** The settings still empty across a plugin's sources, for the card's 待填写 tag. */
export function missingSettings(p: { sources?: PluginSourceInfo[] }): string[] {
  return sourceLines(p).flatMap((s) => s.missing);
}

/** One block of an install confirmation: a source, its sites (new ones marked) and its settings. */
export interface PreviewSourceLine {
  id: string;
  name: string;
  caps: string[];
  hosts: { host: string; isNew: boolean }[];
  settings: PluginSettingDecl[];
}

/** The sources of a preview, with each one's new sites marked the way the install kind says. */
export function previewSourceLines(p: Pick<PluginPreview, "kind" | "sources">): PreviewSourceLine[] {
  return (p.sources ?? []).map((s) => ({
    id: s.id,
    name: s.name,
    caps: capLabels(s.caps),
    hosts: hostRows(s.hosts, s.newHosts ?? [], p.kind),
    settings: s.settings,
  }));
}

/** The extra lines of a confirmation: what an upgrade adds or drops, and what it takes over. */
export function changeLines(p: Pick<PluginPreview, "kind" | "addedSources" | "removedSources" | "takeover">): string[] {
  const names = (rs?: PluginSourceRef[]) => (rs ?? []).map((r) => r.name).join("、");
  const out: string[] = [];
  if (p.kind !== "install" && (p.addedSources?.length ?? 0) > 0) out.push(`新增音源：${names(p.addedSources)}`);
  if ((p.removedSources?.length ?? 0) > 0) out.push(`移除音源：${names(p.removedSources)}（它们的设置与存储会清掉）`);
  if ((p.takeover?.length ?? 0) > 0) out.push(`会接管已单独安装的：${names(p.takeover)}（它们的设置保留）`);
  return out;
}
