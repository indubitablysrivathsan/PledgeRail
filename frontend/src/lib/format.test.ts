import { formatBps, formatINR, formatUnits, parseINR, parseUnits } from "./format";

test("formatINR uses Indian grouping and integer paise", () => {
  expect(formatINR(40_000_000)).toBe("₹4,00,000.00");
  expect(formatINR(36_400_000)).toBe("₹3,64,000.00");
  expect(formatINR(5)).toBe("₹0.05");
  expect(formatINR(-12345)).toBe("-₹123.45");
});
test("parseINR avoids float math and rejects junk", () => {
  expect(parseINR("1800.5")).toBe(180050);
  expect(parseINR("0.07")).toBe(7);
  expect(parseINR("1e3")).toBeNull();
  expect(parseINR("-5")).toBeNull();
  expect(parseINR("1.234")).toBeNull();
});
test("units and bps", () => {
  expect(parseUnits("4000")).toBe(4_000_000_000);
  expect(parseUnits("0.000001")).toBe(1);
  expect(formatUnits(66_666_667)).toBe("66.666667");
  expect(formatBps(4945)).toBe("49.45%");
});
