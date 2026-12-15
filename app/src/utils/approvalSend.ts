/**
 * The approval card's answer (F9). The click disables the buttons; they come
 * back with 「没有送达，重试」 when the POST fails, or when the step is still
 * waiting for approval `timeoutMs` after a POST that seemed to go through (the
 * turn's event stream broke, the answer was lost). Without this a card whose
 * answer got lost stayed disabled for good.
 */
export type SendState = { sent: "" | "allow" | "deny"; failed: boolean };

type Timers = { set: (fn: () => void, ms: number) => unknown; clear: (t: unknown) => void };

export const APPROVAL_ACK_MS = 10_000;

export function approvalSender(opts: {
  send: (allow: boolean) => Promise<void>;
  /** True while the step is still waiting for an answer. */
  stillPending: () => boolean;
  onChange: (s: SendState) => void;
  timeoutMs?: number;
  timers?: Timers;
}) {
  const timers: Timers = opts.timers ?? {
    set: (fn, ms) => setTimeout(fn, ms),
    clear: (t) => clearTimeout(t as ReturnType<typeof setTimeout>),
  };
  let state: SendState = { sent: "", failed: false };
  let timer: unknown;
  const set = (s: SendState) => {
    state = s;
    opts.onChange(s);
  };
  const stop = () => {
    if (timer !== undefined) timers.clear(timer);
    timer = undefined;
  };
  return {
    get state() {
      return state;
    },
    async answer(allow: boolean) {
      if (state.sent) return;
      stop();
      set({ sent: allow ? "allow" : "deny", failed: false });
      try {
        await opts.send(allow);
      } catch {
        set({ sent: "", failed: true });
        return;
      }
      timer = timers.set(() => {
        timer = undefined;
        if (opts.stillPending()) set({ sent: "", failed: true });
      }, opts.timeoutMs ?? APPROVAL_ACK_MS);
    },
    /** The step left the approval phase: the answer arrived. */
    settled() {
      stop();
    },
    dispose() {
      stop();
    },
  };
}
