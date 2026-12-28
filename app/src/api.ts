import { ref } from "vue";
import { base64urlJson } from "./utils/base64url";

export interface Song {
  id: string;
  name: string;
  artist: string;
  album?: string;
  duration?: number;
  cover?: string;
  /** Original page URL from the platform search API (e.g. B站 BV 页). */
  link?: string;
  source: string;
  platform?: string;
  ext?: string;
  extra?: Record<string, string>;
  playable?: boolean;
  vip?: boolean;
  is_vip?: boolean;
  /** Unix ms when the song was added to a user playlist. */
  addedAt?: number;
}

/** Search row assembled from rank.groups. Primary fields are the group's first song. */
export interface MergedSong extends Song {
  sources: Song[];
  platforms: string[];
}

/** Global sort entry: [platform, index into that platform's songs]. */
export type RankRef = [string, number];

export interface RankView {
  order: RankRef[];
  /** Indexes into order. The first of each group is the primary. */
  groups: number[][];
}

export interface RankWeights {
  title: number;
  original: number;
  platform: number;
}

export interface PlatformCaps {
  search: boolean;
  toplist: boolean;
  lyrics: boolean;
  url: boolean;
  download: boolean;
  playlist?: boolean;
  playlistSearch?: boolean;
  playlistCategory?: boolean;
  album?: boolean;
}

export interface PlatformInfo {
  id: string;
  name: string;
  caps: PlatformCaps;
  defaultEnabled: boolean;
  /** 音源插件 (installed by the user); builtin platforms omit both. */
  plugin?: boolean;
  version?: string;
  /** The installed plugin that provides this source (a plugin holds one or more sources). */
  pluginId?: string;
  /** Where the plugin came from; `builtin` is the source that ships with the build. */
  origin?: string;
}

export interface SearchResult {
  platform: string;
  songs: Song[];
  hasMore?: boolean;
  error?: string;
  ms?: number;
  /** Cumulative rank of successful platforms so far. Present on each stream line. */
  rank?: RankView;
  /** source:id of songs in this row that a rule demoted. */
  ruleHits?: string[];
}

export interface TopList {
  id: string;
  name: string;
  cover?: string;
  description?: string;
  source?: string;
}

export interface Playlist {
  id: string;
  name: string;
  cover?: string;
  creator?: string;
  count?: number;
  desc?: string;
  platform: string;
  playCount?: number;
}

export interface PlaylistCategory {
  id: string;
  name: string;
  group?: string;
  source?: string;
}

export interface MatchCandidate {
  song: Song;
  score: number;
}

export interface VerifyResult {
  ok: boolean;
  format?: string;
  codec?: string;
  durationSec?: number;
  bitrate?: number;
  sizeBytes?: number;
  preview?: boolean;
  warnings?: string[];
  message?: string;
}

export interface DownloadTask {
  id: string;
  song: Song;
  status: "queued" | "running" | "done" | "error";
  stage?: string;
  progress: number;
  bytes?: number;
  total?: number;
  speed?: number;
  eta?: number;
  format?: string;
  verify?: VerifyResult;
  path?: string;
  error?: string;
  /** Why a failed task failed. The UI maps this; `error` stays the original text. */
  errorCode?: string;
  source?: string;
  createdAt?: string;
  finishedAt?: string;
  kind?: string;
  inPath?: string;
  outPath?: string;
  /** Final status the user has already been notified about (stored in the sidecar DB). */
  notified?: "done" | "error";
}

export type PlaylistSort = "default" | "added" | "name" | "artist" | "duration";

export interface UserPlaylist {
  id: string;
  name: string;
  songs: Song[];
  createdAt: number;
  /** How songs are ordered in the UI; storage order is unchanged when not default. */
  sort?: PlaylistSort;
}

export interface PlayRecord {
  song: Song;
  /** Unix ms of the most recent play. */
  playedAt: number;
  plays: number;
}

export interface HubConfig {
  downloadDir: string;
  downloadFormat?: "mp3" | "original";
  mp3Bitrate?: number;
  writeLrc?: boolean;
  embedLyrics?: boolean;
  /** Enabled platforms; empty → each platform's defaultEnabled. */
  platforms?: string[];
  /** Priority, highest first. */
  platformOrder?: string[];
  /** Turn a trial substitute into a formal map after autoConfirmHours. */
  autoConfirm?: boolean;
  /** 1–720. Default 24. Ignored while autoConfirm is off. */
  autoConfirmHours?: number;
  /** Local MCP switches. allowDownload defaults to off. */
  mcp?: MCPSettings;
  /** Folders of the 本地音乐 library (absolute paths). Empty: no local source. */
  localFolders?: string[];
  /** Ask GitHub about once a day for a newer release. Default on; 检查更新 works either way. */
  checkUpdates?: boolean;
}

/** The newest published release, with this platform's package when there is one. */
export interface UpdateRelease {
  version: string;
  tag: string;
  name?: string;
  /** Release notes (markdown), shown as plain text. */
  notes?: string;
  /** The release page on GitHub. */
  url: string;
  publishedAt?: string;
  asset?: { name: string; url: string; size: number };
}

/** GET /api/update and every update route's answer. Whether it is news is the sidecar's call. */
export interface UpdateState {
  current: string;
  /** config checkUpdates. */
  auto: boolean;
  latest: UpdateRelease | null;
  /** latest is newer than this build. */
  available: boolean;
  /** The version the user chose to skip. */
  skipped?: string;
  /** Newer and not skipped: offer it. */
  notify: boolean;
  /** ms of the last check that worked. */
  checkedAt?: number;
  /** Why the last check failed, ready to show. */
  error?: string;
}

