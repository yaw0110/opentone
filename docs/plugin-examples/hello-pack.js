// ==OpenTonePlugin==
// @id          hello-pack
// @name        示例：一个插件两个音源
// @version     1.0.0
// @api         2
// @author      OpenTone
// @description 多音源示例：两个音源共用一个文件与一段前置代码，各自搜索不同的假歌
// ==/OpenTonePlugin==

// 第一个音源段之前的所有代码是「共用前置代码」：每个音源的沙箱里都会先执行它。
// 每个音源各有一份自己的变量与 ot.store，互不可见。

const SONGS = [
  { key: "a1", name: "甲·清晨", artist: "虚构乐队甲", duration: 185 },
  { key: "b1", name: "乙·午后", artist: "虚构乐队乙", duration: 201 },
];

// 两个音源都会用到的纯函数
function pick(keys, keyword) {
  const kw = String(keyword || "").trim();
  return SONGS.filter((s) => keys.includes(s.key) && (!kw || s.name.includes(kw)));
}

// ==OpenToneSource==
// @id          hello-alpha
// @name        示例甲音源
// @hosts       www.soundhelix.com
// @description 只返回甲的歌
// ==/OpenToneSource==

module.exports = {
  settings: [{ key: "greeting", label: "歌名前缀", type: "text", placeholder: "可留空" }],
  async search(keyword, page, pageSize) {
    if (page > 1) return { songs: [], hasMore: false };
    const prefix = ot.settings.get("greeting");
    return {
      songs: pick(["a1"], keyword).slice(0, pageSize).map((s) => ({ id: s.key, name: prefix ? prefix + s.name : s.name, artist: s.artist, duration: s.duration })),
      hasMore: false,
    };
  },
  async url() {
    return { url: "https://www.soundhelix.com/examples/mp3/SoundHelix-Song-1.mp3", ext: "mp3" };
  },
};

// ==OpenToneSource==
// @id          hello-beta
// @name        示例乙音源
// @hosts       www.soundhelix.com
// @description 只返回乙的歌，不需要设置项
// ==/OpenToneSource==

module.exports = {
  async search(keyword, page, pageSize) {
    if (page > 1) return { songs: [], hasMore: false };
    return {
      songs: pick(["b1"], keyword).slice(0, pageSize).map((s) => ({ id: s.key, name: s.name, artist: s.artist, duration: s.duration })),
      hasMore: false,
    };
  },
  async url() {
    return { url: "https://www.soundhelix.com/examples/mp3/SoundHelix-Song-2.mp3", ext: "mp3" };
  },
};
