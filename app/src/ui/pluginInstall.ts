import { ref } from "vue";
import type { PluginPreview } from "../api";

export interface PluginInstallReq {
  preview: PluginPreview;
  /** app | mcp | cli for an AI install; undefined when the user is installing by hand. */
  source?: string;
  /** Epoch ms after which it counts as declined (AI installs only). */
  deadline?: number;
  choose: (ok: boolean) => void;
}

/** The one install confirmation (PluginInstallDialog, mounted in App.vue). */
export const pluginInstallRequest = ref<PluginInstallReq | null>(null);

/**
 * Ask the user to confirm installing preview. Resolves false on cancel, or when ms elapses (AI
 * installs: the sidecar waits 70 s). A newer request declines the one still open.
 */
export function askPluginInstall(preview: PluginPreview, opts: { source?: string; ms?: number } = {}): Promise<boolean> {
  pluginInstallRequest.value?.choose(false);
  return new Promise((resolve) => {
    let done = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const finish = (ok: boolean) => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      if (pluginInstallRequest.value?.choose === finish) pluginInstallRequest.value = null;
      resolve(ok);
    };
    if (opts.ms) timer = setTimeout(() => finish(false), opts.ms);
    pluginInstallRequest.value = {
      preview,
      source: opts.source,
      deadline: opts.ms ? Date.now() + opts.ms : undefined,
      choose: finish,
    };
  });
}
