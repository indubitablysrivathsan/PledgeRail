import logging
from datetime import date, datetime, timezone
from typing import Optional

from app.analytics import metrics as an
from app.config.settings import Settings
from app.event_publisher.publisher import EventPublisher
from app.models.schemas import AssetRisk, PRICE_SCALE, PriceUpdate, ProcessResult, RevalueRequest, RiskMetrics
from app.monitoring.exposures import ExposureSource, ExposureUnavailable
from app.pricing.store import PriceRejected, PriceStore
from app.pricing.repository import PriceRepository
from app.providers.base import Tick
from app.risk import haircut as hc

log = logging.getLogger("risk.monitor")


class MonitoringService:
    """Live monitoring and replay share this exact pathway (handle_price)."""

    def __init__(self, settings: Settings, store: PriceStore, exposures: ExposureSource, publisher: EventPublisher, dry_run: bool = False, repository: Optional[PriceRepository] = None):
        self.s, self.store, self.exposures, self.publisher, self.dry_run = settings, store, exposures, publisher, dry_run
        self.repository = repository
        self._seen: dict[str, ProcessResult] = {}
        self.volumes: dict[str, list[Optional[float]]] = {}

    # ---- risk metrics for one asset ----
    def asset_risk(self, asset_id: str, snapshot=None) -> AssetRisk:
        if snapshot is None:
            snapshot = self.exposures.exposures()
        h = self.store.history(asset_id)
        daily: dict[date, Tick] = {}
        for tick in h:
            ts = tick.timestamp if tick.timestamp.tzinfo else tick.timestamp.replace(tzinfo=timezone.utc)
            daily[ts.astimezone(timezone.utc).date()] = tick
        dates = sorted(daily)
        closes = [daily[d] for d in dates]
        prices = [t.price / PRICE_SCALE for t in closes]
        vol_ticks, gap_reset = closes, False
        for i in range(len(closes) - 1, 0, -1):
            if (dates[i] - dates[i - 1]).days > self.s.vol_max_gap_days:
                vol_ticks, gap_reset = closes[i:], True
                break
        vol = an.historical_volatility([t.price / PRICE_SCALE for t in vol_ticks], self.s.vol_window)
        liq = an.liquidity_score([t.volume for t in closes])
        dd = an.current_drawdown(prices) if prices else None
        classes = {p.asset_class for e in snapshot for p in e.positions if p.asset_id == asset_id}
        cls = next(iter(classes)) if len(classes) == 1 else None
        haircut = hc.haircut_bps(cls, vol, liq) if cls in hc.DEFAULTS and vol is not None else None
        return AssetRisk(asset_id=asset_id, asset_class=cls, latest_price=h[-1].price if h else None,
                         observations=len(closes), volatility_observations=len(vol_ticks), sampling_gap_reset=gap_reset,
                         volatility_bps=None if vol is None else int(round(vol * 10000)),
                         drawdown_bps=None if dd is None else int(round(dd * 10000)),
                         recommended_haircut_bps=haircut, liquidity_score=liq)

    # ---- exposure analysis ----
    def affected(self, asset_id: str, snapshot=None):
        snapshot = self.exposures.exposures() if snapshot is None else snapshot
        return [e for e in snapshot if any(p.asset_id == asset_id for p in e.positions)]

    def indicative_ltv_bps(self, exposure) -> Optional[int]:
        if exposure.drawn <= 0:
            return 0
        mv = 0
        for p in exposure.positions:
            last = self.store.latest(p.asset_id)
            if last is None:
                return None
            mv += p.units * last.price // 100_000_000  # paise; backend ValueDivisor
        if mv <= 0:
            return 1_000_000
        return min(1_000_000, exposure.drawn * 10000 // mv)

    def exposure_analysis(self, asset_id: str, snapshot):
        affected = self.affected(asset_id, snapshot)
        breached, unknown = [], []
        for e in affected:
            ltv = self.indicative_ltv_bps(e)
            if ltv is None:
                unknown.append(e.credit_line_id)
            elif ltv >= self.s.watch_bps:
                breached.append(e.credit_line_id)
        return [e.credit_line_id for e in affected], breached, unknown

    def potentially_breached(self, asset_id: str, snapshot=None) -> tuple[list[str], list[str]]:
        snapshot = self.exposures.exposures() if snapshot is None else snapshot
        affected, breached, _ = self.exposure_analysis(asset_id, snapshot)
        return affected, breached

    def _snapshot(self):
        try:
            return self.exposures.exposures(), True
        except ExposureUnavailable:
            log.exception("exposure snapshot unavailable")
            return [], False

    # ---- main pathway ----
    def handle_price(self, u: PriceUpdate, volume: Optional[float] = None, now: Optional[datetime] = None) -> ProcessResult:
        if u.event_id in self._seen or (self.repository and self.repository.has_event(u.event_id)):
            return ProcessResult(event_id=u.event_id, status="DUPLICATE", reason="event already processed")
        ts = u.timestamp if u.timestamp.tzinfo else u.timestamp.replace(tzinfo=timezone.utc)
        try:
            self.store.validate(u.asset_id, u.price, ts, now, u.sequence_number)
        except PriceRejected as e:
            return ProcessResult(event_id=u.event_id, status=e.code, reason=e.reason)  # type: ignore[arg-type]
        tick = Tick(u.asset_id, ts, u.price, volume, u.sequence_number, u.event_id, u.source)
        if self.repository and not self.repository.save(tick):
            return ProcessResult(event_id=u.event_id, status="DUPLICATE", reason="event already persisted")
        self.store.add(tick)
        snapshot, available = self._snapshot()
        risk = self.asset_risk(u.asset_id, snapshot)
        affected, breached, unknown = self.exposure_analysis(u.asset_id, snapshot)
        potential = None if not available or unknown else bool(breached)
        m = RiskMetrics(volatility_bps=risk.volatility_bps, recommended_haircut_bps=risk.recommended_haircut_bps,
                        drawdown_bps=risk.drawdown_bps, potential_breach=potential)
        req = RevalueRequest(event_id=u.event_id, asset_id=u.asset_id, price=u.price, price_timestamp=ts,
                             affected_credit_line_ids=affected, risk_metrics=m, source="risk-engine")
        sub = self.publisher.publish(req, dry_run=self.dry_run)
        res = ProcessResult(event_id=u.event_id, status="ACCEPTED", affected_credit_line_ids=affected,
                            potentially_breached=breached, metrics=m, submission=sub,
                            exposure_status="AVAILABLE" if available else "UNAVAILABLE", unknown_credit_line_ids=unknown)
        self._seen[u.event_id] = res
        return res

    def recalculate(self, asset_ids: list[str]) -> list[ProcessResult]:
        """Re-run analysis on latest prices using one consistent exposure snapshot."""
        snapshot, available = self._snapshot()
        out = []
        for a in asset_ids or self.store.assets():
            t = self.store.latest(a)
            if not t:
                continue
            affected, breached, unknown = self.exposure_analysis(a, snapshot)
            r = self.asset_risk(a, snapshot)
            potential = None if not available or unknown else bool(breached)
            m = RiskMetrics(volatility_bps=r.volatility_bps, recommended_haircut_bps=r.recommended_haircut_bps,
                            drawdown_bps=r.drawdown_bps, potential_breach=potential)
            eid = f"recalc-{a}-{int(datetime.now(timezone.utc).timestamp()*1000)}"
            req = RevalueRequest(event_id=eid, asset_id=a, price=t.price, price_timestamp=t.timestamp,
                                 affected_credit_line_ids=affected, risk_metrics=m)
            out.append(ProcessResult(event_id=eid, status="ACCEPTED", affected_credit_line_ids=affected,
                                     potentially_breached=breached, metrics=m,
                                     submission=self.publisher.publish(req, dry_run=self.dry_run),
                                     exposure_status="AVAILABLE" if available else "UNAVAILABLE",
                                     unknown_credit_line_ids=unknown))
        return out

