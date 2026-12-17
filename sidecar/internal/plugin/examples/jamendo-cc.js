// ==OpenTonePlugin==
// @id          jamendo-cc
// @name        Jamendo（CC 音乐）
// @version     1.1.0
// @api         1
// @author      OpenTone
// @homepage    https://developer.jamendo.com/v3.0
// @description 用 Jamendo 的公开接口搜索、播放知识共享（CC）授权的音乐；自带一个公用 client_id，装上即可用，也可换成自己申请的
// @hosts       *.jamendo.com
// ==/OpenTonePlugin==

// 示例插件：演示 ot.http、设置项、ot.error 与榜单。Jamendo 的音乐以 CC 协议发布，接口文档见 @homepage。
// 接口、音频与封面分别在 api / prod-1.storage / usercontent 等 *.jamendo.com 主机上：ot.http、url() 的地址、
// 封面和播放时的跳转都必须落在 @hosts 里，所以这里写 *.jamendo.com。

const API = "https://api.jamendo.com/v3.0";
/** The bundled shared id, the same as the clientId setting's default. */
const DEFAULT_CLIENT_ID = "38d7ab83";
const WHERE = "「设置 → 音源 → Jamendo → 设置」";
const APPLY = "在 developer.jamendo.com 免费申请自己的 client_id 填在那里";

function clientId() {
  // blank (a space typed into the box) counts as not filled: the bundled default
  const id = (ot.settings.get("clientId") || "").trim() || DEFAULT_CLIENT_ID;
  if (!id) throw ot.error("unsupported", "还没有 client_id：" + WHERE + "填一个，" + APPLY);
  return id;
}

/** 429 与 Jamendo 的 client_id / 鉴权错误：公用 id 的额度用完或失效，指向用户自己的 id。 */
function quotaError(status, code) {
  return ot.error("rate_limited", "公用 client_id 的额度用完或已失效（Jamendo " + (status === 429 ? "限流" : "鉴权失败") +
    "）。去" + WHERE + "填自己的，" + APPLY);
}

async function tracks(params) {
  const r = await ot.http.get(API + "/tracks/", {
    query: { client_id: clientId(), format: "json", audioformat: "mp32", ...params },
    responseType: "json",
    timeout: 10000,
  });
  if (r.status === 429) throw quotaError(429, 0);
  if (!r.ok) {
    if (r.status === 401 || r.status === 403) throw quotaError(r.status, 0);
    throw ot.error("network", "Jamendo HTTP " + r.status);
  }
  const h = r.json && r.json.headers;
  if (!h || h.status !== "success") {
    if (h && (h.code === 5 || h.code === 6)) throw quotaError(0, h.code);
    throw ot.error("network", "Jamendo: " + ((h && h.error_message) || "bad response"));
  }
  return r.json.results || [];
}

function toSong(t) {
  return {
    id: String(t.id),
    name: t.name,
    artist: t.artist_name || "",
    album: t.album_name || "",
    albumId: t.album_id ? String(t.album_id) : "",
    duration: Number(t.duration) || 0,
    cover: t.image || t.album_image || "",
    link: t.shareurl || "",
    ext: "mp3",
    extra: t.audio ? { audio: t.audio } : {},
  };
}

module.exports = {
  settings: [
    { key: "clientId", label: "client_id", type: "text", default: "38d7ab83",
      help: "留空即使用 OpenTone 附带的公用 id；用的人多时可能被限流，可在 developer.jamendo.com 免费申请自己的填在这里",
      placeholder: "例如 1a2b3c4d" },
  ],

  async search(keyword, page, pageSize) {
    const size = Math.min(pageSize, 50);
    const list = await tracks({ search: keyword, limit: size + 1, offset: (page - 1) * size });
    return { songs: list.slice(0, size).map(toSong), hasMore: list.length > size };
  },

  async url(song) {
    let audio = song.extra && song.extra.audio;
    if (!audio) {
      const [t] = await tracks({ id: song.id });
      if (!t) throw ot.error("not_found", "Jamendo 没有这首：" + song.id);
      audio = t.audio;
    }
    if (!audio) throw ot.error("not_found", "这首没有可播放的音频");
    return { url: audio, ext: "mp3" };
  },

  async lyrics(song) {
    const [t] = await tracks({ id: song.id, include: "lyrics" });
    // Jamendo 的歌词是纯文本（没有时间轴）；主程序会照常显示
    return (t && t.lyrics) || "";
  },

  async toplists() {
    return [
      { id: "popularity_week", name: "本周热门" },
      { id: "popularity_month", name: "本月热门" },
      { id: "releasedate", name: "最新发布" },
    ];
  },

  async toplistSongs(id) {
    const order = ["popularity_week", "popularity_month", "releasedate"].includes(id) ? id : "popularity_week";
    return (await tracks({ order: order === "releasedate" ? "releasedate_desc" : order, limit: 50 })).map(toSong);
  },
};
