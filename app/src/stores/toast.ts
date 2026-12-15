import { ref } from "vue";
import type { RouteLocationRaw } from "vue-router";

export type ToastKind = "info" | "success" | "warn" | "error";

/** `to` is navigated by the toast host, so stores never import the router. */
export type ToastAction = { label: string; onNavigate?: () => void } & ({ run: () => void } | { to: RouteLocationRaw });

export interface ToastItem {
  id: number;
  message: string;
  kind: ToastKind;
  /** Stays until closed. */
  sticky?: boolean;
  actions?: ToastAction[];
}

/** How long a toast stays before it fades out (the fade itself is --toast-fade in tokens.css). */
export const TOAST_MS = {
  normal: 5000,
  /** With a button to press (撤销, 查看, 去映射…): time to read and reach it. */
  action: 10000,
  error: 10000,
  /** After the pointer or focus leaves a paused toast. */
  resume: 2000,
} as const;
/** More than this many and the older ones fold into "还有 N 条". */
export const TOAST_FOLD = 4;
const KEEP = 30;

export const toasts = ref<ToastItem[]>([]);

/** @deprecated single-message compat for existing call sites */
export const toastMsg = ref("");

let seq = 0;
const timers = new Map<number, ReturnType<typeof setTimeout>>();
const paused = new Set<number>();

function forget(id: number) {
  clearTimeout(timers.get(id));
  timers.delete(id);
  paused.delete(id);
}

function schedule(id: number, ms: number) {
  clearTimeout(timers.get(id));
  timers.set(
    id,
    setTimeout(() => dismissToast(id), ms),
  );
}

/** ms before a toast goes by itself, or null for one that stays. */
export function toastDuration(t: { kind: ToastKind; sticky?: boolean; actions?: unknown[] }, ms?: number): number | null {
  if (t.sticky) return null;
  if (ms !== undefined) return ms;
  if (t.actions?.length) return TOAST_MS.action;
  return t.kind === "error" ? TOAST_MS.error : TOAST_MS.normal;
}

/** Closes a toast. Never runs its actions: swiping away an "撤销" toast does not undo. */
export function dismissToast(id: number) {
  forget(id);
  toasts.value = toasts.value.filter((t) => t.id !== id);
  if (!toasts.value.length) toastMsg.value = "";
}

/** "全部清除": every toast, sticky ones too. */
export function clearToasts() {
  for (const id of [...timers.keys()]) forget(id);
  paused.clear();
  toasts.value = [];
  toastMsg.value = "";
}

/** Hold the countdown while the pointer or focus is on the toast. */
export function pauseToast(id: number) {
  if (!toasts.value.some((t) => t.id === id)) return;
  clearTimeout(timers.get(id));
  timers.delete(id);
  paused.add(id);
}

/** Pointer or focus left: a short countdown again (sticky ones stay). */
export function resumeToast(id: number) {
  if (!paused.delete(id)) return;
  const t = toasts.value.find((x) => x.id === id);
  if (t && !t.sticky) schedule(id, TOAST_MS.resume);
}

export function toast(
  message: string,
  opts?: { kind?: ToastKind; sticky?: boolean; actions?: ToastAction[]; ms?: number },
) {
  const id = ++seq;
  const kind = opts?.kind ?? "info";
  const item: ToastItem = { id, message, kind, sticky: opts?.sticky ?? false, actions: opts?.actions };
  const all = [...toasts.value, item];
  for (const old of all.slice(0, Math.max(0, all.length - KEEP))) forget(old.id);
  toasts.value = all.slice(-KEEP);
  toastMsg.value = message;
  const ms = toastDuration(item, opts?.ms);
  if (ms !== null) schedule(id, ms);
  return id;
}
