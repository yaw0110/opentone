import { describe, expect, it } from "vitest";
import { MIN_CONTEXT_WINDOW, agentConfigBody, emptyServiceForm, serviceBody, serviceTestBody, serviceHost } from "./agentConfigForm";

describe("agent config form", () => {
  const base = { baseURL: " http://127.0.0.1:9 ", model: " fake ", approval: "ask" as const, contextWindow: "" };

  it("omits a blank key", () => {
    expect(agentConfigBody({ ...base, apiKey: "", clearKey: false })).toEqual({
      baseURL: "http://127.0.0.1:9",
      model: "fake",
      approval: "ask",
      contextWindow: 0,
    });
    expect(agentConfigBody({ ...base, apiKey: "   ", clearKey: false }).apiKey).toBeUndefined();
  });

  it("sends a typed key and an explicit clear", () => {
    expect(agentConfigBody({ ...base, apiKey: " sk-1 ", clearKey: false }).apiKey).toBe("sk-1");
    expect(agentConfigBody({ ...base, apiKey: "", clearKey: true }).apiKey).toBe("");
  });

  it("clamps context window to the minimum", () => {
    expect(agentConfigBody({ ...base, apiKey: "", clearKey: false, contextWindow: "4096" }).contextWindow).toBe(
      MIN_CONTEXT_WINDOW,
    );
  });
});

describe("service forms", () => {
  it("keeps the saved key unless a new one is typed or it is cleared", () => {
    const f = { ...emptyServiceForm(), baseURL: " https://a.example.com/v1 ", model: " m " };
    expect(serviceBody(f)).toEqual({ baseURL: "https://a.example.com/v1", model: "m", contextWindow: 0 });
    expect(serviceBody({ ...f, apiKey: " sk-1 " })).toMatchObject({ apiKey: "sk-1" });
    expect(serviceBody({ ...f, apiKey: "sk-1", clearKey: true })).toMatchObject({ clearKey: true });
    expect(serviceBody({ ...f, contextWindow: "4096" }).contextWindow).toBe(16384);
  });
  it("tests a new service over nothing, a saved one over itself", () => {
    const f = { ...emptyServiceForm(), baseURL: "http://127.0.0.1:11434/v1", model: "qwen3" };
    expect(serviceTestBody(f, null)).toEqual({ baseURL: "http://127.0.0.1:11434/v1", model: "qwen3", new: true });
    expect(serviceTestBody(f, "s1")).toEqual({ baseURL: "http://127.0.0.1:11434/v1", model: "qwen3", serviceId: "s1" });
  });
  it("shows the host of the address", () => {
    expect(serviceHost("https://aig.example.cn/api/v1")).toBe("aig.example.cn");
    expect(serviceHost("http://127.0.0.1:11434/v1")).toBe("127.0.0.1:11434");
    expect(serviceHost("not a url")).toBe("not a url");
  });
});
