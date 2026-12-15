import { defineStore } from "pinia";
import { ref } from "vue";
import { setSidecar } from "../api";
import { onSidecarEvents, sidecarInfo, type SidecarInfo } from "../platform";

export type { SidecarInfo };

export const useSidecarStore = defineStore("sidecar", () => {
  const url = ref("");
  const token = ref("");
  const alive = ref(false);
  let unsubs: (() => void)[] = [];

  function apply(info: SidecarInfo) {
    url.value = info.url;
    token.value = info.token;
    alive.value = info.alive;
    setSidecar(info.url, info.token);
  }

  async function load() {
    for (const u of unsubs) u();
    unsubs = [];
    try {
      apply(await sidecarInfo());
    } catch {
      // Not inside Tauri. `npm run dev` in a plain browser can point at a sidecar started by
      // hand (see app/README.md); production builds never take this path.
      const { VITE_SIDECAR_URL: url, VITE_SIDECAR_TOKEN: token } = import.meta.env;
      if (import.meta.env.DEV && url && token) apply({ url, token, alive: true });
      else alive.value = false;
      return;
    }
    unsubs.push(
      await onSidecarEvents({
        changed: (info) => {
          if (info?.url) apply(info);
          else alive.value = false;
        },
        exited: () => {
          alive.value = false;
        },
      }),
    );
  }

  return { url, token, alive, load };
});
