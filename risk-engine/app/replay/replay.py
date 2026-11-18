import os
import threading
import time
import uuid
from typing import Callable, Optional

from app.config.settings import Settings
from app.event_publisher.publisher import EventPublisher, make_event_id
from app.models.schemas import PriceUpdate, ReplayRequest, ReplayStatus
from app.monitoring.exposures import ExposureSource
from app.monitoring.monitor import MonitoringService
from app.pricing.store import PriceStore
from app.providers.base import CSVPriceProvider


class ReplayManager:
    """Replays historical prices chronologically through MonitoringService.handle_price, the
    same pathway used by live monitoring. Each job gets an isolated PriceStore so history
    never pollutes live state."""

    def __init__(self, settings: Settings, exposures: ExposureSource, publisher: EventPublisher, sleep: Callable[[float], None] = time.sleep):
        self.s, self.exposures, self.publisher, self._sleep = settings, exposures, publisher, sleep
        self.jobs: dict[str, ReplayStatus] = {}
        self._stop: dict[str, threading.Event] = {}
        self._threads: dict[str, threading.Thread] = {}

    def _load(self, req: ReplayRequest) -> CSVPriceProvider:
        if req.csv_text:
            return CSVPriceProvider(req.csv_text)
        if req.dataset:
            name = os.path.basename(req.dataset)  # no path traversal
            return CSVPriceProvider.from_file(os.path.join(self.s.replay_dir, name))
        raise ValueError("provide dataset or csv_text")

    def start(self, req: ReplayRequest, wait: bool = False) -> ReplayStatus:
        ticks = self._load(req).all_ticks_chronological()
        jid = uuid.uuid4().hex[:12]
        st = ReplayStatus(job_id=jid, state="PENDING", total=len(ticks))
        self.jobs[jid], self._stop[jid] = st, threading.Event()
        t = threading.Thread(target=self._run, args=(jid, ticks, req), daemon=True)
        self._threads[jid] = t
        t.start()
        if wait:
            t.join()
        return st

    def _run(self, jid: str, ticks, req: ReplayRequest) -> None:
        st, stop = self.jobs[jid], self._stop[jid]
        st.state = "RUNNING"
        try:
            mon = MonitoringService(self.s, PriceStore(check_age=False), self.exposures, self.publisher, dry_run=not req.submit)
            for i in range(0, len(ticks), req.batch_size):
                if stop.is_set():
                    st.state = "STOPPED"
                    return
                for t in ticks[i:i + req.batch_size]:
                    iso = t.timestamp.isoformat()
                    res = mon.handle_price(PriceUpdate(event_id=make_event_id(t.asset_id, iso, t.price), asset_id=t.asset_id, price=t.price,
                                                       timestamp=t.timestamp, source="replay"), volume=t.volume)
                    st.processed += 1
                    st.accepted += res.status == "ACCEPTED"
                    st.rejected += res.status != "ACCEPTED"
                    st.breaches += bool(res.potentially_breached)
                if req.events_per_second > 0:
                    self._sleep(req.batch_size / req.events_per_second)
            st.state = "COMPLETED"
        except Exception as e:  # noqa: BLE001
            st.state, st.error = "FAILED", str(e)

    def get(self, jid: str) -> Optional[ReplayStatus]:
        return self.jobs.get(jid)

    def stop(self, jid: str) -> Optional[ReplayStatus]:
        if jid in self._stop:
            self._stop[jid].set()
            th = self._threads.get(jid)
            if th:
                th.join(timeout=2)
        return self.jobs.get(jid)
