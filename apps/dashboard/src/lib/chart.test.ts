import { describe, expect, it } from "vitest";

import { domain, labelled, number, tickLabels, ticks } from "@/lib/chart";

describe("domain", () => {
  it("runs from zero to the largest value", () => {
    expect(domain([[3, 9, null], [4]])).toEqual([0, 9]);
  });
  it("reaches below zero for a negative value", () => {
    expect(domain([[-2, 5]])).toEqual([-2, 5]);
  });
  it("keeps zero when every value is above it", () => {
    expect(domain([[100, 120]])).toEqual([0, 120]);
  });
  it("is never empty, for all zeros or no numbers at all", () => {
    expect(domain([[0, 0]])).toEqual([0, 1]);
    expect(domain([[null]])).toEqual([0, 1]);
  });
});

describe("ticks", () => {
  it("steps by 1, 2 or 5 times a power of ten", () => {
    expect(ticks(0, 100)).toEqual([0, 50, 100]);
    expect(ticks(0, 90)).toEqual([0, 50, 100]);
    expect(ticks(0, 1140)).toEqual([0, 500, 1000, 1500]);
    expect(ticks(0, 7)).toEqual([0, 2, 4, 6, 8]);
  });
  it("covers a range below zero", () => {
    expect(ticks(-2, 5)).toEqual([-2, 0, 2, 4, 6]);
  });
  it("draws a range no float can step through between its ends", () => {
    expect(ticks(0, 5e-324)).toEqual([0, 5e-324]);
    expect(ticks(-1e308, 1e308)).toEqual([-1e308, 1e308]);
  });
  it("writes a fraction without a float's tail", () => {
    expect(ticks(0, 0.3)).toEqual([0, 0.1, 0.2, 0.3]);
  });
});

describe("labelled", () => {
  it("names every category when there is room", () => {
    expect(labelled(3, 5)).toEqual([0, 1, 2]);
  });
  it("names the first and the last, and evenly between", () => {
    expect(labelled(14, 4)).toEqual([0, 5, 10, 13]);
  });
  it("drops the one before the last when they would touch", () => {
    expect(labelled(11, 4)).toEqual([0, 4, 10]);
  });
  it("names one category, and none of none", () => {
    expect(labelled(1, 1)).toEqual([0]);
    expect(labelled(0, 4)).toEqual([]);
  });
  it("names the ends with room for one", () => {
    expect(labelled(5, 1)).toEqual([0, 4]);
  });
});

describe("number and tick", () => {
  it("groups and rounds a value read beside its bar", () => {
    expect(number(1140)).toBe("1,140");
    expect(number(412.345)).toBe("412.35");
    expect(number(-3)).toBe("-3");
    expect(number(null)).toBe("");
  });
  it("never signs a zero", () => {
    expect(number(-0)).toBe("0");
    expect(number(-0.001)).toBe("0");
    expect(number(-0.005)).toBe("-0.01");
  });
  it("shortens an axis's labels while no two read alike", () => {
    expect(tickLabels([0, 25000, 50000])).toEqual(["0", "25K", "50K"]);
    expect(tickLabels([0, 500000, 1000000, 1500000])).toEqual(["0", "500K", "1M", "1.5M"]);
    expect(tickLabels([0, 0.01, 0.02, 0.03])).toEqual(["0", "0.01", "0.02", "0.03"]);
    expect(tickLabels([-0, 1])).toEqual(["0", "1"]);
    expect(tickLabels([0, 0.0002, 0.0004])).toEqual(["0", "0.0002", "0.0004"]);
    expect(tickLabels([0, 1e-7])).toEqual(["0", "0.0000001"]);
  });
});
