import os
import threading
import time
import uuid
from typing import Callable, Optional
from datetime import timedelta, timezone

from app.config.settings import Settings
from app.event_publisher.publisher import EventPublisher, make_event_id
from app.models.schemas import PriceUpdate, ReplayRequest, ReplayStatus, StressAssetResult, StressReport, StressRequest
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
        if req.csv_text is not None:
            if len(req.csv_text.encode("utf-8")) > self.s.max_request_bytes:
                raise ValueError("CSV payload exceeds configured request limit")
            provider = CSVPriceProvider(req.csv_text)
        elif req.dataset:
            if req.dataset != os.path.basename(req.dataset) or not req.dataset.lower().endswith(".csv"):
                raise ValueError("dataset must be a CSV file name inside REPLAY_DATA_DIR")
            path = os.path.realpath(os.path.join(self.s.replay_dir, req.dataset))
            root = os.path.realpath(self.s.replay_dir)
            if os.path.commonpath([root, path]) != root:
                raise ValueError("dataset path is outside REPLAY_DATA_DIR")
            if os.path.getsize(path) > self.s.max_request_bytes:
                raise ValueError("dataset exceeds configured request limit")
            provider = CSVPriceProvider.from_file(path)
        else:
            raise ValueError("provide exactly one of dataset or csv_text")
        count = sum(len(provider.history(asset)) for asset in provider.assets())
        if count > self.s.max_replay_ticks:
            raise ValueError(f"dataset exceeds maximum of {self.s.max_replay_ticks} observations")
        return provider

    def start(self, req: ReplayRequest, wait: bool = False) -> ReplayStatus:
        active = sum(t.is_alive() for t in self._threads.values())
        if active >= self.s.max_active_replays:
            raise ValueError("maximum number of active replay jobs reached")
        ticks = self._load(req).all_ticks_chronological()
        if not ticks:
            raise ValueError("dataset contains no price observations")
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

    def stress(self, req: StressRequest) -> StressReport:
        """Replay history, then apply one uniform collateral-price shock per asset. Never submits events."""
        replay_req = ReplayRequest(dataset=req.dataset, csv_text=req.csv_text, batch_size=500, submit=False)
        ticks = self._load(replay_req).all_ticks_chronological()
        if not ticks:
            raise ValueError("dataset contains no price observations")

        mon = MonitoringService(self.s, PriceStore(check_age=False), self.exposures, self.publisher, dry_run=True)
        for tick in ticks:
            ts = tick.timestamp
            mon.handle_price(PriceUpdate(event_id=make_event_id(tick.asset_id, ts.isoformat(), tick.price),
                                         asset_id=tick.asset_id, price=tick.price, timestamp=ts, source="stress-baseline"),
                             volume=tick.volume)

        last_by_asset = {}
        for tick in ticks:
            last_by_asset[tick.asset_id] = tick

        snapshot, available = mon._snapshot()
        if not available:
            raise ValueError("exposure snapshot unavailable; stress result would be incomplete")
        baseline, stressed, unknown = set(), set(), set()
        for exposure in snapshot:
            ltv = mon.indicative_ltv_bps(exposure)
            if ltv is None:
                unknown.add(exposure.credit_line_id)
            elif ltv >= self.s.watch_bps:
                baseline.add(exposure.credit_line_id)
        baseline_data = {}
        for asset_id, tick in sorted(last_by_asset.items()):
            _, breaches, _ = mon.exposure_analysis(asset_id, snapshot)
            baseline_data[asset_id] = (tick, breaches, mon.asset_risk(asset_id, snapshot))

        for asset_id, (tick, _, _) in baseline_data.items():
            shocked_price = tick.price * (10000 - req.shock_bps) // 10000
            if shocked_price <= 0:
                raise ValueError(f"shock produces invalid price for {asset_id}")
            ts = tick.timestamp if tick.timestamp.tzinfo else tick.timestamp.replace(tzinfo=timezone.utc)
            shocked_ts = ts + timedelta(microseconds=1)
            event_id = make_event_id(asset_id, shocked_ts.isoformat(), shocked_price)
            result = mon.handle_price(PriceUpdate(event_id=event_id, asset_id=asset_id, price=shocked_price,
                                                  timestamp=shocked_ts, source="stress-scenario"))
            if result.status != "ACCEPTED":
                raise ValueError(f"could not apply stress scenario for {asset_id}: {result.reason or result.status}")

        results = []
        for exposure in snapshot:
            ltv = mon.indicative_ltv_bps(exposure)
            if ltv is None:
                unknown.add(exposure.credit_line_id)
            elif ltv >= self.s.watch_bps:
                stressed.add(exposure.credit_line_id)

        for asset_id, (tick, baseline_breaches, baseline_risk) in baseline_data.items():
            _, stressed_breaches, _ = mon.exposure_analysis(asset_id, snapshot)
            stressed_risk = mon.asset_risk(asset_id, snapshot)
            shocked_price = tick.price * (10000 - req.shock_bps) // 10000
            results.append(StressAssetResult(asset_id=asset_id, baseline_price=tick.price, stressed_price=shocked_price,
                                             baseline_breached_credit_lines=baseline_breaches,
                                             stressed_breached_credit_lines=stressed_breaches,
                                             baseline_haircut_bps=baseline_risk.recommended_haircut_bps,
                                             stressed_haircut_bps=stressed_risk.recommended_haircut_bps,
                                             baseline_drawdown_bps=baseline_risk.drawdown_bps,
                                             stressed_drawdown_bps=stressed_risk.drawdown_bps))
        return StressReport(shock_bps=req.shock_bps, assets_tested=len(results),
                            baseline_breached_credit_lines=sorted(baseline),
                            stressed_breached_credit_lines=sorted(stressed),
                            newly_breached_credit_lines=sorted(stressed - baseline),
                            unknown_credit_lines=sorted(unknown), assets=results)

    def get(self, jid: str) -> Optional[ReplayStatus]:
        return self.jobs.get(jid)

    def stop(self, jid: str) -> Optional[ReplayStatus]:
        if jid in self._stop:
            self._stop[jid].set()
            th = self._threads.get(jid)
            if th:
                th.join(timeout=2)
        return self.jobs.get(jid)
