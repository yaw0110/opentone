import { afterEach, describe, expect, it } from "vitest";
import { clearModelDraft, forgetDraft, readModelDraft, rememberDraft, type ModelDraft } from "./agentConfigDraft";
import { emptyServiceForm } from "./agentConfigForm";

/*
 * The model form's draft (R5, 「离开页面丢输入」): module memory only - no disk, no localStorage - and only
 * a save or 清空 drops it. The component holds the same kinds of table across mounts, so a form that is
 * unmounted and mounted again (leave the page, come back) reads the draft back.
 */
const draft = (patch: Partial<ModelDraft> = {}): ModelDraft => ({
  form: { ...emptyServiceForm(), baseURL: "https://api.deepseek.com", model: "deepseek-chat" },
  preset: "deepseek",
  models: [],
  modelsFrom: "none",
  detect: null,
  ...patch,
});

const EMPTY: ModelDraft = { form: emptyServiceForm(), preset: "", models: [], modelsFrom: "none", detect: null };

describe("model form draft", () => {
  afterEach(() => clearModelDraft());

  it("is kept across an unmount and a mount", () => {
    rememberDraft("new", draft());
    expect(readModelDraft("new").form.model).toBe("deepseek-chat");
    // another card, or a saved service, has its own slot
    expect(readModelDraft("s2b7c1a04")).toEqual(EMPTY);
  });

  it("keeps a typed key in memory, and as a snapshot", () => {
    const d = draft();
    d.form.apiKey = "sk-typed";
    rememberDraft("new", d);
    expect(readModelDraft("new").form.apiKey).toBe("sk-typed");
    d.form.apiKey = "sk-later";
    expect(readModelDraft("new").form.apiKey).toBe("sk-typed");
  });

  it("only a save (forgetDraft) or 清空 (clearModelDraft) drops it", () => {
    rememberDraft("new", draft({ form: { ...draft().form, apiKey: "sk-1" } }));
    forgetDraft("new");
    expect(readModelDraft("new")).toEqual(EMPTY);
    rememberDraft("new", draft());
    rememberDraft("s1", draft());
    expect(clearModelDraft()).toBe(2);
    expect(readModelDraft("new")).toEqual(EMPTY);
    expect(readModelDraft("s1")).toEqual(EMPTY);
  });

  it("carries the preset and the listed models", () => {
    rememberDraft("new", draft({ models: ["deepseek-chat", "deepseek-reasoner"], modelsFrom: "service" }));
    const back = readModelDraft("new");
    expect(back.models).toEqual(["deepseek-chat", "deepseek-reasoner"]);
    expect(back.modelsFrom).toBe("service");
    expect(back.preset).toBe("deepseek");
  });

  it("reads a copy: editing it does not touch the draft", () => {
    rememberDraft("new", draft({ models: ["a"] }));
    const a = readModelDraft("new");
    a.form.model = "changed";
    a.models.push("x");
    expect(readModelDraft("new").form.model).toBe("deepseek-chat");
    expect(readModelDraft("new").models).toEqual(["a"]);
  });

  it("a service that was never touched is the empty form", () => {
    expect(readModelDraft("s2b7c1a04")).toEqual(EMPTY);
  });
});