/** GET /api/local: the 本地音乐 library. */
export interface LocalStatus {
  folders: string[];
  count: number;
  scanning: boolean;
  /** Unix ms of the last finished scan. */
  scannedAt?: number;
  added: number;
  updated: number;
  removed: number;
  /** Folders that could not be read on the last scan (their songs are kept). */
  missing?: string[];
  truncated?: boolean;
  error?: string;
  /** ~/Music when it exists and may be added (R7); "" on Android or when there is no such folder. */
  homeMusic?: string;
}

export function localStatus() {
  return get<LocalStatus>("/api/local");
}

export function localScan() {
  return post<LocalStatus>("/api/local/scan");
}

export function localTracks(q = "") {
  return get<{ songs: Song[]; total: number }>(`/api/local/tracks?q=${encodeURIComponent(q)}`);
}

/** A local song's cover is "otlocal:cover/<id>": served by the sidecar, not fetchable as a URL. */
export const LOCAL_COVER_PREFIX = "otlocal:cover/";

export interface MCPSettings {
  enabled: boolean;
  allowWrite?: boolean;
  allowDownload?: boolean;
}

export interface MCPStatus {
  enabled: boolean;
  running: boolean;
  command: string;
  args: string[];
  lastClient: { name: string; version: string; at: string } | null;
}

export interface ExportRequest {
  items: { downloadId?: string; path?: string }[];
  format: "mp3" | "flac" | "m4a" | "wav";
  bitrate?: number;
  outDir?: string;
  embedTags?: boolean;
  writeLrc?: boolean;
}

let sidecarUrl = "";
let sidecarToken = "";
/** coverSrc reads this during render, so a cover drawn before setSidecar updates when the address arrives. */
const sidecarOrigin = ref("");

export function setSidecar(url: string, token: string) {
  sidecarUrl = url.replace(/\/$/, "");
  sidecarToken = token;
  sidecarOrigin.value = sidecarUrl;
}

export class ApiError extends Error {
  status: number;
  body: string;
  constructor(status: number, body: string) {
    super(body || `HTTP ${status}`);
    this.status = status;
    this.body = body;
  }
}

const JSON_HDR = { "Content-Type": "application/json" };

async function req<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  if (sidecarToken) headers.set("X-Token", sidecarToken);
  const res = await fetch(`${sidecarUrl}${path}`, { ...init, headers });
  if (!res.ok) {
    const text = await res.text().catch(() => "");
    const err = new ApiError(res.status, text || res.statusText || `HTTP ${res.status}`);
    throw err;
  }
  if (res.status === 204) return undefined as T;
  return res.json() as Promise<T>;
}

function get<T>(path: string) {
  return req<T>(path);
}

function post<T>(path: string, body?: unknown) {
  return req<T>(path, {
    method: "POST",
    headers: JSON_HDR,
    ...(body !== undefined ? { body: JSON.stringify(body) } : {}),
  });
}

function put<T>(path: string, body: unknown) {
  return req<T>(path, { method: "PUT", headers: JSON_HDR, body: JSON.stringify(body) });
}

function del<T>(path: string) {
  return req<T>(path, { method: "DELETE" });
}

export async function healthz(): Promise<boolean> {
  try {
    const res = await fetch(`${sidecarUrl}/healthz`);
    return res.ok;
  } catch {
    return false;
  }
}

export function platforms() {
  return get<PlatformInfo[]>("/api/platforms");
}

// ---- 音源插件 (docs/PLUGIN-SPEC.md, docs/wiki/platform/plugins.md) ----

export type PluginSettingType = "text" | "password" | "select" | "switch";

export interface PluginSettingDecl {
  key: string;
  label: string;
  type: PluginSettingType;
  options?: string[];
  default?: string;
  help?: string;
  placeholder?: string;
}

/** A declared setting plus whether it has a value; value is never sent for passwords. */
export interface PluginSettingView extends PluginSettingDecl {
  set: boolean;
  value?: string;
}

/** One 音源 a plugin provides: its own id, hosts, settings and state. */
export interface PluginSourceInfo {
  id: string;
  name: string;
  description?: string;
  hosts: string[];
  caps?: PlatformCaps;
  running: boolean;
  error?: string;
  settings: PluginSettingView[];
  stuck?: number;
}

/** A 音源 as a plugin file declares it (a subscription's loaded plugin). */
export interface PluginSourceDecl {
  id: string;
  name: string;
  description?: string;
  hosts: string[];
}

export interface PluginInfo {
  id: string;
  name: string;
  version: string;
  author?: string;
  homepage?: string;
  description?: string;
  /** Every source it provides, in file order; one entry for an @api 1 plugin. */
  sources: PluginSourceInfo[];
  /** All its sources' hosts together. */
  hosts: string[];
  caps?: PlatformCaps;
  enabled: boolean;
  running: boolean;
  error?: string;
  origin: string;
  sourceUrl?: string;
  /** 订阅 id, set when origin is "feed": the plugin lives in memory only and cannot be switched off or uninstalled. */
  feed?: string;
  sha256: string;
  installedAt: number;
  updatedAt: number;
  createdBy: string;
  updatedBy: string;
  settings: PluginSettingView[];
  stuck?: number;
}

export type PluginInstallKind = "install" | "upgrade" | "reinstall" | "downgrade";

/** One 音源 of an install preview. */
export interface PluginSourcePreview {
  id: string;
  name: string;
  description?: string;
  hosts: string[];
  caps: PlatformCaps;
  settings: PluginSettingDecl[];
  /** The sites this source adds (all of them on a first install). */
  newHosts: string[];
}

/** A 音源 (or the plugin providing it) named in an install preview. */
export interface PluginSourceRef {
  id: string;
  name: string;
}

