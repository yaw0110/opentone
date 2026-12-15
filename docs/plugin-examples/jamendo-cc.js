// ==OpenTonePlugin==
// @id          jamendo-cc
// @name        Jamendo（CC 音乐）
// @version     1.0.0
// @api         1
// @author      OpenTone
// @homepage    https://developer.jamendo.com/v3.0
// @description 用 Jamendo 的公开接口搜索、播放知识共享（CC）授权的音乐；需要你自己在 Jamendo 开发者网站免费申请的 client_id
// @hosts       *.jamendo.com
// ==/OpenTonePlugin==

// 示例插件：演示 ot.http、设置项、ot.error 与榜单。Jamendo 的音乐以 CC 协议发布，接口文档见 @homepage。
// 接口、音频与封面分别在 api / prod-1.storage / usercontent 等 *.jamendo.com 主机上：ot.http、url() 的地址、
// 封面和播放时的跳转都必须落在 @hosts 里，所以这里写 *.jamendo.com。

const API = "https://api.jamendo.com/v3.0";

function clientId() {
  const id = ot.settings.get("clientId").trim();
  if (!id) throw ot.error("unsupported", "还没有填 client_id：在「设置 → 音源 → Jamendo → 设置」里填");
  return id;
}

async function tracks(params) {
  const r = await ot.http.get(API + "/tracks/", {
    query: { client_id: clientId(), format: "json", audioformat: "mp32", ...params },
    responseType: "json",
    timeout: 10000,
  });
  if (r.status === 429) throw ot.error("rate_limited", "Jamendo 限流");
  if (!r.ok) throw ot.error("network", "Jamendo HTTP " + r.status);
  const h = r.json && r.json.headers;
  if (!h || h.status !== "success") throw ot.error("network", "Jamendo: " + ((h && h.error_message) || "bad response"));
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
    { key: "clientId", label: "client_id", type: "text", help: "在 developer.jamendo.com 免费注册应用后得到", placeholder: "例如 1a2b3c4d" },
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
