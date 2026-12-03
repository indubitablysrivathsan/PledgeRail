import os
import sqlite3
from contextlib import contextmanager
from datetime import datetime, timezone
from typing import Optional

from app.providers.base import Tick


class PriceRepository:
    """Durable store for accepted live price ticks."""

    def __init__(self, path: str):
        self.path = path
        if path != ":memory:":
            os.makedirs(os.path.dirname(os.path.abspath(path)), exist_ok=True)
        with self._connect() as db:
            db.execute("""CREATE TABLE IF NOT EXISTS price_ticks (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                event_id TEXT UNIQUE,
                asset_id TEXT NOT NULL,
                timestamp TEXT NOT NULL,
                price INTEGER NOT NULL,
                volume REAL,
                sequence_number INTEGER NOT NULL DEFAULT 0,
                source TEXT NOT NULL DEFAULT 'publisher'
            )""")
            db.execute("CREATE INDEX IF NOT EXISTS idx_price_ticks_asset_time ON price_ticks(asset_id, timestamp, id)")

    @contextmanager
    def _connect(self):
        db = sqlite3.connect(self.path, timeout=10)
        db.row_factory = sqlite3.Row
        try:
            yield db
            db.commit()
        except Exception:
            db.rollback()
            raise
        finally:
            db.close()

    def has_event(self, event_id: str) -> bool:
        with self._connect() as db:
            return db.execute("SELECT 1 FROM price_ticks WHERE event_id = ?", (event_id,)).fetchone() is not None

    def save(self, tick: Tick) -> bool:
        """Insert once; False means this event ID is already persisted."""
        try:
            with self._connect() as db:
                db.execute("""INSERT INTO price_ticks
                    (event_id, asset_id, timestamp, price, volume, sequence_number, source)
                    VALUES (?, ?, ?, ?, ?, ?, ?)""",
                    (tick.event_id, tick.asset_id, tick.timestamp.astimezone(timezone.utc).isoformat(), tick.price,
                     tick.volume, tick.sequence_number, tick.source))
            return True
        except sqlite3.IntegrityError:
            return False

    def latest(self, limit_per_asset: int) -> list[Tick]:
        with self._connect() as db:
            rows = db.execute("""SELECT event_id, asset_id, timestamp, price, volume, sequence_number, source
                FROM (
                    SELECT *, ROW_NUMBER() OVER (PARTITION BY asset_id ORDER BY timestamp DESC, id DESC) AS rn
                    FROM price_ticks
                ) WHERE rn <= ? ORDER BY asset_id, timestamp, id""", (limit_per_asset,)).fetchall()
        return [Tick(r["asset_id"], datetime.fromisoformat(r["timestamp"]), r["price"], r["volume"],
                     r["sequence_number"], r["event_id"], r["source"]) for r in rows]
