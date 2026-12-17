import { defineStore } from "pinia";
import { ref } from "vue";
import { getState, putState } from "../api";

/** Agent mode: full-window chat with the workspace. App mode: sidebar navigation and pages. */
export type UiMode = "agent" | "app";

const MODE_KEY = "ui_mode";
const SESSION_KEY = "agent_last_session";

let wantAgent = false;

/** The old /chat route: open Agent mode (now or once the store has loaded). */
export function requestAgentMode() {
  wantAgent = true;
  try {
    useUiStore().setMode("agent");
  } catch {
    /* pinia not ready yet; init() picks it up */
  }
}

export const useUiStore = defineStore("ui", () => {
  /** App by default, so people who never asked for the agent see what they saw before. */
  const mode = ref<UiMode>("app");
  const loaded = ref(false);
  /** The user (or a route) chose a mode: kv ui_mode has a value, so an import must not switch it. */
  const chosen = ref(false);
  /** Session to reopen after a full reload. */
  const lastSession = ref("");

  async function init() {
    if (loaded.value) return;
    try {
      const [m, s] = await Promise.all([getState<string>(MODE_KEY), getState<string>(SESSION_KEY)]);
      if (!wantAgent && (m === "agent" || m === "app")) {
        mode.value = m;
        chosen.value = true;
      }
      if (typeof s === "string") lastSession.value = s;
    } catch {
      /* keep the defaults */
    }
    if (wantAgent) {
      mode.value = "agent";
      chosen.value = true;
    }
    loaded.value = true;
  }

  function setMode(next: UiMode) {
    if (mode.value === next && chosen.value) return;
    mode.value = next;
    chosen.value = true;
    void putState(MODE_KEY, next).catch(() => {});
  }

  /**
   * R9: a model configured through the guide or an import puts a user who never chose a mode into
   * Agent mode, and writes the kv. A mode already saved stays exactly as it is.
   */
  function adoptAgentMode() {
    if (chosen.value) return;
    setMode("agent");
  }

  function rememberSession(id: string) {
    if (lastSession.value === id) return;
    lastSession.value = id;
    void putState(SESSION_KEY, id).catch(() => {});
  }

  /** Phone: the navigation drawer is out. `drawerPull` is its share (0–1) while a finger drags it. */
  const drawerOpen = ref(false);
  /** Agent mode's body: the conversation or the list of sessions. */
  const agentView = ref<"chat" | "sessions">("chat");
  const drawerPull = ref<number | null>(null);
  function openDrawer() {
    drawerOpen.value = true;
  }
  function closeDrawer() {
    drawerOpen.value = false;
  }

  return { mode, loaded, chosen, lastSession, init, setMode, adoptAgentMode, rememberSession, drawerOpen, drawerPull, openDrawer, closeDrawer, agentView };
});
