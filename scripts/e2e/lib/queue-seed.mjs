// q1 / q1b 共用：播放队列分组的种子数据。
import { api, apiRaw } from "./harness.mjs";

const song = (id, name, artist) => ({ id, source: "e2ea", platform: "e2ea", name, artist, duration: 200 });
export const longTitle = "给周末早晨准备的一组安静温柔的民谣和独立流行，适合边做早餐边听";
export const seeded = {
  mode: "loop", currentIndex: 4,
  songs: [song("s1", "晴天", "周杰伦"), song("s2", "稻香", "周杰伦"), song("s3", "夜曲", "周杰伦"),
          song("t1", "热歌一", "歌手甲"), song("t2", "热歌二", "歌手乙"), song("t3", "热歌三", "歌手丙"), song("t4", "热歌四", "歌手丁"),
          song("p1", "通勤一", "歌手戊"), song("p2", "通勤二", "歌手己")],
  groupOf: ["session:abc", "session:abc", "session:abc", "toplist:e2ea:hot", "toplist:e2ea:hot", "toplist:e2ea:hot", "toplist:e2ea:hot", "playlist:pl1", "playlist:pl1"],
  groups: [{ key: "session:abc", kind: "session", title: longTitle }, { key: "toplist:e2ea:hot", kind: "toplist", title: "测试音源甲热歌榜" }, { key: "playlist:pl1", kind: "playlist", title: "我的通勤歌单" }],
};
export async function seed() {
  await api("/api/state/ui_mode", { method: "PUT", body: JSON.stringify("App") });
  await api("/api/state/player", { method: "PUT", body: JSON.stringify(seeded) });
}
export const savedPlayer = async () => (await apiRaw("/api/state/player")).json();
