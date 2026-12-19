// e2e 用的测试音源插件：只有假数据，不访问任何商业平台。音频是本机假服务器（fake/model.mjs）给的一段静音 WAV。
// 插件不声明 @hosts（不联网）；url() 给的回环地址只有在 sidecar 带 --plugin-allow-loopback 时才放行。

export function demoPlugin(port, { id = "e2edemo", name = "E2E 测试音源", version = "1.0.0", tag = "E2E" } = {}) {
  return `// ==OpenTonePlugin==
// @id          ${id}
// @name        ${name}
// @version     ${version}
// @api         1
// @author      OpenTone e2e
// @description 只有假数据：搜索返回固定的歌，播放本机测试服务器上的一段静音
// ==/OpenTonePlugin==
const AUDIO = "http://127.0.0.1:${port}/plugin-audio/";

module.exports = {
  stream: { ext: "wav" },
  settings: [
    { key: "token", label: "Token", type: "password", help: "随便填，测试服务器会记下收到的值" },
    { key: "region", label: "地区", type: "select", options: ["cn", "global"], default: "cn" },
  ],
  async search(q, page) {
    if (page > 1) return { songs: [], hasMore: false };
    return {
      songs: [
        { id: "${id}-1", name: q + "（${tag}）", artist: "测试歌手", album: "假专辑", duration: 30, extra: { n: "1" } },
        { id: "${id}-2", name: "夜曲（${tag}）", artist: "测试歌手", duration: 30 },
      ],
      hasMore: false,
    };
  },
  async url(song) {
    return { url: AUDIO + song.id + ".wav", ext: "wav", headers: { "X-E2E-Token": ot.settings.get("token") || "none" } };
  },
  async lyrics() {
    return "[00:00.00]${tag} 假歌词\\n[00:01.00]第二行";
  },
};
`;
}

/** 30 秒 8 kHz 单声道 8 位静音（WAV）。 */
export function silentWav(seconds = 30) {
  const rate = 8000, n = rate * seconds;
  const b = Buffer.alloc(44 + n, 0x80);
  b.write("RIFF", 0); b.writeUInt32LE(36 + n, 4); b.write("WAVE", 8);
  b.write("fmt ", 12); b.writeUInt32LE(16, 16); b.writeUInt16LE(1, 20); b.writeUInt16LE(1, 22);
  b.writeUInt32LE(rate, 24); b.writeUInt32LE(rate, 28); b.writeUInt16LE(1, 32); b.writeUInt16LE(8, 34);
  b.write("data", 36); b.writeUInt32LE(n, 40);
  return b;
}

// 假的「目录」音源：替代原先内置的商业平台，给 app / q1 / prod / phone / agent 等套件提供搜索、榜单、歌单与专辑。
// 数据按关键词确定地生成；同一首歌在每个音源里同名同歌手同时长，所以搜索「全部」会合并、换版本有候选。
export const CATALOG = [
  ["e2ea", "测试音源甲"], ["e2eb", "测试音源乙"], ["e2ec", "测试音源丙"], ["e2ed", "测试音源丁"],
  ["e2ee", "测试音源戊"], ["e2ef", "测试音源己"], ["e2eg", "测试音源庚"], ["e2eh", "测试音源辛"],
];

