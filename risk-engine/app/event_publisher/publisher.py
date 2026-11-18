import hashlib
import logging
import time
from typing import Callable, Optional

import httpx

from app.config.settings import Settings
from app.models.schemas import RevalueRequest, SubmissionResult

log = logging.getLogger("risk.publisher")


def make_event_id(asset_id: str, ts_iso: str, price: int, seq: int = 0) -> str:
    """Deterministic: the same market event always yields the same id (idempotency key)."""
    return hashlib.sha256(f"{asset_id}|{ts_iso}|{price}|{seq}".encode()).hexdigest()[:32]


class EventPublisher:
    """Submits revaluation requests to the Go backend. Never touches ledger state itself.
    Failed submissions are kept in an outbox and retried safely: the backend de-duplicates
    on event_id, so re-sending cannot double-apply."""

    def __init__(self, settings: Settings, client: Optional[httpx.Client] = None, sleep: Callable[[float], None] = time.sleep):
        self.s, self._sleep = settings, sleep
        self.client = client or httpx.Client(timeout=10.0)
        self.outbox: dict[str, RevalueRequest] = {}

    def _post(self, req: RevalueRequest) -> httpx.Response:
        return self.client.post(f"{self.s.backend_url}/api/v1/margin/revalue", content=req.model_dump_json(),
                                headers={"X-Risk-Engine-Key": self.s.service_secret, "Content-Type": "application/json"})

    def publish(self, req: RevalueRequest, dry_run: bool = False) -> SubmissionResult:
        if dry_run:
            return SubmissionResult(status="SKIPPED", detail="dry run")
        last = ""
        for attempt in range(1, self.s.submit_max_attempts + 1):
            try:
                r = self._post(req)
                if r.status_code < 300:
                    self.outbox.pop(req.event_id, None)
                    return SubmissionResult(status="SENT", attempts=attempt, ack=r.json().get("data"))
                if r.status_code < 500 and r.status_code != 429:  # permanent: do not retry
                    self.outbox.pop(req.event_id, None)
                    log.warning("backend rejected event=%s status=%d body=%s", req.event_id, r.status_code, r.text[:300])
                    return SubmissionResult(status="REJECTED", attempts=attempt, detail=f"HTTP {r.status_code}: {r.text[:200]}")
                last = f"HTTP {r.status_code}"
            except httpx.HTTPError as e:
                last = str(e)
            log.warning("submit failed event=%s attempt=%d err=%s", req.event_id, attempt, last)
            if attempt < self.s.submit_max_attempts:
                self._sleep(self.s.submit_backoff_s * 2 ** (attempt - 1))
        self.outbox[req.event_id] = req
        return SubmissionResult(status="FAILED", attempts=self.s.submit_max_attempts, detail=last)

    def retry_outbox(self) -> list[SubmissionResult]:
        return [self.publish(r) for r in list(self.outbox.values())]
