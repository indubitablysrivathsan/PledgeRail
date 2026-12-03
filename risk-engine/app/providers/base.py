import csv
import io
import math
import random
from abc import ABC, abstractmethod
from datetime import datetime, timedelta, timezone
from typing import Iterable, Optional

from app.models.schemas import PRICE_SCALE


class Tick:
    __slots__ = ("asset_id", "timestamp", "price", "volume", "sequence_number", "event_id", "source")

    def __init__(self, asset_id: str, timestamp: datetime, price: int, volume: Optional[float] = None,
                 sequence_number: int = 0, event_id: Optional[str] = None, source: str = "historical"):
        self.asset_id, self.timestamp, self.price, self.volume = asset_id, timestamp, price, volume
        self.sequence_number, self.event_id, self.source = sequence_number, event_id, source


class PriceProvider(ABC):
    @abstractmethod
    def history(self, asset_id: str) -> list[Tick]: ...

    @abstractmethod
    def assets(self) -> list[str]: ...


class MockPriceProvider(PriceProvider):
    """Deterministic geometric random walk (seeded) so local runs need no market data API."""

    def __init__(self, start_prices: dict[str, float] | None = None, days: int = 60, seed: int = 7, end: datetime | None = None):
        self.start = start_prices or {"MF-DEMO-EQ": 100.0, "EQ-ACME": 500.0, "BD-GSEC-34": 1000.0, "FD-BANKA-01": 1.0, "GOLD-1G": 7500.0}
        self.days, self.seed = days, seed
        self.end = end or datetime(2026, 1, 1, tzinfo=timezone.utc)

    def assets(self) -> list[str]:
        return list(self.start)

    def history(self, asset_id: str) -> list[Tick]:
        rng = random.Random(f"{self.seed}:{asset_id}")
        p, out = self.start[asset_id], []
        for i in range(self.days):
            p *= math.exp(rng.gauss(0.0002, 0.012))
            out.append(Tick(asset_id, self.end - timedelta(days=self.days - i), int(round(p * PRICE_SCALE)), rng.uniform(5e4, 2e5)))
        return out


class CSVPriceProvider(PriceProvider):
    """CSV columns: timestamp (ISO-8601), asset_id, price (INR, decimal), optional volume."""

    def __init__(self, text: str):
        self._by_asset: dict[str, list[Tick]] = {}
        reader = csv.DictReader(io.StringIO(text))
        required = {"timestamp", "asset_id", "price"}
        if not reader.fieldnames or not required.issubset(reader.fieldnames):
            raise ValueError("CSV must contain timestamp, asset_id and price columns")
        for line, row in enumerate(reader, start=2):
            try:
                ts = datetime.fromisoformat(row["timestamp"].replace("Z", "+00:00"))
                if ts.tzinfo is None:
                    ts = ts.replace(tzinfo=timezone.utc)
                asset_id = row["asset_id"].strip()
                if not asset_id:
                    raise ValueError("asset_id cannot be empty")
                raw_price = float(row["price"])
                if not math.isfinite(raw_price) or raw_price <= 0:
                    raise ValueError(f"invalid price for {asset_id}")
                price = int(round(raw_price * PRICE_SCALE))
                raw_volume = row.get("volume")
                vol = float(raw_volume) if raw_volume not in (None, "") else None
                if vol is not None and (not math.isfinite(vol) or vol < 0):
                    raise ValueError(f"invalid volume for {asset_id}")
                self._by_asset.setdefault(asset_id, []).append(Tick(asset_id, ts, price, vol))
            except (AttributeError, TypeError, ValueError) as e:
                raise ValueError(f"invalid CSV row {line}: {e}") from e
        if not self._by_asset:
            raise ValueError("CSV contains no price observations")

        for asset_id, ticks in self._by_asset.items():
            ticks.sort(key=lambda t: t.timestamp)
            if any(a.timestamp == b.timestamp for a, b in zip(ticks, ticks[1:])):
                raise ValueError(f"duplicate timestamps for {asset_id}")

    @classmethod
    def from_file(cls, path: str) -> "CSVPriceProvider":
        with open(path, encoding="utf-8") as f:
            return cls(f.read())

    def assets(self) -> list[str]:
        return list(self._by_asset)

    def history(self, asset_id: str) -> list[Tick]:
        return list(self._by_asset.get(asset_id, []))

    def all_ticks_chronological(self) -> list[Tick]:
        ticks: Iterable[Tick] = [t for v in self._by_asset.values() for t in v]
        return sorted(ticks, key=lambda t: (t.timestamp, t.asset_id))
