import { defineStore } from "pinia";
import { ref } from "vue";
import {
  addFeed,
  inspectFeed,
  listFeeds,
  pluginFailure,
  refreshFeed,
  removeFeed,
  type FeedInspect,
  type FeedStatus,
} from "../api";
import { askFeedSubscribe } from "../ui/feedSubscribe";
import { feedLoadedCount } from "../utils/pluginView";
import { usePluginsStore } from "./plugins";

/** What a subscribe attempt came to: cancelled, failed (readable reason), or subscribed. */
export type FeedOutcome = { kind: "cancelled" } | { kind: "error"; message: string } | { kind: "ok"; feed: FeedStatus; loaded: number };

/**
 * 订阅音源: GET /api/feeds. The plugins of a subscription live in the sidecar's memory only; they show up in
 * the plugins store (origin "feed") and go with 「取消订阅」. The address is never kept here: it goes to
 * inspect and is dropped.
 */
export const useFeedsStore = defineStore("feeds", () => {
  const list = ref<FeedStatus[]>([]);
  const loaded = ref(false);
  const busy = ref(false);

  async function load() {
    try {
      list.value = (await listFeeds()).feeds ?? [];
    } finally {
      loaded.value = true;
    }
  }

  /** The sidecar said a subscription changed: its state and the plugins it provides. */
  async function changed() {
    await Promise.all([load(), usePluginsStore().refresh()]);
  }

  /** Inspect, confirm, subscribe. `input` is the new address, or the id of a subscription to look at again. */
  async function subscribe(input: { url: string } | { id: string }): Promise<FeedOutcome> {
    busy.value = true;
    let pv: FeedInspect;
    try {
      pv = await inspectFeed(input);
    } catch (err) {
      return { kind: "error", message: pluginFailure(err) };
    } finally {
      busy.value = false;
    }
    if (!(await askFeedSubscribe(pv))) return { kind: "cancelled" };
    let feed: FeedStatus;
    try {
      feed = await addFeed(pv.stageId);
    } catch (err) {
      return { kind: "error", message: pluginFailure(err) };
    }
    await changed().catch(() => {});
    return { kind: "ok", feed, loaded: feedLoadedCount(feed) };
  }

  /** Fetch again now (the state turns to loading; the sidecar announces when it is done). Returns the error, "" when started. */
  async function refresh(id: string): Promise<string> {
    try {
      await refreshFeed(id);
    } catch (err) {
      return pluginFailure(err);
    }
    await load().catch(() => {});
    return "";
  }

  /** 取消订阅: the subscription and every plugin it provided. Returns the error, "" when done. */
  async function remove(id: string): Promise<string> {
    try {
      await removeFeed(id);
    } catch (err) {
      return pluginFailure(err);
    }
    await changed().catch(() => {});
    return "";
  }

  return { list, loaded, busy, load, changed, subscribe, refresh, remove };
});
