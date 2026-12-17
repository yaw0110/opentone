/**
 * How 音源插件 read in the interface: capability names, install titles, who asked, where from.
 * Pure, so the install confirmation and the settings list say the same words.
 */
import type { PlatformCaps, PluginInstallKind, PluginPreview, PluginSettingDecl } from "../api";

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
