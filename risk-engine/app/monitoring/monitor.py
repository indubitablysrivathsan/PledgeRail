import logging
from datetime import date, datetime, timezone
from typing import Optional

from app.analytics import metrics as an
from app.config.settings import Settings
from app.event_publisher.publisher import EventPublisher
from app.models.schemas import AssetRisk, PRICE_SCALE, PriceUpdate, ProcessResult, RevalueRequest, RiskMetrics
from app.monitoring.exposures import ExposureSource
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
    def asset_risk(self, asset_id: str) -> AssetRisk:
        h = self.store.history(asset_id)
        daily: dict[date, Tick] = {}
        for tick in h:
            ts = tick.timestamp if tick.timestamp.tzinfo else tick.timestamp.replace(tzinfo=timezone.utc)
            daily[ts.astimezone(timezone.utc).date()] = tick
        dates = sorted(daily)
        closes = [daily[d] for d in dates]
        prices = [t.price / PRICE_SCALE for t in closes]
        vol_ticks = closes
        gap_reset = False
        for i in range(len(closes) - 1, 0, -1):
            if (dates[i] - dates[i - 1]).days > self.s.vol_max_gap_days:
                vol_ticks, gap_reset = closes[i:], True
                break
        vol = an.historical_volatility([t.price / PRICE_SCALE for t in vol_ticks], self.s.vol_window)
        liq = an.liquidity_score([t.volume for t in closes])
        dd = an.current_drawdown(prices) if prices else None
        classes = {p.asset_class for e in self.exposures.exposures() for p in e.positions if p.asset_id == asset_id}
        cls = next(iter(classes)) if len(classes) == 1 else None
        haircut = None
        if cls in hc.DEFAULTS and vol is not None:
            haircut = hc.haircut_bps(cls, vol, liq)
        return AssetRisk(asset_id=asset_id, asset_class=cls, latest_price=h[-1].price if h else None,
                         observations=len(closes), volatility_observations=len(vol_ticks), sampling_gap_reset=gap_reset,
                         volatility_bps=None if vol is None else int(round(vol * 10000)),
                         drawdown_bps=None if dd is None else int(round(dd * 10000)),
                         recommended_haircut_bps=haircut, liquidity_score=liq)

    # ---- exposure analysis ----
    def affected(self, asset_id: str):
        return [e for e in self.exposures.exposures() if any(p.asset_id == asset_id for p in e.positions)]

    def indicative_ltv_bps(self, exposure, haircut_unused: int = 0) -> Optional[int]:
        mv = 0
        for p in exposure.positions:
            last = self.store.latest(p.asset_id)
            if last is None:
                return None
            mv += p.units * last.price // (1_000_000 * PRICE_SCALE // 100)  # paise
        if exposure.drawn <= 0:
            return 0
        return 10**6 if mv <= 0 else exposure.drawn * 10000 // mv

    def potentially_breached(self, asset_id: str) -> tuple[list[str], list[str]]:
        aff = self.affected(asset_id)
        breached = [e.credit_line_id for e in aff if (self.indicative_ltv_bps(e) or 0) >= self.s.watch_bps]
        return [e.credit_line_id for e in aff], breached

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
        risk = self.asset_risk(u.asset_id)
        affected, breached = self.potentially_breached(u.asset_id)
        m = RiskMetrics(volatility_bps=risk.volatility_bps, recommended_haircut_bps=risk.recommended_haircut_bps,
                        drawdown_bps=risk.drawdown_bps, potential_breach=bool(breached))
        req = RevalueRequest(event_id=u.event_id, asset_id=u.asset_id, price=u.price, price_timestamp=ts,
                             affected_credit_line_ids=affected, risk_metrics=m, source="risk-engine")
        sub = self.publisher.publish(req, dry_run=self.dry_run)
        res = ProcessResult(event_id=u.event_id, status="ACCEPTED", affected_credit_line_ids=affected, potentially_breached=breached, metrics=m, submission=sub)
        self._seen[u.event_id] = res
        return res

    def recalculate(self, asset_ids: list[str]) -> list[ProcessResult]:
        """Re-run analysis on the latest known price of each asset (new event id per call)."""
        out = []
        for a in asset_ids or self.store.assets():
            t = self.store.latest(a)
            if not t:
                continue
            affected, breached = self.potentially_breached(a)
            r = self.asset_risk(a)
            m = RiskMetrics(volatility_bps=r.volatility_bps, recommended_haircut_bps=r.recommended_haircut_bps, drawdown_bps=r.drawdown_bps, potential_breach=bool(breached))
            eid = f"recalc-{a}-{int(datetime.now(timezone.utc).timestamp()*1000)}"
            req = RevalueRequest(event_id=eid, asset_id=a, price=t.price, price_timestamp=t.timestamp, affected_credit_line_ids=affected, risk_metrics=m)
            out.append(ProcessResult(event_id=eid, status="ACCEPTED", affected_credit_line_ids=affected, potentially_breached=breached, metrics=m,
                                     submission=self.publisher.publish(req, dry_run=self.dry_run)))
        return out
