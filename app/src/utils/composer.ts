type Key = { key: string; shiftKey?: boolean; metaKey?: boolean; ctrlKey?: boolean; altKey?: boolean; isComposing?: boolean; keyCode?: number };

/**
 * Enter sends; Shift+Enter is a newline; nothing sends while an input method is composing.
 * ⌘/Ctrl/Alt+Enter never send: ⌘↵ / Ctrl+↵ is the approve shortcut (S5).
 */
export function isSendKey(e: Key, composing: boolean): boolean {
  if (e.key !== "Enter" || e.shiftKey || e.metaKey || e.ctrlKey || e.altKey) return false;
  // Safari fires keydown(Enter, keyCode 229) as the IME commits, after compositionend.
  if (composing || e.isComposing || e.keyCode === 229) return false;
  return true;
}

/** ⌘↵ / Ctrl+↵: allow the pending approval. */
export function isApproveKey(e: Key): boolean {
  return e.key === "Enter" && !!(e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey;
}

/** A text field the user may be typing in (its value tells whether it holds a draft). */
export function typingValue(target: unknown): string | null {
  const t = target as { tagName?: string; isContentEditable?: boolean; value?: unknown; textContent?: unknown } | null;
  if (!t || typeof t !== "object") return null;
  const tag = typeof t.tagName === "string" ? t.tagName.toUpperCase() : "";
  if (tag === "TEXTAREA" || tag === "INPUT") return typeof t.value === "string" ? t.value : "";
  if (t.isContentEditable) return typeof t.textContent === "string" ? t.textContent : "";
  return null;
}

export type ThreadShortcutState = {
  /** The conversation view is the one on screen (not a KeepAlive-deactivated copy). */
  active: boolean;
  /** An approval card is waiting. */
  hasApproval: boolean;
  running: boolean;
  /** A dialog or drawer is open over the conversation. */
  overlay: boolean;
};

/**
 * What a window-level keydown means to the conversation (S4, S5): approve the
 * first pending card, cancel the running turn, or nothing. Never while the view
 * is inactive or the key was already handled; ⌘↵ in a text field that holds a
 * draft is left alone (it is the user's text, not a confirmation).
 */
export function threadShortcut(
  e: Key & { defaultPrevented?: boolean; target?: unknown },
  s: ThreadShortcutState,
): "approve" | "cancel" | null {
  if (!s.active || e.defaultPrevented) return null;
  if (isApproveKey(e)) {
    if (!s.hasApproval || s.overlay) return null;
    const v = typingValue(e.target);
    if (v !== null && v.trim() !== "") return null;
    return "approve";
  }
  if (e.key === "Escape" && s.running && !s.overlay) return "cancel";
  return null;
}

/** Text given back to the input box (a stopped turn's waiting input): after what is already typed, on its own line. */
export function appendReturned(draft: string, text: string): string {
  if (!text) return draft;
  return draft.trim() ? `${draft.replace(/\s+$/, "")}\n${text}` : text;
}
