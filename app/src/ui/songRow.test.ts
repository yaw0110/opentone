import { describe, expect, it } from "vitest";
import { rowClickPlays } from "./songRow";

const target = (onControl: boolean): EventTarget =>
  ({ closest: (sel: string) => (onControl && sel === "button, a" ? {} : null) }) as unknown as EventTarget;
const text = target(false);
const button = target(true);

describe("rowClickPlays", () => {
  it("plays on a phone-width row when the click is not on a control", () => {
    expect(rowClickPlays(true, text)).toBe(true);
  });

  it("leaves the leading play button and the more menu to their own handlers", () => {
    expect(rowClickPlays(true, button)).toBe(false);
  });

  it("does not play on a desktop click", () => {
    expect(rowClickPlays(false, text)).toBe(false);
    expect(rowClickPlays(false, button)).toBe(false);
  });
});
