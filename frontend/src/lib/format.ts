/** Money is integer paise; never use floats for amounts. */
export function formatINR(paise: number): string {
  const neg = paise < 0;
  const abs = Math.abs(Math.trunc(paise));
  const rupees = Math.floor(abs / 100).toString();
  const p = (abs % 100).toString().padStart(2, "0");
  // Indian digit grouping: last 3, then groups of 2
  const last3 = rupees.slice(-3);
  const rest = rupees.slice(0, -3).replace(/\B(?=(\d{2})+(?!\d))/g, ",");
  return `${neg ? "-" : ""}₹${rest ? rest + "," : ""}${last3}.${p}`;
}

/** Parse a decimal rupee string ("1800.50") to paise without floating-point math. */
export function parseINR(s: string): number | null {
  const m = /^\s*(\d{1,12})(?:\.(\d{1,2}))?\s*$/.exec(s);
  if (!m) return null;
  return parseInt(m[1], 10) * 100 + parseInt((m[2] ?? "").padEnd(2, "0") || "0", 10);
}

export const UNIT_SCALE = 1_000_000;
export function parseUnits(s: string): number | null {
  const m = /^\s*(\d{1,9})(?:\.(\d{1,6}))?\s*$/.exec(s);
  if (!m) return null;
  return parseInt(m[1], 10) * UNIT_SCALE + parseInt((m[2] ?? "").padEnd(6, "0") || "0", 10);
}
export function formatUnits(micro: number): string {
  const whole = Math.floor(micro / UNIT_SCALE);
  const frac = (micro % UNIT_SCALE).toString().padStart(6, "0").replace(/0+$/, "");
  return frac ? `${whole.toLocaleString("en-IN")}.${frac}` : whole.toLocaleString("en-IN");
}

export const formatBps = (bps: number): string => `${(bps / 100).toFixed(2)}%`;
export const formatPrice = (p: number): string => `₹${(p / 10000).toFixed(4)}`;
export const formatDate = (s?: string): string => (s ? new Date(s).toLocaleString("en-IN") : "—");