/** What the install confirmation shows (POST /api/plugins/inspect). */
export interface PluginPreview {
  stageId: string;
  expiresAt: number;
  id: string;
  name: string;
  version: string;
  author?: string;
  homepage?: string;
  description?: string;
  hosts: string[];
  caps: PlatformCaps;
  settings: PluginSettingDecl[];
  sha256: string;
  size: number;
  origin: "file" | "url" | "text" | "builtin" | "feed";
  sourceUrl?: string;
  kind: PluginInstallKind;
  oldVersion?: string;
  /** All its sources' new hosts together. */
  newHosts: string[];
  /** The sources this install provides, each with its own hosts and settings. */
  sources?: PluginSourcePreview[];
  /** Sources an upgrade adds. */
  addedSources?: PluginSourceRef[];
  /** Sources an upgrade drops (their ot.store and settings are cleared). */
  removedSources?: PluginSourceRef[];
  /** Single-source plugins this install takes over (their settings and ot.store are kept). */
  takeover?: PluginSourceRef[];
}

/** A plugin carried in the app (R10): installed on the first start; still an ordinary plugin. */
export interface BuiltinPlugin {
  id: string;
  name: string;
  version: string;
}

export function listPlugins() {
  return get<{ plugins: PluginInfo[]; builtin?: BuiltinPlugin[] }>("/api/plugins");
}

export function inspectPlugin(input: { text: string; origin: "file" | "text" } | { url: string }) {
  return post<PluginPreview>("/api/plugins/inspect", input);
}

export function installPlugin(stageId: string) {
  return post<PluginInfo>("/api/plugins", { stageId });
}

export function setPluginEnabled(id: string, enabled: boolean) {
  return put<PluginInfo>(`/api/plugins/${encodeURIComponent(id)}`, { enabled });
}

export function uninstallPlugin(id: string) {
  return del<{ ok: boolean }>(`/api/plugins/${encodeURIComponent(id)}`);
}

export function reloadPlugin(id: string) {
  return post<PluginInfo>(`/api/plugins/${encodeURIComponent(id)}/reload`);
}

export function getPluginSettings(id: string) {
  return get<{ settings: PluginSettingView[] }>(`/api/plugins/${encodeURIComponent(id)}/settings`);
}

/** null keeps a value, "" clears it. */
export function putPluginSettings(id: string, values: Record<string, string | null>) {
  return put<{ settings: PluginSettingView[] }>(`/api/plugins/${encodeURIComponent(id)}/settings`, { values });
}

/** The settings of one 音源 of a plugin (a plugin with several keeps them apart). */
export function getPluginSourceSettings(id: string, sid: string) {
  return get<{ settings: PluginSettingView[] }>(`/api/plugins/${encodeURIComponent(id)}/sources/${encodeURIComponent(sid)}/settings`);
}

export function putPluginSourceSettings(id: string, sid: string, values: Record<string, string | null>) {
  return put<{ settings: PluginSettingView[] }>(`/api/plugins/${encodeURIComponent(id)}/sources/${encodeURIComponent(sid)}/settings`, { values });
}

// ---- 订阅音源 (GET/POST /api/feeds*; docs/wiki/platform/plugins.md「订阅」) ----
// The subscription address is a secret: no response carries it, only its host.

export type FeedPluginStatus = "loaded" | "needs_approval" | "conflict" | "error";

export interface FeedPluginResult {
  id?: string;
  name?: string;
  version?: string;
  /** All its sources' hosts together. */
  hosts: string[];
  /** The sources it provides. */
  sources?: PluginSourceDecl[];
  status: FeedPluginStatus;
  message?: string;
}

export interface FeedStatus {
  id: string;
  host: string;
  state: "loading" | "ok" | "error";
  error?: string;
  /** Some plugin waits for the user's confirmation (a site it never had approval for). */
  attention: boolean;
  plugins: FeedPluginResult[];
  loadedAt?: number;
  attempt?: number;
}

/** What the subscribe confirmation shows (POST /api/feeds/inspect). */
export interface FeedInspect {
  stageId: string;
  id: string;
  host: string;
  /** Already subscribed: this is a re-confirmation. */
  existing: boolean;
  plugins: PluginPreview[];
  /** Entries that will not load: unreadable or a name another source already has. */
  skipped: FeedPluginResult[];
  expiresAt: number;
}

export function listFeeds() {
  return get<{ feeds: FeedStatus[] }>("/api/feeds");
}

/** {url} for a new address, {id} to look again at one already subscribed. */
export function inspectFeed(input: { url: string } | { id: string }) {
  return post<FeedInspect>("/api/feeds/inspect", input);
}

export function addFeed(stageId: string) {
  return post<FeedStatus>("/api/feeds", { stageId });
}

export function refreshFeed(id: string) {
  return post<{ ok: boolean }>(`/api/feeds/${encodeURIComponent(id)}/refresh`);
}

export function removeFeed(id: string) {
  return del<{ ok: boolean }>(`/api/feeds/${encodeURIComponent(id)}`);
}

/**
 * The readable reason of a refused request — a plugin (400 invalid_plugin / 404 not_found), an import
 * (400 with {"ok":false,"error":{"message":…}}) — else a generic sentence.
 */
export function pluginFailure(err: unknown): string {
  if (err instanceof ApiError) {
    try {
      const b = JSON.parse(err.body) as { message?: unknown; error?: { message?: unknown; hint?: unknown } };
      const m = b.error && typeof b.error === "object" ? b.error.message : b.message;
      if (typeof m === "string" && m) {
        const hint = b.error && typeof b.error.hint === "string" ? b.error.hint : "";
        return hint ? `${m}（${hint}）` : m;
      }
    } catch {
      /* not JSON */
    }
    return err.status === 0 ? "连不上本机服务" : `出错了（HTTP ${err.status}）`;
  }
  return "出错了";
}

// ---- 设置导入 (POST /api/setup/inspect | apply; docs/wiki/platform/setup-import.md) ----

