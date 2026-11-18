from typing import Optional, Sequence

import numpy as np
import pandas as pd


def simple_returns(prices: Sequence[float]) -> np.ndarray:
    p = np.asarray(prices, dtype=float)
    return p[1:] / p[:-1] - 1.0 if len(p) > 1 else np.array([])


def log_returns(prices: Sequence[float]) -> np.ndarray:
    p = np.asarray(prices, dtype=float)
    return np.log(p[1:] / p[:-1]) if len(p) > 1 else np.array([])


def rolling_volatility(prices: Sequence[float], window: int = 20) -> np.ndarray:
    r = pd.Series(log_returns(prices))
    return r.rolling(window).std(ddof=1).to_numpy()


def historical_volatility(prices: Sequence[float], window: Optional[int] = None) -> Optional[float]:
    """Sample std-dev of daily log returns over the last `window` returns (None if < 2 returns)."""
    r = log_returns(prices)
    if window:
        r = r[-window:]
    return float(np.std(r, ddof=1)) if len(r) >= 2 else None


def max_drawdown(prices: Sequence[float]) -> float:
    """Largest peak-to-trough decline as a positive fraction (0.12 = 12%)."""
    p = np.asarray(prices, dtype=float)
    if len(p) == 0:
        return 0.0
    peak = np.maximum.accumulate(p)
    return float(np.max((peak - p) / peak))


def current_drawdown(prices: Sequence[float]) -> float:
    p = np.asarray(prices, dtype=float)
    return float((p.max() - p[-1]) / p.max()) if len(p) else 0.0


def liquidity_score(volumes: Sequence[Optional[float]]) -> Optional[float]:
    """0..1 where 1 is liquid: recent average volume relative to the full-history average, capped.
    Returns None when volume data is unavailable."""
    v = np.array([x for x in volumes if x is not None], dtype=float)
    if len(v) < 5 or v.mean() <= 0:
        return None
    recent = v[-5:].mean()
    return float(min(1.0, recent / v.mean()))
