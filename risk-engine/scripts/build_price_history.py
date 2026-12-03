"""Build the risk engine's price history from real Indian market data.

Each demo asset that the backend seeds gets a real daily price series as its
history, rescaled so the last historical price equals the price the backend
seeds. Volatility, drawdown and haircut recommendations then come from real
market moves, while the demo story (Priya's fund at Rs 100, and so on) stays
unchanged.

    MF-DEMO-EQ   <- Nifty 50 index close              (equity mutual fund proxy)
    EQ-ACME      <- BSE Sensex close                   (listed share proxy)
    BD-GSEC-34   <- AMFI NAV, gilt fund 138472         (government bond proxy)
    FD-BANKA-01  <- AMFI NAV, liquid fund 138299       (fixed deposit proxy)
    GOLD-1G      <- GOLDBEES.NS close, with volume     (gold proxy)

The Nifty index is used rather than the NIFTYBEES ETF because the ETF's close
on 4 June 2024 (-2.97%) does not match the index (-5.93%).

Usage (from risk-engine/):
    python scripts/build_price_history.py \
        --nifty <nifty50_full.csv> --sensex <sensex_full.csv> \
        --feed <price_updates_ordered1.csv> --out data

Writes data/historical_prices.csv (loaded at startup when PRICE_PROVIDER=csv)
and two crash-window files for the replay and stress endpoints:
data/crash_2024_06_04.csv and data/crash_2020_03.csv.
"""
import argparse
import csv
import math
import os
from datetime import date

PRICE_SCALE = 10_000

# Must match the prices backend/internal/server/seed.go submits for each asset.
SEED_PRICES = {
    "MF-DEMO-EQ": 100.0,
    "EQ-ACME": 500.0,
    "BD-GSEC-34": 1000.0,
    "FD-BANKA-01": 1.0,
    "GOLD-1G": 7500.0,
}

FEED_MAP = {"BD-GSEC-34": "GILT_FUND", "FD-BANKA-01": "LIQUID_FUND", "GOLD-1G": "GOLDBEES"}

WINDOWS = {
    "crash_2024_06_04.csv": (date(2024, 5, 27), date(2024, 6, 10)),
    "crash_2020_03.csv": (date(2020, 3, 2), date(2020, 4, 3)),
}


def read_index(path):
    """Yahoo-style index file: Date, Close, ... -> [(timestamp, close, None)]."""
    out = []
    with open(path, newline="", encoding="utf-8") as f:
        for row in csv.DictReader(f):
            try:
                close = float(row["Close"])
            except (KeyError, TypeError, ValueError):
                continue
            if math.isfinite(close) and close > 0:
                out.append((f"{row['Date']}T15:30:00+05:30", close, None))
    return out


def read_feed(path, asset):
    """Price-update feed: price is already in 1/10,000 rupee."""
    out = []
    with open(path, newline="", encoding="utf-8") as f:
        for row in csv.DictReader(f):
            if row["asset_id"] != asset:
                continue
            price = int(row["price"]) / PRICE_SCALE
            vol = row.get("volume") or None
            if price > 0:
                out.append((row["timestamp"], price, vol))
    return out


def drop_glitches(series, window=5, limit=2.0):
    """Drop prices more than `limit` times above or below the median of their neighbours.

    The GOLDBEES feed, for example, shows the price at 1/100 for 19-20 December 2019 and
    back to normal on the 23rd: a data error, not a market move.
    """
    prices = [p for _, p, _ in series]
    kept = []
    for i, row in enumerate(series):
        around = sorted(prices[max(0, i - window):i] + prices[i + 1:i + 1 + window])
        median = around[len(around) // 2] if around else row[1]
        if 1 / limit <= row[1] / median <= limit:
            kept.append(row)
    return kept


def rebase(series, target):
    series = drop_glitches(sorted(series, key=lambda r: r[0]))
    factor = target / series[-1][1]
    return [(ts, round(p * factor, 4), vol) for ts, p, vol in series]


def write(path, rows):
    with open(path, "w", newline="", encoding="utf-8") as f:
        w = csv.writer(f, lineterminator="\n")
        w.writerow(["timestamp", "asset_id", "price", "volume"])
        for ts, asset, price, vol in sorted(rows, key=lambda r: (r[0], r[1])):
            w.writerow([ts, asset, f"{price:.4f}", vol or ""])


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--nifty", required=True)
    ap.add_argument("--sensex", required=True)
    ap.add_argument("--feed", required=True)
    ap.add_argument("--out", default="data")
    a = ap.parse_args()

    sources = {"MF-DEMO-EQ": read_index(a.nifty), "EQ-ACME": read_index(a.sensex)}
    for asset, feed_id in FEED_MAP.items():
        sources[asset] = read_feed(a.feed, feed_id)

    rows = []
    for asset, series in sources.items():
        if len(series) < 2:
            raise SystemExit(f"no usable history for {asset}")
        for ts, price, vol in rebase(series, SEED_PRICES[asset]):
            rows.append((ts, asset, price, vol))

    os.makedirs(a.out, exist_ok=True)
    write(os.path.join(a.out, "historical_prices.csv"), rows)
    for name, (start, end) in WINDOWS.items():
        window = [r for r in rows if start <= date.fromisoformat(r[0][:10]) <= end]
        write(os.path.join(a.out, name), window)

    for asset in SEED_PRICES:
        pts = [r for r in rows if r[1] == asset]
        print(f"{asset:12s} {len(pts):5d} points  {pts[0][0][:10]} to {pts[-1][0][:10]}  last Rs {pts[-1][2]}")


if __name__ == "__main__":
    main()
