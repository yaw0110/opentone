import { describe, expect, it } from "vitest";
import { ApiError, pluginFailure } from "./api";

/*
 * The sidecar refuses a request in two shapes: plugins with {"message":…} and everything that goes
 * through the agent error writer with {"ok":false,"error":{"code","message","hint"}}. The interface
 * must show the sentence in either, not "出错了（HTTP 400）".
 */
describe("pluginFailure", () => {
  it("reads the agent error shape (imports: setup inspect / apply)", () => {
    const err = new ApiError(400, JSON.stringify({ ok: false, error: { code: "invalid_args", message: "没认出可导入的内容。认得的格式：…", hint: "" } }));
    expect(pluginFailure(err)).toBe("没认出可导入的内容。认得的格式：…");
  });

  it("adds the hint when there is one", () => {
    const err = new ApiError(400, JSON.stringify({ ok: false, error: { message: "请使用 https 地址", hint: "http 只用于本机模型" } }));
    expect(pluginFailure(err)).toBe("请使用 https 地址（http 只用于本机模型）");
  });

  it("still reads the plugin shape", () => {
    expect(pluginFailure(new ApiError(400, JSON.stringify({ message: "缺 // ==OpenTonePlugin== 注释头" })))).toBe("缺 // ==OpenTonePlugin== 注释头");
  });

  it("falls back to the status when the body says nothing", () => {
    expect(pluginFailure(new ApiError(500, "<html>"))).toBe("出错了（HTTP 500）");
    expect(pluginFailure(new ApiError(0, ""))).toBe("连不上本机服务");
    expect(pluginFailure(new Error("x"))).toBe("出错了");
  });
});