export function catalogPlugin(port, id, name) {
  return `// ==OpenTonePlugin==
// @id          ${id}
// @name        ${name}
// @version     1.0.0
// @api         1
// @author      OpenTone e2e
// @description 只有假数据：搜索、榜单、歌单、专辑都按关键词生成，播放本机测试服务器上的一段静音
// ==/OpenTonePlugin==
const AUDIO = "http://127.0.0.1:${port}/plugin-audio/";
const ID = "${id}";
const NAME = "${name}";

function parse(q) {
  const parts = String(q).trim().split(/\\s+/);
  return { title: parts[0] || "歌", artist: parts.slice(1).join(" ") || "测试歌手" };
}
function song(key, name, artist, duration) {
  return { id: ID + ":" + key, name, artist, album: name + "（专辑）", duration, extra: { key } };
}
function songsFor(q, page) {
  const { title, artist } = parse(q);
  const out = [];
  for (let i = 0; i < 20; i++) {
    const n = (page - 1) * 20 + i;
    if (n === 0) out.push(song(title + "-0", title, artist, 240));
    else if (n === 1) out.push(song(title + "-1", title + " (Live)", artist, 262));
    else out.push(song(title + "-" + n, title + " 之" + n, "歌手" + (n % 7), 180 + n));
  }
  return out;
}
const lists = (prefix, label, n) =>
  Array.from({ length: n }, (_, i) => ({ id: prefix + i, name: NAME + label + (i + 1), count: 12, playCount: 1000 * (i + 1), creator: "e2e" }));
const listSongs = (id, n) => Array.from({ length: n }, (_, i) => song(id + "-" + i, id + " 第" + (i + 1) + "首", "歌手" + (i % 5), 200 + i));

module.exports = {
  stream: { ext: "wav" },
  async search(q, page) {
    return { songs: page <= 2 ? songsFor(q, page) : [], hasMore: page < 2 };
  },
  async url(song) {
    return { url: AUDIO + encodeURIComponent(song.id) + ".wav", ext: "wav" };
  },
  async lyrics(song) {
    return "[00:00.00]" + song.name + "\\n[00:05.00]" + NAME + " 的假歌词";
  },
  async toplists() {
    return [{ id: "hot", name: NAME + "热歌榜" }, { id: "new", name: NAME + "新歌榜" }];
  },
  async toplistSongs(id) {
    return listSongs("top-" + id, 20);
  },
  async recommendPlaylists() {
    return lists("rec", "推荐歌单", 6);
  },
  async playlistCategories() {
    return [{ id: "pop", name: "流行", group: "风格", hot: true }, { id: "rock", name: "摇滚", group: "风格" }];
  },
  async categoryPlaylists(cat, page) {
    return page > 1 ? [] : lists("cat-" + cat + "-", "分类歌单", 6);
  },
  async searchPlaylists(q) {
    return lists("sq-", parse(q).title + "歌单", 3);
  },
  async playlistSongs(id) {
    return listSongs("pl-" + id, 12);
  },
  async searchAlbums(q) {
    return lists("al-", parse(q).title + "专辑", 3);
  },
  async albumSongs(id) {
    return listSongs("al-" + id, 10);
  },
};
`;
}

// 一个插件带两个音源（@api 2）：共用一个 JS 文件与一段前置代码，各自 search/url，名字里带音源 id 以便区分。
export function multiSourcePlugin(port, { id = "e2epack", name = "E2E 测试音源包", version = "1.0.0" } = {}) {
  return `// ==OpenTonePlugin==
// @id          ${id}
// @name        ${name}
// @version     ${version}
// @api         2
// @author      OpenTone e2e
// @description 两个音源共用一个 JS 文件，只有假数据
// ==/OpenTonePlugin==

// 共用前置代码：每个音源的沙箱里都会先执行
const AUDIO = "http://127.0.0.1:${port}/plugin-audio/";
function song(source, q) {
  return { id: source + "-1", name: q + "（" + source + "）", artist: "测试歌手", duration: 30 };
}

// ==OpenToneSource==
// @id          ${id}a
// @name        ${name}·甲
// @description 第一个音源
// ==/OpenToneSource==
module.exports = {
  stream: { ext: "wav" },
  settings: [{ key: "token", label: "Token", type: "password" }],
  async search(q, page) {
    return page > 1 ? { songs: [], hasMore: false } : { songs: [song("${id}a", q)], hasMore: false };
  },
  async url(s) {
    return { url: AUDIO + s.id + ".wav", ext: "wav", headers: { "X-E2E-Token": ot.settings.get("token") || "none" } };
  },
};

// ==OpenToneSource==
// @id          ${id}b
// @name        ${name}·乙
// ==/OpenToneSource==
module.exports = {
  stream: { ext: "wav" },
  async search(q, page) {
    return page > 1 ? { songs: [], hasMore: false } : { songs: [song("${id}b", q)], hasMore: false };
  },
  async url(s) {
    return { url: AUDIO + s.id + ".wav", ext: "wav" };
  },
};
`;
}
