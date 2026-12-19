import { ref } from "vue";
import type { FeedInspect } from "../api";

export interface FeedSubscribeReq {
  inspect: FeedInspect;
  choose: (ok: boolean) => void;
}

/** The one subscribe confirmation (FeedSubscribeDialog, mounted in App.vue). */
export const feedSubscribeRequest = ref<FeedSubscribeReq | null>(null);

/** Ask the user to confirm a subscription. Resolves false on cancel; a newer request declines the open one. */
export function askFeedSubscribe(inspect: FeedInspect): Promise<boolean> {
  feedSubscribeRequest.value?.choose(false);
  return new Promise((resolve) => {
    let done = false;
    const finish = (ok: boolean) => {
      if (done) return;
      done = true;
      if (feedSubscribeRequest.value?.choose === finish) feedSubscribeRequest.value = null;
      resolve(ok);
    };
    feedSubscribeRequest.value = { inspect, choose: finish };
  });
}