/** One checked plugin of an import: the plugin check's preview, plus where it came from. */
export interface SetupPlugin extends PluginPreview {
  /** the zip entry or 「文件名 第 N 段」 it was in, for messages. */
  source: string;
  /** the manifest entry's SRI value, when it had one, and whether it matched. */
  integrity?: string;
  integrityOk?: boolean;
  declaredName?: string;
}

/** One model service of an import. The key stays in the sidecar: only hasKey says one came along. */
export interface SetupModel {
  index: number;
  name: string;
  baseURL: string;
  host: string;
  model: string;
  hasKey: boolean;
  contextWindow: number;
  /** the input had no model name: one has to be picked before it can be imported. */
  needsModel: boolean;
  /** a saved service with the same address and model: the import updates it. */
  duplicateOf?: string;
  /** on this machine (Ollama, LM Studio): no key needed. */
  local: boolean;
}

/** Something the input held that is not used, and why. */
export interface SetupSkipped {
  name: string;
  message: string;
}

export interface SetupInspectResult {
  stageId: string;
  expiresAt: number;
  /** the manifest's desc, the zip's file name, else "". */
  name: string;
  plugins: SetupPlugin[];
  models: SetupModel[];
  skipped: SetupSkipped[];
}

export interface SetupApplyRequest {
  stageId: string;
  /** stage ids of the ticked plugin checks. */
  plugins: string[];
  /** the ticked services; `model` is the name picked for one that came without one. */
  models: { index: number; model?: string }[];
  /** the index to put in use; left out = only when nothing was in use (a negative index is refused). */
  activate?: number;
}

export interface SetupResult {
  plugins: { id?: string; name?: string; ok: boolean; message?: string; settingsToFill?: string[]; sources?: PluginSourceInfo[] }[];
  models: { index: number; id?: string; ok: boolean; message?: string }[];
}

export function inspectSetup(body: { text: string; filename?: string } | { data: string; filename: string } | { url: string } | { builtin: string }) {
  return post<SetupInspectResult>("/api/setup/inspect", body);
}

/** What a setup code asks for. Its setup text is not told (it may hold keys): hand the code to inspectSetup as text. */
export interface SetupCodeView {
  subscribe?: string;
  import?: string;
  hasText: boolean;
}

export function openSetupCode(code: string) {
  return post<SetupCodeView>("/api/setup/code", { code });
}

/** Installs and saves exactly what was ticked; each item on its own. The staged import is used up. */
export function applySetup(body: SetupApplyRequest) {
  return post<SetupResult>("/api/setup/apply", body);
}

/** What POST /api/agent/models answers: the names the service lists, and why when it could not. */
export interface StageModelsResult {
  models: string[];
  /**
   * For a staged import with a name picked (`model`): the saved service that name would update, when it
   * is one already saved (the confirmation marks it 「将更新已有服务」).
   */
  duplicateOf?: string;
  error?: { code?: string; message?: string; hint?: string };
}

/**
 * The model names one service lists (GET {baseURL}/models), given as a staged import (the
 * confirmation, R4), a saved service, or the model form's address and key (R5). The key never leaves
 * the sidecar. A service that refused answers with `error`; the form then falls back to the catalogue
 * or to typing the name.
 */
export function listStageModels(body: {
  baseURL?: string;
  apiKey?: string;
  serviceId?: string;
  stageId?: string;
  index?: number;
  model?: string;
}) {
  return post<StageModelsResult>("/api/agent/models", body);
}

export function rankWeights() {
  return get<RankWeights>("/api/rank/weights");
}

export function search(q: string, platformsCsv: string, page = 1, pageSize = 30, pages = "") {
  const p = new URLSearchParams({ q, page: String(page), pageSize: String(pageSize) });
  if (platformsCsv) p.set("platforms", platformsCsv);
  if (pages) p.set("pages", pages);
  return get<{ results: SearchResult[]; rank?: RankView }>(`/api/search?${p}`);
}

/**
 * Search every platform at once and report each platform's result as soon as it answers, so a
 * slow platform doesn't hold back the rest. Resolves when all have answered.
 */
export async function searchStream(
  q: string,
  platformsCsv: string,
  onResult: (r: SearchResult) => void,
  opts: { page?: number; pageSize?: number; pages?: string; signal?: AbortSignal } = {},
): Promise<void> {
  const p = new URLSearchParams({ q, page: String(opts.page ?? 1), pageSize: String(opts.pageSize ?? 30), stream: "1" });
  if (platformsCsv) p.set("platforms", platformsCsv);
  if (opts.pages) p.set("pages", opts.pages);
  const headers = new Headers();
  if (sidecarToken) headers.set("X-Token", sidecarToken);
  const res = await fetch(`${sidecarUrl}/api/search?${p}`, { headers, signal: opts.signal });
  if (!res.ok || !res.body) {
    const err = new ApiError(res.status, (await res.text().catch(() => "")) || `HTTP ${res.status}`);
    throw err;
  }
  const reader = res.body.getReader();
  const dec = new TextDecoder();
  let buf = "";
  for (;;) {
    const { done, value } = await reader.read();
    buf += dec.decode(value, { stream: !done });
    let nl: number;
    while ((nl = buf.indexOf("\n")) >= 0) {
      const line = buf.slice(0, nl).trim();
      buf = buf.slice(nl + 1);
      if (!line) continue;
      const msg = JSON.parse(line) as SearchResult & { done?: boolean };
      if (!msg.done) onResult(msg);
    }
    if (done) return;
  }
}

export function matchSong(song: Song, exclude?: string[], refresh = false) {
  return post<{ candidates: MatchCandidate[]; matchedAt: number }>("/api/match", {
    song,
    exclude,
    ...(refresh ? { refresh: true } : {}),
  });
}

export interface SubstituteResult {
  kind: "mapped" | "trial" | "substitute" | "none";
  song?: Song;
  candidates: MatchCandidate[];
  matchedAt: number;
}

