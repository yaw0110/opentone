import { eventsUrl, type DownloadTask } from "../api";

export interface EventHandlers {
  /** Full state; sent on every (re)connect. */
  snapshot(downloads: DownloadTask[], exports: DownloadTask[]): void;
  /** One task changed; `kind` says whether it is a download or an export. */
  task(task: DownloadTask): void;
  removed(id: string): void;
}

/**
 * Subscribe to the sidecar's task events. Reconnects with backoff; every reconnect starts with
 * a fresh snapshot, so nothing needs to be fetched separately. Returns a stop function.
 */
export function connectEvents(h: EventHandlers): () => void {
  let stopped = false;
  let es: EventSource | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let retry = 0;
  const on = <T>(name: string, fn: (data: T) => void) =>
    es!.addEventListener(name, (ev) => {
      retry = 0;
      try {
        fn(JSON.parse((ev as MessageEvent).data) as T);
      } catch {
        /* a malformed event is skipped; the next snapshot corrects any drift */
      }
    });

  function connect() {
    if (stopped) return;
    try {
      es = new EventSource(eventsUrl());
    } catch {
      return again();
    }
    on<{ downloads: DownloadTask[]; exports: DownloadTask[] }>("snapshot", (s) => h.snapshot(s.downloads ?? [], s.exports ?? []));
    on<DownloadTask>("task", h.task);
    on<{ id: string }>("removed", (r) => h.removed(r.id));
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
