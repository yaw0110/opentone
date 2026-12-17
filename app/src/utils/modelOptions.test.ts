import { describe, expect, it } from "vitest";
import type { AgentPresetModel } from "../api";
import { detectedPick, modelOptions, presetCard, presetModels } from "./modelOptions";

/*
 * The model form's model list (R5): the service's own /models first, the catalogue second, hand typing
 * last, and never a model written into the interface. A model the catalogue says cannot call tools is
 * greyed with the reason (the assistant needs tool calls).
 */
const catalogue = (over: Partial<AgentPresetModel>[] = []): AgentPresetModel[] => [
  { id: "deepseek-chat", name: "DeepSeek Chat", tool_call: true },
  { id: "deepseek-reasoner", name: "DeepSeek Reasoner" },
  ...over.map((m) => ({ id: m.id ?? "x", ...m })),
];

describe("model options", () => {
  it("the service's own list first, in its order, nothing greyed (the catalogue does not describe it)", () => {
    const list = modelOptions({ listed: ["b-model", "a-model"], catalog: catalogue(), typed: "" });
    expect(list.map((m) => m.id)).toEqual(["b-model", "a-model"]);
    expect(list.every((m) => m.tools)).toBe(true);
    expect(list[0].source).toBe("service");
  });

  it("the catalogue when the service listed nothing", () => {
    const list = modelOptions({ listed: [], catalog: catalogue(), typed: "" });
    expect(list.map((m) => m.id)).toEqual(["deepseek-chat", "deepseek-reasoner"]);
    expect(list.every((m) => m.source === "catalog")).toBe(true);
  });

  it("greys a model the catalogue says cannot call tools, with the reason", () => {
    const list = modelOptions({ listed: [], catalog: catalogue([{ id: "embed", tool_call: false }]), typed: "" });
    const embed = list.find((m) => m.id === "embed")!;
    expect(embed.tools).toBe(false);
    expect(embed.note).toBe("不支持工具调用，助手用不了");
    expect(list.find((m) => m.id === "deepseek-chat")!.note).toBe("");
  });

  it("greys a listed model the catalogue knows to be without tool calls, and keeps the rest of the list", () => {
    const list = modelOptions({ listed: ["deepseek-chat", "embed"], catalog: catalogue([{ id: "embed", tool_call: false }]), typed: "" });
    expect(list.map((m) => [m.id, m.tools])).toEqual([
      ["deepseek-chat", true],
      ["embed", false],
    ]);
  });

  it("nothing listed and an empty catalogue: whatever was typed", () => {
    expect(modelOptions({ listed: [], catalog: [], typed: "  my-model " })).toEqual([
      { id: "my-model", name: "my-model", tools: true, note: "", source: "typed" },
    ]);
    expect(modelOptions({ listed: [], catalog: [], typed: " " })).toEqual([]);
  });

  it("a typed name that is already offered is not offered twice", () => {
    const list = modelOptions({ listed: [], catalog: catalogue(), typed: "deepseek-chat" });
    expect(list.filter((m) => m.id === "deepseek-chat")).toHaveLength(1);
  });

  it("the catalogue's name is shown, else the id", () => {
    const list = modelOptions({ listed: [], catalog: [{ id: "a", name: "A Model" }, { id: "b" }], typed: "" });
    expect(list.map((m) => m.name)).toEqual(["A Model", "b"]);
  });
});

describe("preset cards", () => {
  const view = {
    pinned: [
      { id: "ollama", name: "Ollama（本机）", api: "http://127.0.0.1:11434/v1", env: [], doc: "x", local: true },
      { id: "deepseek", name: "DeepSeek", api: "https://api.deepseek.com", env: ["DEEPSEEK_API_KEY"], doc: "https://api-docs.deepseek.com" },
    ],
    providers: [{ id: "aaa", name: "AAA", api: "https://aaa.example.com/v1", env: ["AAA_API_KEY"], doc: "" }],
  };

  it("the pinned ones in the sidecar's order, then 「更多」, then 「其它」", () => {
    const cards = presetCard(view, "");
    expect(cards.map((c) => c.id)).toEqual(["ollama", "deepseek", "aaa", "other"]);
    expect(cards[3].name).toBe("其它（自己填地址）");
  });

  it("a search narrows 「更多」 by name, id or host, and never hides the pinned or 「其它」", () => {
    expect(presetCard(view, "aaa").map((c) => c.id)).toEqual(["ollama", "deepseek", "aaa", "other"]);
    expect(presetCard(view, "example").map((c) => c.id)).toEqual(["ollama", "deepseek", "aaa", "other"]);
    expect(presetCard(view, "zzz").map((c) => c.id)).toEqual(["ollama", "deepseek", "other"]);
    expect(presetCard(view, "本机").map((c) => c.id)).toEqual(["ollama", "deepseek", "other"]);
  });

  it("the address and the key page come from the card; a local one needs no key", () => {
    const cards = presetCard(view, "");
    expect(cards[1]).toMatchObject({ baseURL: "https://api.deepseek.com", doc: "https://api-docs.deepseek.com", local: false });
    expect(cards[0]).toMatchObject({ local: true, needsKey: false });
  });
});

describe("models of a preset", () => {
  it("id order is the sidecar's; here it keeps the order and copies tool_call", () => {
    expect(presetModels({ id: "p", name: "P", api: "https://x", env: [], doc: "", models: [{ id: "b", tool_call: false }, { id: "a" }] })).toEqual([
      { id: "b", name: "b", tool_call: false },
      { id: "a", name: "a" },
    ]);
  });

  it("a provider without its models is an empty list, not undefined", () => {
    expect(presetModels({ id: "p", name: "P", api: "https://x", env: [], doc: "" })).toEqual([]);
  });
});

describe("a detected local model, used", () => {
  const found = {
    id: "ollama",
    name: "Ollama（本机）",
    baseURL: "http://127.0.0.1:11434/v1",
    models: ["qwen3:8b", "llama3.2"],
  };

  it("「本机有 Ollama，N 个模型」 and a pick that fills the form", () => {
    const d = detectedPick(found);
    expect(d.title).toBe("本机有 Ollama（本机），2 个模型");
    expect(d.pick()).toMatchObject({
      baseURL: "http://127.0.0.1:11434/v1",
      model: "qwen3:8b",
      preset: "ollama",
      models: ["qwen3:8b", "llama3.2"],
      modelsFrom: "service",
    });
  });

  it("a pick of another model of the same service", () => {
    const d = detectedPick(found);
    expect(d.pick("llama3.2")).toMatchObject({ model: "llama3.2", baseURL: "http://127.0.0.1:11434/v1" });
  });
});