export function substitute(song: Song) {
  return post<SubstituteResult>("/api/substitute", { song });
}

export interface SourceMapRow {
  fromKey: string;
  fromSong: Song;
  toSong: Song;
  updatedAt: number;
}

export interface SourceMapPendingRow {
  fromKey: string;
  fromSong: Song;
  createdAt: number;
  /** First candidate after filter and sort. Absent when nothing fresh is stored. */
  best?: MatchCandidate;
  /** Filtered count when a fresh list is stored; 0 means that list is empty. Absent when nothing fresh is stored. */
  candidateCount?: number;
}

export function listSourceMaps() {
  return get<{ maps: SourceMapRow[]; pending: SourceMapPendingRow[] }>("/api/source-maps");
}

export function putSourceMap(from: Song, to: Song) {
  return put<void>("/api/source-maps", { from, to });
}

export function deleteSourceMap(key: string) {
  return del<void>(`/api/source-maps?key=${encodeURIComponent(key)}`);
}

export function enqueueSourceMapPending(songs: Song[]) {
  return post<{ added: number }>("/api/source-maps/pending", { songs });
}

export function dismissSourceMapPending(key: string) {
  return del<void>(`/api/source-maps/pending?key=${encodeURIComponent(key)}`);
}

export interface TrialRow {
  fromKey: string;
  fromSong: Song;
  toSong: Song;
  createdAt: number;
  /** Unix seconds. 0 when auto-confirm is off. */
  confirmAt: number;
}

export function listTrials() {
  return get<{ trials: TrialRow[] }>("/api/source-maps/trials");
}

export function confirmTrial(key: string) {
  return post<{ ok: boolean }>("/api/source-maps/trials/confirm", { key });
}

export function rejectTrial(key: string) {
  return del<{ ok: boolean }>(`/api/source-maps/trials?key=${encodeURIComponent(key)}`);
}

export interface SourceMapSearchItem {
  fromKey: string;
  fromSong: Song;
  state: "trial" | "pending" | "mapped";
  toSong?: Song;
  /** Unix ms, from the play record. Present when recent=1. */
  lastPlayedAt?: number;
}

export function postRematch(keys: string[]) {
  return post<{ queued: number }>("/api/source-maps/rematch", { keys });
}

export function rematchStatus() {
  return get<{ pending: number; running?: string }>("/api/source-maps/rematch");
}

export function searchSourceMaps(q: string, recent = false, limit = 50) {
  const p = new URLSearchParams({ q, limit: String(limit) });
  if (recent) p.set("recent", "1");
  return get<{ items: SourceMapSearchItem[] }>(`/api/source-maps/search?${p}`);
}

export function toplists(platform: string) {
  return get<TopList[]>(`/api/toplists?${new URLSearchParams({ platform })}`);
}

export function toplistSongs(platform: string, id: string) {
  const p = new URLSearchParams({ platform, id });
  return get<Song[]>(`/api/toplists/songs?${p}`);
}

export function playlistsSearch(platform: string, q: string) {
  const p = new URLSearchParams({ platform, q });
  return get<Playlist[]>(`/api/playlists/search?${p}`);
}

export function playlistsRecommend(platform: string) {
  return get<Playlist[]>(`/api/playlists/recommend?${new URLSearchParams({ platform })}`);
}

export function playlistsCategories(platform: string) {
  return get<PlaylistCategory[]>(`/api/playlists/categories?${new URLSearchParams({ platform })}`);
}

export function playlistsCategory(platform: string, id: string, page = 1) {
  const p = new URLSearchParams({ platform, id, page: String(page) });
  return get<Playlist[]>(`/api/playlists/category?${p}`);
}

export function playlistsSongs(platform: string, id: string) {
  const p = new URLSearchParams({ platform, id });
  return get<Song[]>(`/api/playlists/songs?${p}`);
}

export function albumsSearch(platform: string, q: string) {
  const p = new URLSearchParams({ platform, q });
  return get<Playlist[]>(`/api/albums/search?${p}`);
}

export function albumsSongs(platform: string, id: string) {
  const p = new URLSearchParams({ platform, id });
  return get<Song[]>(`/api/albums/songs?${p}`);
}

export function lyrics(song: Song) {
  // from/fromSong are set when the lyrics were borrowed from another platform's matching song.
  return post<{ lrc: string; from?: string; fromSong?: string }>("/api/lyrics", { song });
}

export function downloadsList() {
  return get<DownloadTask[]>("/api/downloads");
}

export function downloadEnqueue(song: Song) {
  return post<{ id: string; exists?: boolean }>("/api/downloads", { song });
}

export function downloadRemove(id: string, deleteFile = false) {
  const q = deleteFile ? "?deleteFile=1" : "";
  return del<void>(`/api/downloads/${encodeURIComponent(id)}${q}`);
}

export function downloadRetry(id: string) {
  return post<{ id: string }>(`/api/downloads/${encodeURIComponent(id)}/retry`);
}

export function downloadMarkNotified(id: string, status: "done" | "error") {
  return post<void>(`/api/downloads/${encodeURIComponent(id)}/notified`, { status });
}

export function getLibrary() {
  return get<UserPlaylist[]>("/api/library");
}

/**
 * Who a library write is for. The sidecar records it on the row (created_by / updated_by /
 * deleted_by): `session` is the in-app assistant's conversation, `actor` is what the sidecar told
 * the window about an outside caller (`mcp:<client>`, `cli`) or `system`. Neither = the user.
 */
export interface WriteBy {
  session?: string;
  actor?: string;
}

function byHeaders(by?: WriteBy): Record<string, string> {
  const h: Record<string, string> = {};
  if (by?.session) h["X-OpenTone-Session"] = by.session;
  else if (by?.actor) h["X-OpenTone-Actor"] = by.actor;
  return h;
}

