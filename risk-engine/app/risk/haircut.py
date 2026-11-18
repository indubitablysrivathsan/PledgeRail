"""Prototype haircut methodology (NOT regulatory advice):

    haircut = floor[class] + z * daily_vol * sqrt(horizon_days[class]) + liquidity_addon
    clamped to [floor[class], regulatory_max[class]]

z = 2.33 (one-sided 99%). daily_vol is the sample std-dev of daily log returns. The liquidity
add-on is 0..max_addon scaled by (1 - liquidity_score); if no volume data it is max_addon/2.
All outputs are integer basis points.
"""
import math
from dataclasses import dataclass
from typing import Optional

Z = 2.33


@dataclass(frozen=True)
class ClassParams:
    floor_bps: int
    horizon_days: int
    max_addon_bps: int
    regulatory_max_bps: int


DEFAULTS: dict[str, ClassParams] = {
    "MUTUAL_FUND": ClassParams(1500, 3, 500, 4000),
    "EQUITY": ClassParams(2000, 2, 800, 5000),
    "BOND": ClassParams(800, 3, 400, 3000),
    "FIXED_DEPOSIT": ClassParams(300, 5, 200, 1000),
    "GOLD": ClassParams(1000, 2, 300, 3500),
}


def asset_class_for(asset_id: str) -> str:
    p = asset_id.upper()
    for prefix, cls in (("MF-", "MUTUAL_FUND"), ("EQ-", "EQUITY"), ("BD-", "BOND"), ("FD-", "FIXED_DEPOSIT"), ("GOLD", "GOLD")):
        if p.startswith(prefix):
            return cls
    return "EQUITY"


def haircut_bps(asset_class: str, daily_vol: Optional[float], liquidity: Optional[float], params: Optional[dict[str, ClassParams]] = None) -> int:
    cp = (params or DEFAULTS).get(asset_class) or DEFAULTS["EQUITY"]
    stress = 0 if daily_vol is None else int(round(Z * daily_vol * math.sqrt(cp.horizon_days) * 10000))
    addon = cp.max_addon_bps // 2 if liquidity is None else int(round(cp.max_addon_bps * (1.0 - liquidity)))
    return max(cp.floor_bps, min(cp.regulatory_max_bps, cp.floor_bps + stress + addon))
