import { agentAck, agentEventsUrl } from "../api";

export interface AgentCommand {
  id: string;
  op: string;
  args: Record<string, unknown>;
  /** app | mcp | cli, when the sidecar sent one. */
  source?: string;
  /** The in-app agent session that issued it (only with source app). */
  session?: string;
  /** Who an outside caller is (`cli`, or `mcp:<client>` with the name URL-escaped), for the rows the window writes for it. */
  by?: string;
}

export type AgentReply = { ok: boolean; result?: unknown; error?: string };

/**
 * Subscribe to agent commands. Reconnects with backoff, same as the download event stream.
 * Returns a stop function.
 */
export function connectAgent(
  run: (cmd: AgentCommand) => Promise<AgentReply>,
  /** Other events on the same stream: "plugins" ({id, action}) after a 音源插件 was installed, switched or removed. */
  on: Record<string, (data: unknown) => void> = {},
): () => void {
  let stopped = false;
  let es: EventSource | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let retry = 0;

  function connect() {
    if (stopped) return;
    try {
      es = new EventSource(agentEventsUrl());
    } catch {
      return again();
    }
    es.addEventListener("command", (ev) => {
      retry = 0;
      let cmd: AgentCommand;
      try {
        cmd = JSON.parse((ev as MessageEvent).data) as AgentCommand;
      } catch {
        return;
      }
      if (!cmd?.id || !cmd.op) return;
      const args = cmd.args && typeof cmd.args === "object" ? cmd.args : {};
      const source = cmd.source === "app" || cmd.source === "mcp" || cmd.source === "cli" ? cmd.source : undefined;
      const session = source === "app" && typeof cmd.session === "string" && cmd.session !== "" ? cmd.session : undefined;
      const by = source && source !== "app" && typeof cmd.by === "string" && /^(cli|mcp(:[^\s]{1,300})?)$/.test(cmd.by) ? cmd.by : undefined;
      void Promise.resolve(run({ id: cmd.id, op: cmd.op, args, source, session, by }))
        .then((res) => agentAck({ id: cmd.id, ok: res.ok, result: res.result, error: res.error }))
        .catch((err: unknown) =>
          agentAck({
            id: cmd.id,
            ok: false,
            error: err instanceof Error ? err.message : "操作失败",
          }),
        );
    });
    for (const [name, fn] of Object.entries(on)) {
      es.addEventListener(name, (ev) => {
        let data: unknown;
        try {
          data = JSON.parse((ev as MessageEvent).data);
        } catch {
          return;
        }
        fn(data);
      });
    }
    es.onerror = again;
  }

  function again() {
    es?.close();
    es = null;
    if (!stopped) timer = setTimeout(connect, Math.min(10_000, 500 * 2 ** retry++));
  }

  connect();
  return () => {
    stopped = true;
    clearTimeout(timer);
    es?.close();
  };
}