function writeReq<T>(method: string, path: string, body: unknown, by?: WriteBy) {
  return req<T>(path, {
    method,
    headers: { ...JSON_HDR, ...byHeaders(by) },
    ...(body !== undefined ? { body: JSON.stringify(body) } : {}),
  });
}

const playlistPath = (id: string) => `/api/library/playlists/${encodeURIComponent(id)}`;

/** Playlists are written one operation at a time (never as a whole list). */
export function createPlaylist(
  body: { id: string; name: string; sort?: PlaylistSort; createdAt?: number; songs?: Song[]; index?: number },
  by?: WriteBy,
) {
  return writeReq<UserPlaylist>("POST", "/api/library/playlists", body, by);
}

export function patchPlaylist(id: string, patch: { name?: string; sort?: PlaylistSort }, by?: WriteBy) {
  return writeReq<void>("PUT", playlistPath(id), patch, by);
}

/** Soft-deletes the playlist together with its songs. */
export function deletePlaylist(id: string, by?: WriteBy) {
  return writeReq<void>("DELETE", playlistPath(id), undefined, by);
}

/** New rows at the end, or at `index`. Songs already in the list are skipped. */
export function addPlaylistSongs(id: string, songs: Song[], index?: number, by?: WriteBy) {
  return writeReq<{ added: number; skipped: string[] }>("POST", `${playlistPath(id)}/songs`, { songs, ...(index != null ? { index } : {}) }, by);
}

export function removePlaylistSongs(id: string, keys: string[], by?: WriteBy) {
  return writeReq<{ removed: number }>("POST", `${playlistPath(id)}/songs/remove`, { keys }, by);
}

/** Puts these song keys first in this order; only positions change. */
export function setPlaylistOrder(id: string, keys: string[], by?: WriteBy) {
  return writeReq<void>("PUT", `${playlistPath(id)}/order`, { keys }, by);
}

export function recentPlays(limit = 200) {
  return get<PlayRecord[]>(`/api/history?limit=${limit}`);
}

export function addPlay(song: Song) {
  return post<void>("/api/history", { song });
}

export function clearPlays() {
  return del<void>("/api/history");
}

export interface BlacklistSong {
  id: string;
  source: string;
  name: string;
  artist: string;
}

export interface Blacklist {
  keywords: string[];
  songs: BlacklistSong[];
}

export function getBlacklist() {
  return get<Blacklist>("/api/blacklist");
}

export function addBlacklistKeyword(keyword: string) {
  return post<Blacklist>("/api/blacklist/keywords", { keyword });
}

export function removeBlacklistKeyword(keyword: string) {
  return del<Blacklist>(`/api/blacklist/keywords?k=${encodeURIComponent(keyword)}`);
}

export function addBlacklistSong(song: BlacklistSong) {
  return post<Blacklist>("/api/blacklist/songs", { song });
}

export function removeBlacklistSong(key: string) {
  return del<Blacklist>(`/api/blacklist/songs?key=${encodeURIComponent(key)}`);
}

export type RuleField = "title" | "artist" | "album" | "duration" | "platform" | "vip";

export interface RuleCondition {
  field: RuleField;
  op: string;
  value: string | number | boolean | Array<string | number>;
}

export interface FilterRule {
  id: string;
  name: string;
  enabled: boolean;
  match: "all" | "any";
  conditions: RuleCondition[];
  action: "hide" | "demote";
  builtin?: "keyword" | "song";
  createdAt?: number;
}

export type RuleInput = Omit<FilterRule, "id" | "createdAt" | "builtin">;

export function listRules() {
  return get<{ rules: FilterRule[] }>("/api/rules");
}

export function createRule(rule: RuleInput) {
  return post<{ rules: FilterRule[] }>("/api/rules", rule);
}

export function updateRule(id: string, rule: RuleInput) {
  return put<{ rules: FilterRule[] }>(`/api/rules/${encodeURIComponent(id)}`, rule);
}

export function deleteRule(id: string) {
  return del<{ rules: FilterRule[] }>(`/api/rules/${encodeURIComponent(id)}`);
}

/** Small JSON app state kept in the sidecar DB; null when never saved. */
export function getState<T>(key: string) {
  return get<T | null>(`/api/state/${key}`);
}

export function putState(key: string, value: unknown) {
  return put<void>(`/api/state/${key}`, value);
}

/** One SSE stream for downloads and exports: `snapshot`, then `task` and `removed` events. */
export function eventsUrl(): string {
  return `${sidecarUrl}/api/events?token=${encodeURIComponent(sidecarToken)}`;
}

export function agentEventsUrl(): string {
  return `${sidecarUrl}/api/agent/events?token=${encodeURIComponent(sidecarToken)}`;
}

export function agentAck(body: { id: string; ok: boolean; result?: unknown; error?: string }) {
  return post<void>("/api/agent/ack", body);
}

/** A model service the user saved (never the key). */
export interface AgentService {
  id: string;
  baseURL: string;
  model: string;
  hasKey: boolean;
  contextWindow?: number;
}

/** The top-level baseURL/model/hasKey/contextWindow are the active service. */
export interface AgentConfigView {
  baseURL: string;
  model: string;
  approval: string;
  hasKey: boolean;
  contextWindow?: number;
  active: string;
  services: AgentService[];
}

type AgentBody = Record<string, string | number | boolean>;

export interface AgentSession {
  id: string;
  title: string;
  createdAt: number;
  updatedAt: number;
  running?: boolean;
}

export function getAgentConfig() {
  return get<AgentConfigView>("/api/agent/config");
}

export function putAgentConfig(body: AgentBody) {
  return put<AgentConfigView>("/api/agent/config", body);
}

/** Tests the body layered over a saved service (`serviceId`), over nothing (`new: true`), or over the active one. */
export function testAgentConfig(body: AgentBody) {
  return post<{ ok: boolean; error?: { code: string; message: string; hint?: string } }>("/api/agent/config/test", body);
}

