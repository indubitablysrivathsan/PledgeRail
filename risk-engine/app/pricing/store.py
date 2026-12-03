from datetime import datetime, timezone
from typing import Optional

from app.providers.base import Tick


class PriceRejected(Exception):
    def __init__(self, code: str, reason: str):
        super().__init__(reason)
        self.code, self.reason = code, reason


class PriceStore:
    """Per-asset price history with validation. Indicative only; the ledger is authoritative."""

    def __init__(self, max_age_s: int = 86400, check_age: bool = True, max_points: int = 1000):
        self.max_age_s, self.check_age, self.max_points = max_age_s, check_age, max_points
        self._h: dict[str, list[Tick]] = {}

    def validate(self, asset_id: str, price: int, ts: datetime, now: Optional[datetime] = None,
                 sequence_number: int = 0) -> None:
        now = now or datetime.now(timezone.utc)
        if ts.tzinfo is None:
            ts = ts.replace(tzinfo=timezone.utc)
        if price <= 0:
            raise PriceRejected("REJECTED_INVALID", "price must be positive")
        if ts > now.replace(microsecond=0) and (ts - now).total_seconds() > 300:
            raise PriceRejected("REJECTED_INVALID", "timestamp is in the future")
        if self.check_age and (now - ts).total_seconds() > self.max_age_s:
            raise PriceRejected("REJECTED_STALE", "price older than allowed age")
        last = self.latest(asset_id)
        if last:
            if sequence_number > 0 and last.sequence_number > 0 and sequence_number <= last.sequence_number:
                raise PriceRejected("REJECTED_STALE", "sequence number is not newer than latest")
            if ts < last.timestamp or (ts == last.timestamp and (sequence_number == 0 or sequence_number <= last.sequence_number)):
                raise PriceRejected("REJECTED_STALE", "out-of-order: older than latest known price")

    def add(self, tick: Tick) -> None:
        h = self._h.setdefault(tick.asset_id, [])
        h.append(tick)
        if len(h) > self.max_points:
            del h[:-self.max_points]

    def seed(self, ticks: list[Tick]) -> None:
        ordered = sorted(ticks, key=lambda t: (t.timestamp, t.sequence_number))
        for t in ordered:
            self.add(t)

    def latest(self, asset_id: str) -> Optional[Tick]:
        h = self._h.get(asset_id)
        return h[-1] if h else None

    def history(self, asset_id: str, limit: Optional[int] = None) -> list[Tick]:
        h = self._h.get(asset_id, [])
        return list(h[-limit:] if limit else h)

    def change_bps(self, asset_id: str) -> Optional[int]:
        h = self._h.get(asset_id, [])
        if len(h) < 2 or h[-2].price == 0:
            return None
        return int(round((h[-1].price - h[-2].price) * 10000 / h[-2].price))

    def assets(self) -> list[str]:
        return list(self._h)
