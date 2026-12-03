import hashlib
from contextlib import contextmanager
import json
import logging
import os
import sqlite3
import time
from datetime import datetime, timezone
from typing import Callable, Optional

import httpx

from app.config.settings import Settings
from app.models.schemas import RevalueRequest, SubmissionResult

log = logging.getLogger("risk.publisher")


def make_event_id(asset_id: str, ts_iso: str, price: int, seq: int = 0) -> str:
    """Deterministic: the same market event always yields the same id (idempotency key)."""
    return hashlib.sha256(f"{asset_id}|{ts_iso}|{price}|{seq}".encode()).hexdigest()[:32]


class EventOutbox:
    """SQLite-backed outbox. Pending payloads survive process restarts."""

    def __init__(self, path: str):
        self.path = path
        if path != ":memory:":
            os.makedirs(os.path.dirname(os.path.abspath(path)), exist_ok=True)
        with self._connect() as db:
            db.execute("""CREATE TABLE IF NOT EXISTS risk_outbox (
                event_id TEXT PRIMARY KEY, payload TEXT NOT NULL, status TEXT NOT NULL,
                attempts INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL, last_error TEXT
            )""")
            db.execute("CREATE INDEX IF NOT EXISTS idx_risk_outbox_status ON risk_outbox(status, created_at)")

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

    def enqueue(self, req: RevalueRequest):
        now = datetime.now(timezone.utc).isoformat()
        with self._connect() as db:
            db.execute("""INSERT INTO risk_outbox(event_id,payload,status,created_at,updated_at)
                VALUES(?,?,'PENDING',?,?) ON CONFLICT(event_id) DO NOTHING""",
                (req.event_id, req.model_dump_json(), now, now))

    def update(self, event_id: str, status: str, attempts: int, error: Optional[str] = None):
        with self._connect() as db:
            db.execute("""UPDATE risk_outbox SET status=?, attempts=attempts+?,
                updated_at=?, last_error=? WHERE event_id=?""",
                (status, attempts, datetime.now(timezone.utc).isoformat(), error, event_id))

    def pending(self) -> list[RevalueRequest]:
        with self._connect() as db:
            rows = db.execute("SELECT payload FROM risk_outbox WHERE status='PENDING' ORDER BY created_at").fetchall()
        return [RevalueRequest.model_validate_json(r["payload"]) for r in rows]

    def summary(self) -> dict:
        with self._connect() as db:
            rows = db.execute("SELECT status, COUNT(*) AS count FROM risk_outbox GROUP BY status").fetchall()
            oldest = db.execute("SELECT MIN(created_at) FROM risk_outbox WHERE status='PENDING'").fetchone()[0]
            last_sent = db.execute("SELECT MAX(updated_at) FROM risk_outbox WHERE status='SENT'").fetchone()[0]
        counts = {r["status"].lower(): r["count"] for r in rows}
        return {"pending": counts.get("pending", 0), "sent": counts.get("sent", 0),
                "rejected": counts.get("rejected", 0), "oldest_pending_at": oldest,
                "last_success_at": last_sent}


class EventPublisher:
    """Submits revaluation requests. Failed events persist until acknowledged or rejected."""

    def __init__(self, settings: Settings, client: Optional[httpx.Client] = None,
                 sleep: Callable[[float], None] = time.sleep, outbox: Optional[EventOutbox] = None):
        self.s, self._sleep = settings, sleep
        self.client = client or httpx.Client(timeout=10.0)
        self.repository = outbox or EventOutbox(settings.outbox_path)
        self.outbox = {r.event_id: r for r in self.repository.pending()}

    def _post(self, req: RevalueRequest) -> httpx.Response:
        return self.client.post(f"{self.s.backend_url}/api/v1/margin/revalue", content=req.model_dump_json(),
                                headers={"X-Risk-Engine-Key": self.s.service_secret, "Content-Type": "application/json"})

    def publish(self, req: RevalueRequest, dry_run: bool = False) -> SubmissionResult:
        if dry_run:
            return SubmissionResult(status="SKIPPED", detail="dry run")
        self.repository.enqueue(req)
        self.outbox[req.event_id] = req
        last = ""
        for attempt in range(1, self.s.submit_max_attempts + 1):
            try:
                r = self._post(req)
                if r.status_code < 300:
                    self.repository.update(req.event_id, "SENT", attempt)
                    self.outbox.pop(req.event_id, None)
                    try:
                        ack = r.json().get("data")
                    except ValueError:
                        ack = None
                    log.info("event delivered event=%s attempts=%d", req.event_id, attempt)
                    return SubmissionResult(status="SENT", attempts=attempt, ack=ack)
                if r.status_code < 500 and r.status_code != 429:
                    last = f"HTTP {r.status_code}: {r.text[:200]}"
                    self.repository.update(req.event_id, "REJECTED", attempt, last)
                    self.outbox.pop(req.event_id, None)
                    log.warning("backend rejected event=%s status=%d body=%s", req.event_id, r.status_code, r.text[:300])
                    return SubmissionResult(status="REJECTED", attempts=attempt, detail=last)
                last = f"HTTP {r.status_code}"
            except httpx.HTTPError as e:
                last = str(e)
            log.warning("submit failed event=%s attempt=%d err=%s", req.event_id, attempt, last)
            if attempt < self.s.submit_max_attempts:
                self._sleep(self.s.submit_backoff_s * 2 ** (attempt - 1))
        self.repository.update(req.event_id, "PENDING", self.s.submit_max_attempts, last)
        return SubmissionResult(status="FAILED", attempts=self.s.submit_max_attempts, detail=last)

    def retry_outbox(self) -> list[SubmissionResult]:
        pending = self.repository.pending()
        self.outbox = {r.event_id: r for r in pending}
        return [self.publish(r) for r in pending]

    def outbox_status(self) -> dict:
        return self.repository.summary()

    def close(self):
        self.client.close()