/** Test one service of a staged import (the setup confirmation) with the key it brought: the key never leaves the sidecar. */
export function testStagedService(body: { stageId: string; index: number; model?: string }) {
  return post<{ ok: boolean; error?: { code: string; message: string; hint?: string } }>("/api/agent/config/test", body);
}

export function createAgentService(body: AgentBody) {
  return post<AgentConfigView & { id: string }>("/api/agent/services", body);
}

export function updateAgentService(id: string, body: AgentBody) {
  return put<AgentConfigView & { id: string }>(`/api/agent/services/${encodeURIComponent(id)}`, body);
}

export function deleteAgentService(id: string) {
  return del<AgentConfigView>(`/api/agent/services/${encodeURIComponent(id)}`);
}

export function activateAgentService(id: string) {
  return post<AgentConfigView>(`/api/agent/services/${encodeURIComponent(id)}/activate`);
}

/** One provider card of the model form: a template (address, key page, environment variable names), no models. */
export interface AgentPreset {
  id: string;
  name?: string;
  api: string;
  env: string[];
  doc: string;
  /** Runs on this machine (Ollama, LM Studio): no key, no 「去申请 Key」. */
  local?: boolean;
}

/** GET /api/agent/presets: the pinned cards in the sidecar's order, then every other service. */
export interface AgentPresetsView {
  pinned: AgentPreset[];
  providers: AgentPreset[];
  source: string;
  fetched: string;
}

/** One model of a preset; `tool_call: false` is one the assistant cannot use. */
export interface AgentPresetModel {
  id: string;
  name?: string;
  tool_call?: boolean;
  limit?: { context?: number };
}

export interface AgentPresetDetail extends AgentPreset {
  models?: AgentPresetModel[];
}

/** A local model service that answered (GET /api/agent/detect). */
export interface AgentDetected {
  id: string;
  name: string;
  baseURL: string;
  models: string[];
}

export interface AgentDetectResult {
  found: AgentDetected[];
}

export function getAgentPresets() {
  return get<AgentPresetsView>("/api/agent/presets");
}

export function getAgentPreset(id: string) {
  return get<AgentPresetDetail>(`/api/agent/presets/${encodeURIComponent(id)}`);
}

/** What runs on this machine (Ollama 11434, LM Studio 1234, ~800 ms). Called when the form opens, never polled. */
export function detectAgentModels() {
  return get<AgentDetectResult>("/api/agent/detect");
}

export function listAgentSessions() {
  return get<{ sessions: AgentSession[] }>("/api/agent/sessions");
}

export function createAgentSession(title?: string) {
  return post<AgentSession>("/api/agent/sessions", title ? { title } : {});
}

/**
 * What the user did in the interface, written into the conversation (H1d): the model reads `text` with
 * the history on its next request; `data` is for the interface only (a card reads its state from it).
 */
export interface AgentNote {
  kind: "card_action" | "undo";
  text: string;
  /** The tool call id of the card a card_action belongs to. */
  ref?: string;
  data?: Record<string, unknown>;
  seq?: number;
  createdAt?: number;
}

export function postAgentNote(id: string, note: Pick<AgentNote, "kind" | "text" | "ref" | "data">) {
  return post<{ ok: boolean; note: AgentNote }>(`/api/agent/sessions/${encodeURIComponent(id)}/notes`, note);
}

export function getAgentSession(id: string) {
  return get<
    AgentSession & {
      pending: unknown[];
      /** Input the user sent during the running turn that the model has not seen yet (H1c). */
      queued?: string;
      messages: unknown[];
      /** Card clicks and undos, in order (H1d). */
      notes?: AgentNote[];
      contextWindow?: number;
      lastPromptTokens?: number;
    }
  >(`/api/agent/sessions/${encodeURIComponent(id)}`);
}

export function renameAgentSession(id: string, title: string) {
  return put<AgentSession>(`/api/agent/sessions/${encodeURIComponent(id)}`, { title });
}

export function deleteAgentSession(id: string) {
  return del<{ ok: boolean }>(`/api/agent/sessions/${encodeURIComponent(id)}`);
}

/** The whole conversation as stored (UI parts included). */
export function exportAgentSession(id: string) {
  return get<unknown>(`/api/agent/sessions/${encodeURIComponent(id)}/export`);
}

/** Has the sidecar write the export to a path the user picked in the system save dialog. */
export function saveAgentSessionExport(id: string, path: string) {
  return post<{ ok: boolean; path: string; bytes: number }>(`/api/agent/sessions/${encodeURIComponent(id)}/export`, { path });
}

/** Take back the input queued during the running turn. text is what was withdrawn ("" when the model already has it). */
export function withdrawAgentQueued(id: string) {
  return del<{ ok: boolean; text: string }>(`/api/agent/sessions/${encodeURIComponent(id)}/pending`);
}

export function cancelAgentTurn(id: string) {
  return post<{ ok: boolean }>(`/api/agent/sessions/${encodeURIComponent(id)}/cancel`);
}

export function answerAgentApproval(id: string, callId: string, allow: boolean) {
  return post<{ ok: boolean }>(`/api/agent/sessions/${encodeURIComponent(id)}/approvals/${encodeURIComponent(callId)}`, { allow });
}

export interface ToolListing {
  name: string;
  description: string;
  risk: string;
  schema?: unknown;
}

/** Tools a caller may see. The app agent's list is the same registry MCP and the CLI use. */
export function listTools(source: "app" | "mcp" | "cli" = "app") {
  return get<{ ok: boolean; tools: ToolListing[] }>(`/api/tools?source=${source}`);
}

export function toolSongs(refs: string[]) {
  return post<{ ok: boolean; songs: (Song | null)[] }>("/api/tools/songs", { song_refs: refs });
}

