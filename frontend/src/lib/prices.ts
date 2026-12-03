/** Display-only age check. It must not be used to approve or block an action. */
export const MAX_DISPLAY_PRICE_AGE_MS = 24 * 60 * 60 * 1000;

export function isPriceOlderThan24Hours(timestamp: string, now = Date.now()): boolean {
  const parsed = Date.parse(timestamp);
  return Number.isFinite(parsed) && now - parsed > MAX_DISPLAY_PRICE_AGE_MS;
}
