"""Prototype haircut methodology (NOT regulatory advice):

    haircut = floor[class] + z * daily_vol * sqrt(horizon_days[class]) + liquidity_addon
    clamped to [floor[class], configured_max[class]].

`daily_vol` is sample standard deviation of daily log returns. The liquidity add-on is
scaled by (1 - liquidity_score); when comparable volume data is unavailable, the full
maximum add-on is used conservatively. All outputs are integer basis points.
"""
import math
from dataclasses import dataclass
from typing import Optional

Z = 2.33  # one-sided 99% normal quantile; prototype assumption, not calibrated


@dataclass(frozen=True)
class ClassParams:
    floor_bps: int
    horizon_days: int
    max_addon_bps: int
    max_haircut_bps: int


DEFAULTS: dict[str, ClassParams] = {
    "MUTUAL_FUND": ClassParams(1500, 3, 500, 4000),
    "EQUITY": ClassParams(2000, 2, 800, 5000),
    "BOND": ClassParams(800, 3, 400, 3000),
    "FIXED_DEPOSIT": ClassParams(300, 5, 200, 1000),
    "GOLD": ClassParams(1000, 2, 300, 3500),
}


def haircut_bps(asset_class: str, daily_vol: Optional[float], liquidity: Optional[float],
                params: Optional[dict[str, ClassParams]] = None) -> Optional[int]:
    config = params or DEFAULTS
    cp = config.get(asset_class)
    if cp is None:
        raise ValueError(f"unsupported asset class: {asset_class}")
    if daily_vol is None:
        return None
    if not math.isfinite(daily_vol) or daily_vol < 0:
        raise ValueError("daily volatility must be finite and non-negative")
    if liquidity is not None and (not math.isfinite(liquidity) or not 0 <= liquidity <= 1):
        raise ValueError("liquidity score must be between 0 and 1")
    if cp.floor_bps < 0 or cp.horizon_days < 1 or cp.max_addon_bps < 0 or cp.max_haircut_bps < cp.floor_bps:
        raise ValueError(f"invalid haircut parameters for {asset_class}")

    stress = int(round(Z * daily_vol * math.sqrt(cp.horizon_days) * 10000))
    addon = cp.max_addon_bps if liquidity is None else int(round(cp.max_addon_bps * (1.0 - liquidity)))
    return max(cp.floor_bps, min(cp.max_haircut_bps, cp.floor_bps + stress + addon))