/** POST or GET that returns an ndjson body. Non-2xx throws ApiError, same as the other calls. */
export function openAgentNdjson(path: string, init: RequestInit = {}) {
  const headers = new Headers(init.headers);
  if (sidecarToken) headers.set("X-Token", sidecarToken);
  if (init.body != null && !headers.has("Content-Type")) headers.set("Content-Type", "application/json");
  return fetch(`${sidecarUrl}${path}`, { ...init, headers }).then(async (res) => {
    if (!res.ok) {
      const text = await res.text().catch(() => "");
      const err = new ApiError(res.status, text || res.statusText || `HTTP ${res.status}`);
      throw err;
    }
    return res;
  });
}

export function exportsList() {
  return get<DownloadTask[]>("/api/exports");
}

export function exportEnqueue(body: ExportRequest) {
  return post<{ id: string; ids?: string[] }>("/api/exports", body);
}

export function mcpStatus() {
  return get<MCPStatus>("/api/mcp/status");
}

export interface MCPInstallResult {
  client: "claude-desktop" | "cursor" | "workbuddy";
  path: string;
  status: "created" | "added" | "updated" | "unchanged";
  backup?: string;
  disabled?: boolean;
  /** Only with openMaster: [mcp].enabled after the call. */
  mcpEnabled?: boolean;
}

/** GET /api/mcp/clients: the clients this build can write, and whether each is installed / written. */
export interface MCPClientsResult {
  clients: {
    id: "claude-desktop" | "cursor" | "workbuddy";
    name: string;
    path: string;
    installed: boolean;
    written: boolean;
    writable: boolean;
    /** The client only reads its config at startup: it has to be restarted (Claude Desktop). */
    restart?: boolean;
    /** Extra line for the settings page: restart hint. */
    note?: string;
  }[];
  enabled: boolean;
}

export function mcpClients() {
  return get<MCPClientsResult>("/api/mcp/clients");
}

/**
 * Merge the opentone entry into the client's own config file (keeps the user's other
 * servers). openMaster also turns on [mcp].enabled — only after the confirm dialog said so.
 */
export function installMCP(client: MCPInstallResult["client"], opts: { openMaster?: boolean } = {}) {
  return post<MCPInstallResult>("/api/mcp/install", { client, openMaster: opts.openMaster === true });
}

/** One client of installAllMCP: the write result, or why this client was not written. */
export interface MCPBulkResult {
  client: MCPInstallResult["client"];
  name: string;
  path: string;
  status?: MCPInstallResult["status"];
  backup?: string;
  disabled?: boolean;
  error?: string;
}

export interface MCPBulkInstallResult {
  results: MCPBulkResult[];
  /** Only with openMaster and at least one successful write. */
  mcpEnabled?: boolean;
  /** Clients were written but [mcp].enabled could not be saved. */
  masterError?: string;
}

/**
 * Merge the opentone entry into every installed writable client at once (the first-start guide's
 * single ask). Each client is independent; the master switch opens only if one write succeeded.
 */
export function installAllMCP(opts: { openMaster?: boolean } = {}) {
  return post<MCPBulkInstallResult>("/api/mcp/install-all", { openMaster: opts.openMaster === true });
}

/** Merge the opentone entry into ~/.workbuddy/mcp.json (keeps the user's other servers). */
export function installMCPWorkBuddy() {
  return installMCP("workbuddy");
}

export function getConfig() {
  return get<HubConfig>("/api/config");
}

/** Fields left out keep their saved value. */
export function putConfig(cfg: Partial<HubConfig>) {
  return put<HubConfig>("/api/config", cfg);
}

/** The last update check, without asking GitHub. */
export function getUpdate() {
  return get<UpdateState>("/api/update");
}

/** force: the user's 检查更新. Without it the sidecar asks GitHub only when a check is due and on. */
export function checkUpdate(force = false) {
  return post<UpdateState>("/api/update/check", { force });
}

/** Stop offering this version (a newer one is offered again). "" clears it. */
export function skipUpdate(version: string) {
  return post<UpdateState>("/api/update/skip", { version });
}

export function streamUrl(song: Song): string {
  const s = base64urlJson({ ...song, platform: song.platform || song.source });
  const token = encodeURIComponent(sidecarToken);
  return `${sidecarUrl}/api/stream?s=${s}&token=${token}`;
}

/** Same-origin-readable copy of a remote cover, for sampling pixels on a canvas. */
export function coverProxyUrl(src: string): string {
  return `${sidecarUrl}/api/cover?u=${encodeURIComponent(src)}&token=${encodeURIComponent(sidecarToken)}`;
}

/** URL for a cover `<img>`. Webview CSP blocks http images other than 127.0.0.1. */
export function coverSrc(src?: string | null): string {
  if (!src) return "";
  if (src.startsWith(LOCAL_COVER_PREFIX)) {
    if (!sidecarOrigin.value) return "";
    return `${sidecarUrl}/api/local/cover/${encodeURIComponent(src.slice(LOCAL_COVER_PREFIX.length))}?token=${encodeURIComponent(sidecarToken)}`;
  }
  if (src.slice(0, 7).toLowerCase() !== "http://") return src;
  if (!sidecarOrigin.value) return "";
  return coverProxyUrl(src);
}

export function fmtDuration(sec?: number): string {
  if (sec == null || sec < 0) return "--:--";
  const m = Math.floor(sec / 60);
  const s = Math.floor(sec % 60);
  return `${m}:${s.toString().padStart(2, "0")}`;
}

export function fmtPlayCount(n?: number): string {
  if (n == null || n <= 0) return "";
  if (n >= 1e8) return `${(n / 1e8).toFixed(1)}亿`;
  if (n >= 1e4) return `${(n / 1e4).toFixed(1)}万`;
  return String(n);
}
