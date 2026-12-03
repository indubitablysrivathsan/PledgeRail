from typing import Optional, Sequence

import numpy as np
import pandas as pd


def _prices(values: Sequence[float]) -> np.ndarray:
    p = np.asarray(values, dtype=float)
    if not np.isfinite(p).all() or np.any(p <= 0):
        raise ValueError("prices must be finite and positive")
    return p


def simple_returns(prices: Sequence[float]) -> np.ndarray:
    p = _prices(prices)
    return p[1:] / p[:-1] - 1.0 if len(p) > 1 else np.array([])


def log_returns(prices: Sequence[float]) -> np.ndarray:
    p = _prices(prices)
    return np.log(p[1:] / p[:-1]) if len(p) > 1 else np.array([])


def rolling_volatility(prices: Sequence[float], window: int = 20) -> np.ndarray:
    if window < 2:
        raise ValueError("volatility window must be at least 2 returns")
    r = pd.Series(log_returns(prices))
    return r.rolling(window, min_periods=window).std(ddof=1).to_numpy()


def historical_volatility(prices: Sequence[float], window: Optional[int] = None) -> Optional[float]:
    """Sample standard deviation of the last `window` log returns; prices must be daily closes."""
    if window is not None and window < 2:
        raise ValueError("volatility window must be at least 2 returns")
    r = log_returns(prices)
    if window:
        r = r[-window:]
    return float(np.std(r, ddof=1)) if len(r) >= 2 else None


def max_drawdown(prices: Sequence[float]) -> float:
    """Largest peak-to-trough decline as a positive fraction (0.12 = 12%)."""
    p = _prices(prices)
    if len(p) == 0:
        return 0.0
    peak = np.maximum.accumulate(p)
    return float(np.max((peak - p) / peak))


def current_drawdown(prices: Sequence[float]) -> float:
    p = _prices(prices)
    return float((p.max() - p[-1]) / p.max()) if len(p) else 0.0


def liquidity_score(volumes: Sequence[Optional[float]]) -> Optional[float]:
    """Recent five-session volume / full-history average, capped to 0..1.

    This is a volume-activity proxy, not market depth or a true liquidity measure.
    Volume inputs must represent comparable per-session traded volume.
    """
    if len(volumes) < 5 or any(x is None for x in volumes[-5:]):
        return None
    values = [x for x in volumes if x is not None]
    if not values:
        return None
    v = np.asarray(values, dtype=float)
    if not np.isfinite(v).all() or np.any(v < 0):
        raise ValueError("volumes must be finite and non-negative")
    if len(v) < 5 or v.mean() <= 0:
        return None
    recent = v[-5:].mean()
    return float(min(1.0, recent / v.mean()))
