import { reactive } from "vue";
import type { PlatformInfo } from "./api";

/** Filled from `/api/platforms`; the sidecar registry is the only platform list. */
export const platformInfos = reactive<PlatformInfo[]>([]);

export function setPlatformInfos(list: PlatformInfo[]) {
  platformInfos.splice(0, platformInfos.length, ...list);
}

export function platformLabel(id: string) {
  return platformInfos.find((p) => p.id === id)?.name ?? id;
}
