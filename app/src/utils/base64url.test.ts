import { describe, expect, it } from "vitest";
import { base64urlJson, base64urlUtf8 } from "./base64url";

describe("base64url", () => {
  it("encodes Chinese JSON without padding", () => {
    const s = base64urlJson({ name: "稻香", artist: "周杰伦" });
    expect(s).not.toMatch(/[=+/]/);
    expect(base64urlUtf8("中文")).toBe("5Lit5paH");
  });
});