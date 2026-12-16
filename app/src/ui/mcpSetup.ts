import { ref } from "vue";
import type { MCPSetupId } from "../utils/mcpSetup";

export interface MCPSetupReq {
  id: MCPSetupId;
  /** The client's display name (Claude Desktop, Cursor, WorkBuddy). */
  name: string;
  /** The client's config file, shown in the dialog. */
  path: string;
  /** [mcp].enabled right now: off means the dialog also offers to open it. */
  masterOn: boolean;
  /** [mcp].allowDownload right now: the dialog states it as it is, whatever it is. */
  allowDownload: boolean;
  choose: (ok: boolean) => void;
}

/** The one one-click-setup confirmation (MCPSetupDialog, mounted in App.vue). */
export const mcpSetupRequest = ref<MCPSetupReq | null>(null);

/**
 * Ask the user to confirm writing OpenTone's MCP entry into a client's config.
 * Resolves true only when the user confirmed; cancel, Escape and a newer request all
 * give false, and nothing is written. A newer request declines the one still open.
 */
export function askMCPSetup(client: {
  id: MCPSetupId;
  name: string;
  path: string;
  masterOn: boolean;
  allowDownload: boolean;
}): Promise<boolean> {
  mcpSetupRequest.value?.choose(false);
  return new Promise((resolve) => {
    let done = false;
    const finish = (ok: boolean) => {
      if (done) return;
      done = true;
      if (mcpSetupRequest.value?.choose === finish) mcpSetupRequest.value = null;
      resolve(ok);
    };
    mcpSetupRequest.value = { ...client, choose: finish };
  });
}
