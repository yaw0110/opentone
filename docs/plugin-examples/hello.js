// ==OpenTonePlugin==
// @id          hello-example
// @name        示例：假数据
// @version     1.0.0
// @api         1
// @author      OpenTone
// @description 最小示例：搜索返回几首虚构的歌（不调用任何接口），演示能力、设置项、ot.store 与报错
// @hosts       www.soundhelix.com
// ==/OpenTonePlugin==

// 播放地址是一段公开的示例音频。url() 返回的地址也必须在 @hosts 里（安装确认框据此告诉用户会访问哪些网站），
// 所以这里声明了它所在的 www.soundhelix.com；搜索不调用任何接口。

const SONGS = [
  { id: "h1", name: "清晨", artist: "虚构乐队", album: "示例专辑", duration: 185 },
  { id: "h2", name: "午后", artist: "虚构乐队", album: "示例专辑", duration: 201 },
  { id: "h3", name: "夜航", artist: "另一位歌手", duration: 243, vip: true },
];

module.exports = {
  // 设置项：用户在「设置 → 音源 → 设置」里填，插件用 ot.settings.get 读
  settings: [
    { key: "greeting", label: "歌名前缀", type: "text", placeholder: "可留空" },
    { key: "onlyFree", label: "只显示免费的歌", type: "switch", default: "false" },
  ],

  async search(keyword, page, pageSize) {
    const prefix = ot.settings.get("greeting");
    const onlyFree = ot.settings.get("onlyFree") === "true";
    // ot.store：跨调用、跨 VM 的小存储（模块级变量在每个 VM 里各有一份，不可靠）
    const n = Number((await ot.store.get("searches")) || "0") + 1;
    await ot.store.set("searches", String(n));
    ot.log.debug("search", keyword, "page", page, "count", n);

    const kw = keyword.trim();
    let list = SONGS.filter((s) => !kw || s.name.includes(kw) || s.artist.includes(kw));
    if (onlyFree) list = list.filter((s) => !s.vip);
    const start = (page - 1) * pageSize;
    return {
      songs: list.slice(start, start + pageSize).map((s) => ({ ...s, name: prefix ? `${prefix}${s.name}` : s.name })),
      hasMore: start + pageSize < list.length,
    };
  },

  async url(song, quality) {
    if (song.id === "h3") throw ot.error("vip_required", "示例：这首要会员");
    return { url: "https://www.soundhelix.com/examples/mp3/SoundHelix-Song-1.mp3", ext: "mp3" };
  },

  async lyrics(song) {
    return `[00:00.00]${song.name}\n[00:05.00]这是示例歌词`;
  },
};
