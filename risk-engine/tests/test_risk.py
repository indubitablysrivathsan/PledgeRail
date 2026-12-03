from datetime import datetime, timedelta, timezone

import httpx
import numpy as np
import pytest
from fastapi.testclient import TestClient

from app.analytics import metrics as an
from app.config.settings import Settings
from app.event_publisher.publisher import EventPublisher, make_event_id
from app.main import create_app
from app.models.schemas import Exposure, Position, PriceUpdate, ReplayRequest, RevalueRequest, RiskMetrics
from app.monitoring.exposures import StaticExposureSource
from app.monitoring.monitor import MonitoringService
from app.pricing.store import PriceStore
from app.providers.base import Tick, CSVPriceProvider, MockPriceProvider
from app.pricing.store import PriceStore, PriceRejected
from app.pricing.repository import PriceRepository
from app.replay.replay import ReplayManager
from app.risk import haircut as hc

NOW = datetime(2026, 3, 1, 12, 0, tzinfo=timezone.utc)
P = 10_000


def settings(**kw):
    # These tests use the synthetic mock walk; test_price_history_data.py covers the real history.
    kw.setdefault("price_provider", "mock")
    return Settings(backend_url="http://backend", service_secret="s3cret", submit_backoff_s=0, **kw)


def exposure(line="L1", drawn=18_000_000, units=4000_000_000, asset="MF-DEMO-EQ", asset_class="MUTUAL_FUND"):
    return Exposure(credit_line_id=line, drawn=drawn, sanctioned=20_000_000,
                    positions=[Position(asset_id=asset, units=units, asset_class=asset_class)])


def publisher(handler, **kw):
    return EventPublisher(settings(**kw), client=httpx.Client(transport=httpx.MockTransport(handler)), sleep=lambda s: None)


def monitor(handler=lambda r: httpx.Response(200, json={"data": {"status": "ACCEPTED"}}), exposures=None, **kw):
    s = settings(**kw)
    store = PriceStore(max_age_s=86400)
    pub = publisher(handler)
    return MonitoringService(s, store, StaticExposureSource(exposures if exposures is not None else [exposure()]), pub), pub


def upd(price, ts=NOW, asset="MF-DEMO-EQ", eid=None):
    return PriceUpdate(event_id=eid or make_event_id(asset, ts.isoformat(), price), asset_id=asset, price=price, timestamp=ts)


# ---- analytics ----
def test_simple_and_log_returns():
    assert an.simple_returns([100, 110, 99]) == pytest.approx([0.10, -0.10])
    assert an.log_returns([100, 110]) == pytest.approx([np.log(1.1)])
    assert len(an.simple_returns([100])) == 0


def test_volatility_and_drawdown():
    prices = [100, 101, 99, 102, 98, 103]
    r = an.log_returns(prices)
    assert an.historical_volatility(prices) == pytest.approx(np.std(r, ddof=1))
    assert an.historical_volatility([100, 101]) is None
    rv = an.rolling_volatility(prices, 3)
    assert np.isnan(rv[0]) and not np.isnan(rv[-1])
    assert an.max_drawdown([100, 120, 90, 110]) == pytest.approx(0.25)
    assert an.current_drawdown([100, 120, 90]) == pytest.approx(0.25)


def test_liquidity_score():
    assert an.liquidity_score([None] * 10) is None
    assert an.liquidity_score([100] * 10) == pytest.approx(1.0)
    assert an.liquidity_score([100] * 10 + [10] * 5) < 0.5
    assert an.liquidity_score([100] * 10 + [None] * 5) is None


def test_metrics_reject_invalid_prices_and_volumes():
    with pytest.raises(ValueError):
        an.log_returns([100, 0])
    with pytest.raises(ValueError):
        an.liquidity_score([100, 100, 100, 100, float("nan")])
    with pytest.raises(ValueError):
        an.historical_volatility([100, 101, 102], window=1)


def test_haircut_rejects_invalid_liquidity():
    with pytest.raises(ValueError):
        hc.haircut_bps("EQUITY", 0.01, 1.5)


# ---- haircut ----
def test_haircut_monotonic_and_capped():
    lo = hc.haircut_bps("MUTUAL_FUND", 0.005, 1.0)
    hi = hc.haircut_bps("MUTUAL_FUND", 0.05, 0.2)
    assert lo >= hc.DEFAULTS["MUTUAL_FUND"].floor_bps and hi > lo
    assert hc.haircut_bps("MUTUAL_FUND", 5.0, 0.0) == hc.DEFAULTS["MUTUAL_FUND"].max_haircut_bps
    assert isinstance(lo, int)
    assert hc.haircut_bps("GOLD", None, None) is None
    assert hc.haircut_bps("GOLD", 0.01, None) == hc.haircut_bps("GOLD", 0.01, 0.0)
    with pytest.raises(ValueError):
        hc.haircut_bps("UNKNOWN", 0.01, 0.5)


def test_haircut_formula_and_missing_volume_fallback():
    cp = hc.DEFAULTS["EQUITY"]
    stress = int(round(hc.Z * 0.01 * np.sqrt(cp.horizon_days) * 10000))
    addon = int(round(cp.max_addon_bps * 0.25))
    expected = min(cp.max_haircut_bps, cp.floor_bps + stress + addon)
    assert hc.haircut_bps("EQUITY", 0.01, 0.75) == expected
    assert hc.haircut_bps("EQUITY", 0.01, None) == hc.haircut_bps("EQUITY", 0.01, 0.0)


# ---- validation / dedupe ----
def test_stale_future_and_out_of_order():
    m, _ = monitor()
    assert m.handle_price(upd(100 * P, NOW), now=NOW).status == "ACCEPTED"
    assert m.handle_price(upd(99 * P, NOW - timedelta(days=3), eid="a"), now=NOW).status == "REJECTED_STALE"
    assert m.handle_price(upd(99 * P, NOW - timedelta(hours=1), eid="b"), now=NOW).status == "REJECTED_STALE"  # out of order
    assert m.handle_price(upd(99 * P, NOW + timedelta(hours=2), eid="c"), now=NOW).status == "REJECTED_INVALID"


def test_duplicate_event_detected():
    calls = []
    m, _ = monitor(lambda r: calls.append(r) or httpx.Response(200, json={"data": {}}))
    u = upd(100 * P)
    assert m.handle_price(u, now=NOW).status == "ACCEPTED"
    assert m.handle_price(u, now=NOW).status == "DUPLICATE"
    assert len(calls) == 1


def test_event_id_is_deterministic():
    assert make_event_id("A", "t", 1) == make_event_id("A", "t", 1) != make_event_id("A", "t", 2)

def test_sequence_number_validation():
    store = PriceStore()
    now = datetime.now(timezone.utc)
    store.add(Tick("EQ-ACME", now, 1000000, sequence_number=10))
    with pytest.raises(PriceRejected):
        store.validate("EQ-ACME", 1100000, now + timedelta(seconds=1), now, 9)


def test_same_timestamp_newer_sequence():
    store = PriceStore()
    now = datetime.now(timezone.utc)
    store.add(Tick("EQ-ACME", now, 1000000, sequence_number=10))
    store.validate("EQ-ACME", 1100000, now, now, 11)


def test_price_history_limit():
    store = PriceStore(max_points=3)
    now = datetime.now(timezone.utc)
    store.seed([Tick("EQ-ACME", now + timedelta(days=i), 1000000 + i) for i in range(5)])
    assert len(store.history("EQ-ACME")) == 3
    assert store.latest("EQ-ACME").price == 1000004


def test_seed_sorts_history():
    store = PriceStore()
    now = datetime.now(timezone.utc)
    store.seed([Tick("EQ-ACME", now + timedelta(days=2), 1200000),
                Tick("EQ-ACME", now, 1000000),
                Tick("EQ-ACME", now + timedelta(days=1), 1100000)])
    assert store.latest("EQ-ACME").price == 1200000


def test_asset_risk_uses_one_last_price_per_utc_day():
    m, _ = monitor()
    day = NOW.replace(hour=9, minute=0)
    m.store.seed([
        Tick("MF-DEMO-EQ", day, 100 * P, 100),
        Tick("MF-DEMO-EQ", day.replace(hour=15), 105 * P, 120),
        Tick("MF-DEMO-EQ", day + timedelta(days=1), 110 * P, 130),
        Tick("MF-DEMO-EQ", day + timedelta(days=2), 108 * P, 125),
    ])
    risk = m.asset_risk("MF-DEMO-EQ")
    assert risk.observations == 3
    assert risk.latest_price == 108 * P
    assert risk.volatility_bps is not None
    assert risk.asset_class == "MUTUAL_FUND"


def test_asset_risk_resets_volatility_after_large_sampling_gap():
    m, _ = monitor()
    m.store.seed([
        Tick("MF-DEMO-EQ", NOW - timedelta(days=20), 100 * P),
        Tick("MF-DEMO-EQ", NOW - timedelta(days=19), 101 * P),
        Tick("MF-DEMO-EQ", NOW - timedelta(days=18), 102 * P),
        Tick("MF-DEMO-EQ", NOW - timedelta(days=1), 104 * P),
        Tick("MF-DEMO-EQ", NOW, 105 * P),
    ])
    risk = m.asset_risk("MF-DEMO-EQ")
    assert risk.observations == 5
    assert risk.volatility_observations == 2 and risk.sampling_gap_reset is True
    assert risk.volatility_bps is None
    assert risk.recommended_haircut_bps is None


def test_unknown_or_conflicting_asset_class_has_no_haircut():
    m, _ = monitor(exposures=[exposure(asset_class="UNSUPPORTED")])
    m.store.seed([Tick("MF-DEMO-EQ", NOW + timedelta(days=i), (100 + i) * P) for i in range(4)])
    assert m.asset_risk("MF-DEMO-EQ").recommended_haircut_bps is None
    m.exposures = StaticExposureSource([exposure(asset_class="EQUITY"), exposure("L2", asset_class="MUTUAL_FUND")])
    assert m.asset_risk("MF-DEMO-EQ").recommended_haircut_bps is None


# ---- exposure + breach ----
def test_exposure_identification_and_breach_detection():
    ex = [exposure("L1"), exposure("L2", asset="GOLD-1G", asset_class="GOLD", units=10_000_000), exposure("L3", drawn=1_000_000)]
    m, _ = monitor(exposures=ex)
    aff, _ = m.potentially_breached("MF-DEMO-EQ")
    assert aff == ["L1", "L3"]
    r = m.handle_price(upd(100 * P), now=NOW)  # 18L / 40L = 45% < 46% watch
    assert r.potentially_breached == []
    r = m.handle_price(upd(91 * P, NOW + timedelta(minutes=1)), now=NOW + timedelta(minutes=1))  # 49.45%
    assert r.potentially_breached == ["L1"] and r.metrics.potential_breach is True
    assert r.affected_credit_line_ids == ["L1", "L3"]


def test_no_gold_exposure_ignored_when_unknown_price():
    m, _ = monitor(exposures=[exposure("L2", asset="GOLD-1G", asset_class="GOLD", units=10_000_000)])
    assert m.indicative_ltv_bps(m.exposures.exposures()[0]) is None


# ---- submission, retry ----
def test_request_contract_and_auth_header():
    seen = {}

    def h(r: httpx.Request):
        seen["key"], seen["body"] = r.headers["X-Risk-Engine-Key"], r.content
        return httpx.Response(200, json={"data": {"status": "ACCEPTED"}})

    m, _ = monitor(h)
    res = m.handle_price(upd(91 * P), now=NOW)
    assert res.submission.status == "SENT" and seen["key"] == "s3cret"
    body = RevalueRequest.model_validate_json(seen["body"])
    assert body.asset_id == "MF-DEMO-EQ" and body.price == 91 * P and body.source == "risk-engine"
    assert set(body.risk_metrics.model_dump()) == {"volatility_bps", "recommended_haircut_bps", "drawdown_bps", "potential_breach"}


def test_failed_submission_retries_then_outbox_then_recovers():
    state = {"n": 0, "up": False}

    def h(r):
        state["n"] += 1
        return httpx.Response(200, json={"data": {}}) if state["up"] else httpx.Response(503)

    m, pub = monitor(h)
    res = m.handle_price(upd(91 * P), now=NOW)
    assert res.submission.status == "FAILED" and res.submission.attempts == 4 and state["n"] == 4
    assert len(pub.outbox) == 1
    state["up"] = True
    out = pub.retry_outbox()
    assert out[0].status == "SENT" and not pub.outbox


def test_permanent_rejection_not_retried():
    n = {"c": 0}

    def h(r):
        n["c"] += 1
        return httpx.Response(409, text="stale")

    m, pub = monitor(h)
    res = m.handle_price(upd(91 * P), now=NOW)
    assert res.submission.status == "REJECTED" and n["c"] == 1 and not pub.outbox


def test_network_error_is_retried():
    n = {"c": 0}

    def h(r):
        n["c"] += 1
        if n["c"] < 3:
            raise httpx.ConnectError("boom")
        return httpx.Response(200, json={"data": {}})

    m, _ = monitor(h)
    assert m.handle_price(upd(91 * P), now=NOW).submission.attempts == 3


# ---- replay ----
CSV = "timestamp,asset_id,price,volume\n" + "\n".join(
    f"2026-02-{d:02d}T09:30:00Z,MF-DEMO-EQ,{p},100000" for d, p in [(2, 100), (3, 98), (4, 95), (5, 91), (6, 86)])


def test_replay_runs_chronologically_through_same_pathway():
    calls = []
    s = settings()
    pub = publisher(lambda r: calls.append(r) or httpx.Response(200, json={"data": {}}))
    rm = ReplayManager(s, StaticExposureSource([exposure()]), pub, sleep=lambda x: None)
    st = rm.start(ReplayRequest(csv_text=CSV, batch_size=2), wait=True)
    st = rm.get(st.job_id)
    assert st.state == "COMPLETED" and st.processed == 5 and st.accepted == 5 and st.breaches >= 1
    assert calls == []  # dry run by default
    st2 = rm.start(ReplayRequest(csv_text=CSV, submit=True), wait=True)
    assert rm.get(st2.job_id).state == "COMPLETED" and len(calls) == 5
    ts = [RevalueRequest.model_validate_json(c.content).price_timestamp for c in calls]
    assert ts == sorted(ts)


def test_replay_stop_and_bad_input():
    rm = ReplayManager(settings(), StaticExposureSource([]), publisher(lambda r: httpx.Response(200, json={"data": {}})), sleep=lambda x: __import__("time").sleep(0.05))
    st = rm.start(ReplayRequest(csv_text=CSV, events_per_second=10, batch_size=1))
    assert rm.stop(st.job_id).state in ("STOPPED", "COMPLETED")
    with pytest.raises(ValueError):
        rm.start(ReplayRequest())


def test_csv_and_mock_providers():
    p = CSVPriceProvider(CSV)
    assert p.assets() == ["MF-DEMO-EQ"] and p.history("MF-DEMO-EQ")[0].price == 100 * P
    mp = MockPriceProvider()
    assert [t.price for t in mp.history("GOLD-1G")] == [t.price for t in MockPriceProvider().history("GOLD-1G")]  # deterministic


# ---- HTTP API ----
@pytest.fixture
def client(tmp_path):
    app = create_app(settings(price_store_path=str(tmp_path / "prices.db")), publisher(lambda r: httpx.Response(200, json={"data": {"status": "ACCEPTED"}})), StaticExposureSource([exposure()]))
    return TestClient(app)


def test_api_health_auth_and_flow(client):
    assert client.get("/health").status_code == 200 and client.get("/ready").status_code == 200
    body = {"event_id": "e1", "asset_id": "MF-DEMO-EQ", "price": 910000, "timestamp": datetime.now(timezone.utc).isoformat()}
    assert client.post("/api/v1/prices", json=body).status_code == 401
    h = {"X-Service-Key": "s3cret"}
    r = client.post("/api/v1/prices", json=body, headers=h)
    assert r.status_code == 200 and r.json()["status"] == "ACCEPTED" and r.json()["submission"]["status"] == "SENT"
    assert client.post("/api/v1/prices", json=body, headers=h).json()["status"] == "DUPLICATE"
    assert client.get("/api/v1/prices/MF-DEMO-EQ", headers=h).json()["prices"][-1]["price"] == 910000
    # The seeded mock history is separated from this much newer live tick by a long gap.
    # D2 resets the volatility sample instead of treating that gap as a daily return.
    assert client.get("/api/v1/risk/assets/MF-DEMO-EQ", headers=h).json()["recommended_haircut_bps"] is None
    assert client.get("/api/v1/risk/assets/NOPE", headers=h).status_code == 404
    assert client.get("/api/v1/risk/exposures", headers=h).json()["exposures"][0]["credit_line_id"] == "L1"
    assert client.post("/api/v1/risk/recalculate", json={"asset_ids": ["MF-DEMO-EQ"]}, headers=h).status_code == 200
    j = client.post("/api/v1/replay/start", json={"csv_text": CSV}, headers=h).json()
    assert client.get(f"/api/v1/replay/{j['job_id']}", headers=h).status_code == 200
    assert client.post(f"/api/v1/replay/{j['job_id']}/stop", headers=h).status_code == 200
    assert client.post("/api/v1/replay/start", json={"dataset": "../etc/passwd"}, headers=h).status_code == 400


def test_price_repository_persists_and_restores_live_ticks(tmp_path):
    path = str(tmp_path / "prices.db")
    repo = PriceRepository(path)
    ts = NOW
    tick = Tick("EQ-ACME", ts, 1234567, 250.5, 17, "live-event-17", "market-feed")
    assert repo.save(tick) is True
    assert repo.save(tick) is False
    assert repo.has_event("live-event-17")

    restored = PriceRepository(path).latest(10)
    assert len(restored) == 1
    assert (restored[0].asset_id, restored[0].price, restored[0].volume) == ("EQ-ACME", 1234567, 250.5)
    assert (restored[0].sequence_number, restored[0].event_id, restored[0].source) == (17, "live-event-17", "market-feed")


def test_monitor_persists_before_accepting_and_deduplicates_after_restart(tmp_path):
    path = str(tmp_path / "prices.db")
    repo = PriceRepository(path)
    m, _ = monitor()
    m.repository = repo
    u = upd(100 * P, eid="persisted-event")
    assert m.handle_price(u, now=NOW).status == "ACCEPTED"

    repo_after_restart = PriceRepository(path)
    m2, _ = monitor()
    m2.repository = repo_after_restart
    assert m2.handle_price(u, now=NOW).status == "DUPLICATE"
    assert repo_after_restart.latest(10)[0].event_id == "persisted-event"


def test_repository_restores_only_latest_per_asset(tmp_path):
    repo = PriceRepository(str(tmp_path / "prices.db"))
    for i in range(5):
        repo.save(Tick("EQ-ACME", NOW + timedelta(minutes=i), 100 + i, sequence_number=i + 1, event_id=f"e{i}"))
    restored = repo.latest(3)
    assert [t.price for t in restored] == [102, 103, 104]


def test_app_restart_restores_persisted_live_price(tmp_path):
    path = str(tmp_path / "prices.db")
    s = settings(price_store_path=path)
    pub_handler = lambda r: httpx.Response(200, json={"data": {"status": "ACCEPTED"}})
    now = datetime.now(timezone.utc)
    body = {"event_id": "restart-event", "asset_id": "EQ-ACME", "price": 1234567,
            "timestamp": now.isoformat(), "sequence_number": 42, "source": "market-feed"}
    headers = {"X-Service-Key": "s3cret"}

    first = TestClient(create_app(s, publisher(pub_handler), StaticExposureSource([])))
    assert first.post("/api/v1/prices", json=body, headers=headers).json()["status"] == "ACCEPTED"
    first.close()

    second = TestClient(create_app(s, publisher(pub_handler), StaticExposureSource([])))
    history = second.get("/api/v1/prices/EQ-ACME", headers=headers).json()["prices"]
    assert history[-1]["event_id"] == "restart-event"
    assert history[-1]["sequence_number"] == 42
    assert history[-1]["price"] == 1234567
    assert second.post("/api/v1/prices", json=body, headers=headers).json()["status"] == "DUPLICATE"
    second.close()


# ---- D3 exposure snapshot integrity ----
class CountingExposureSource(StaticExposureSource):
    def __init__(self, items):
        super().__init__(items)
        self.calls = 0

    def exposures(self):
        self.calls += 1
        return super().exposures()


class UnavailableExposureSource(StaticExposureSource):
    def exposures(self):
        from app.monitoring.exposures import ExposureUnavailable
        raise ExposureUnavailable("backend timeout")


def test_handle_price_uses_one_exposure_snapshot():
    source = CountingExposureSource([exposure()])
    s = settings()
    m = MonitoringService(s, PriceStore(), source, publisher(lambda r: httpx.Response(200, json={"data": {}})))
    result = m.handle_price(upd(100 * P), now=NOW)
    assert result.exposure_status == "AVAILABLE"
    assert source.calls == 1


def test_missing_collateral_price_is_unknown_not_healthy():
    ex = Exposure(credit_line_id="L-MULTI", drawn=18_000_000, sanctioned=20_000_000, positions=[
        Position(asset_id="MF-DEMO-EQ", units=2_000_000_000, asset_class="MUTUAL_FUND"),
        Position(asset_id="GOLD-1G", units=1_000_000, asset_class="GOLD"),
    ])
    m, _ = monitor(exposures=[ex])
    result = m.handle_price(upd(100 * P), now=NOW)
    assert result.affected_credit_line_ids == ["L-MULTI"]
    assert result.potentially_breached == []
    assert result.unknown_credit_line_ids == ["L-MULTI"]
    assert result.metrics.potential_breach is None


def test_multiple_credit_lines_sharing_asset_are_analyzed_independently():
    ex = [exposure("L-HIGH", drawn=19_000_000), exposure("L-LOW", drawn=5_000_000)]
    m, _ = monitor(exposures=ex)
    result = m.handle_price(upd(100 * P), now=NOW)
    assert result.affected_credit_line_ids == ["L-HIGH", "L-LOW"]
    assert result.potentially_breached == ["L-HIGH"]
    assert result.metrics.potential_breach is True


def test_backend_exposure_failure_does_not_become_empty_healthy_snapshot():
    m, pub = monitor(exposures=[])
    m.exposures = UnavailableExposureSource([])
    result = m.handle_price(upd(100 * P), now=NOW)
    assert result.status == "ACCEPTED"
    assert result.exposure_status == "UNAVAILABLE"
    assert result.metrics.potential_breach is None
    assert result.affected_credit_line_ids == []
    assert result.submission.status == "SENT"


def test_exposure_endpoint_reports_unknown_ltv_and_missing_assets(client):
    response = client.get("/api/v1/risk/exposures", headers={"X-Service-Key": "s3cret"})
    row = response.json()["exposures"][0]
    assert row["risk_status"] == "AVAILABLE"
    assert row["potential_breach"] is False
    assert row["unknown_assets"] == []


def test_exposure_endpoint_returns_503_when_snapshot_unavailable(client):
    client.app.state.monitor.exposures = UnavailableExposureSource([])
    assert client.get("/api/v1/risk/exposures", headers={"X-Service-Key": "s3cret"}).status_code == 503


def test_exposure_endpoint_marks_missing_collateral_price_unknown(tmp_path):
    multi = Exposure(credit_line_id="L-MULTI", drawn=18_000_000, sanctioned=20_000_000, positions=[
        Position(asset_id="MF-DEMO-EQ", units=2_000_000_000, asset_class="MUTUAL_FUND"),
        Position(asset_id="NO-PRICE", units=1_000_000, asset_class="GOLD"),
    ])
    app = create_app(settings(price_store_path=str(tmp_path / "prices.db")),
                     publisher(lambda r: httpx.Response(200, json={"data": {}})), StaticExposureSource([multi]))
    row = TestClient(app).get("/api/v1/risk/exposures", headers={"X-Service-Key": "s3cret"}).json()["exposures"][0]
    assert row["indicative_ltv_bps"] is None
    assert row["potential_breach"] is None and row["risk_status"] == "UNKNOWN"
    assert row["unknown_assets"] == ["NO-PRICE"]


def test_asset_risk_endpoint_returns_503_when_exposure_source_fails(client):
    client.app.state.monitor.exposures = UnavailableExposureSource([])
    assert client.get("/api/v1/risk/assets/MF-DEMO-EQ", headers={"X-Service-Key": "s3cret"}).status_code == 503


def test_recalculate_uses_one_exposure_snapshot_for_all_assets():
    source = CountingExposureSource([exposure()])
    s = settings()
    store = PriceStore()
    store.seed([Tick("MF-DEMO-EQ", NOW, 100 * P), Tick("EQ-ACME", NOW, 500 * P)])
    m = MonitoringService(s, store, source, publisher(lambda r: httpx.Response(200, json={"data": {}})))
    m.recalculate(["MF-DEMO-EQ", "EQ-ACME"])
    assert source.calls == 1


def test_backend_exposure_source_converts_http_failure_to_unavailable():
    from app.monitoring.exposures import BackendExposureSource, ExposureUnavailable
    client = httpx.Client(transport=httpx.MockTransport(lambda r: httpx.Response(503)))
    source = BackendExposureSource(settings(), client)
    with pytest.raises(ExposureUnavailable):
        source.exposures()



def test_outbox_persists_pending_event_across_publisher_restart(tmp_path):
    path = str(tmp_path / "outbox.db")
    s = settings(outbox_path=path)
    req = RevalueRequest(event_id="durable-event", asset_id="MF-DEMO-EQ", price=910000,
                         price_timestamp=NOW, risk_metrics=RiskMetrics())
    down = EventPublisher(s, client=httpx.Client(transport=httpx.MockTransport(lambda r: httpx.Response(503))),
                         sleep=lambda _: None)
    assert down.publish(req).status == "FAILED"
    assert down.outbox_status()["pending"] == 1

    state = {"up": True}
    up = EventPublisher(s, client=httpx.Client(transport=httpx.MockTransport(
        lambda r: httpx.Response(200, json={"data": {"status": "ACCEPTED"}}))),
        sleep=lambda _: None)
    assert len(up.outbox) == 1
    result = up.retry_outbox()
    assert result[0].status == "SENT"
    assert up.outbox_status()["pending"] == 0
    assert up.outbox_status()["sent"] == 1
    down.close()
    up.close()


def test_outbox_permanent_rejection_is_not_retried(tmp_path):
    pub = EventPublisher(settings(outbox_path=str(tmp_path / "outbox.db")),
                         client=httpx.Client(transport=httpx.MockTransport(lambda r: httpx.Response(400))),
                         sleep=lambda _: None)
    req = RevalueRequest(event_id="bad-event", asset_id="MF-DEMO-EQ", price=910000,
                         price_timestamp=NOW, risk_metrics=RiskMetrics())
    assert pub.publish(req).status == "REJECTED"
    assert pub.outbox_status()["pending"] == 0
    assert pub.outbox_status()["rejected"] == 1
    pub.close()



def test_background_worker_retries_pending_events(tmp_path):
    import time
    path = str(tmp_path / "worker-outbox.db")
    s = settings(outbox_path=path, outbox_retry_interval_s=0.01)
    req = RevalueRequest(event_id="worker-event", asset_id="MF-DEMO-EQ", price=910000,
                         price_timestamp=NOW, risk_metrics=RiskMetrics())
    failed = EventPublisher(s, client=httpx.Client(transport=httpx.MockTransport(lambda r: httpx.Response(503))),
                            sleep=lambda _: None)
    assert failed.publish(req).status == "FAILED"
    failed.close()

    recovered = EventPublisher(s, client=httpx.Client(transport=httpx.MockTransport(
        lambda r: httpx.Response(200, json={"data": {"status": "ACCEPTED"}}))), sleep=lambda _: None)
    app = create_app(s, recovered, StaticExposureSource([]))
    with TestClient(app):
        deadline = time.time() + 1
        while recovered.outbox_status()["pending"] and time.time() < deadline:
            time.sleep(0.01)
        assert recovered.outbox_status()["pending"] == 0
        assert recovered.outbox_status()["sent"] == 1


def test_stress_replay_reports_new_breaches_without_publishing():
    from app.models.schemas import StressRequest

    calls = []
    pub = publisher(lambda r: calls.append(r) or httpx.Response(200, json={"data": {}}))
    rm = ReplayManager(settings(), StaticExposureSource([exposure()]), pub, sleep=lambda x: None)
    csv_text = "timestamp,asset_id,price,volume\n2026-02-02T09:30:00Z,MF-DEMO-EQ,100,100000\n"
    report = rm.stress(StressRequest(csv_text=csv_text, shock_bps=1000))

    assert report.assets_tested == 1
    assert report.baseline_breached_credit_lines == []
    assert report.stressed_breached_credit_lines == ["L1"]
    assert report.newly_breached_credit_lines == ["L1"]
    assert report.assets[0].baseline_price == 100 * P
    assert report.assets[0].stressed_price == 90 * P
    assert calls == []


def test_stress_rejects_empty_dataset_and_invalid_shock():
    from app.models.schemas import StressRequest

    rm = ReplayManager(settings(), StaticExposureSource([]), publisher(lambda r: httpx.Response(200)), sleep=lambda x: None)
    with pytest.raises(ValueError):
        rm.stress(StressRequest(csv_text="timestamp,asset_id,price\n", shock_bps=500))
    with pytest.raises(Exception):
        StressRequest(csv_text=CSV, shock_bps=10000)


def test_stress_api_requires_auth_and_returns_report(client):
    csv_text = "timestamp,asset_id,price,volume\n2026-02-02T09:30:00Z,MF-DEMO-EQ,100,100000\n"
    body = {"csv_text": csv_text, "shock_bps": 1000}
    assert client.post("/api/v1/replay/stress", json=body).status_code == 401
    response = client.post("/api/v1/replay/stress", json=body, headers={"X-Service-Key": "s3cret"})
    assert response.status_code == 200
    assert response.json()["newly_breached_credit_lines"] == ["L1"]


# ---- D6 API hardening and observability ----
def test_request_id_security_headers_and_metrics(client):
    response = client.get("/health", headers={"X-Request-ID": "test-request-42"})
    assert response.status_code == 200
    assert response.headers["X-Request-ID"] == "test-request-42"
    assert response.headers["X-Content-Type-Options"] == "nosniff"
    assert response.headers["Cache-Control"] == "no-store"
    assert client.get("/metrics").status_code == 401
    metrics = client.get("/metrics", headers={"X-Service-Key": "s3cret"})
    assert metrics.status_code == 200
    assert metrics.json()["requests"] >= 2
    assert metrics.json()["status_codes"]["200"] >= 1


def test_invalid_request_id_is_replaced(client):
    response = client.get("/health", headers={"X-Request-ID": "bad\r\nheader"})
    assert response.status_code == 200
    assert response.headers["X-Request-ID"] != "bad\r\nheader"


def test_request_body_size_limit(tmp_path):
    app = create_app(settings(price_store_path=str(tmp_path / "prices.db"), max_request_bytes=1024),
                     publisher(lambda r: httpx.Response(200, json={"data": {}})), StaticExposureSource([]))
    response = TestClient(app).post("/api/v1/replay/start", content=b" " * 2048,
                                    headers={"Content-Type": "application/json", "Content-Length": "2048",
                                             "X-Service-Key": "s3cret"})
    assert response.status_code == 413


def test_price_history_limit_rejects_out_of_range(client):
    h = {"X-Service-Key": "s3cret"}
    assert client.get("/api/v1/prices/MF-DEMO-EQ?limit=0", headers=h).status_code == 422
    assert client.get("/api/v1/prices/MF-DEMO-EQ?limit=501", headers=h).status_code == 422


def test_replay_request_requires_exactly_one_source(client):
    headers = {"X-Service-Key": "s3cret"}
    assert client.post("/api/v1/replay/start", json={}, headers=headers).status_code == 422
    assert client.post("/api/v1/replay/start", json={"dataset": "sample_prices.csv", "csv_text": CSV},
                        headers=headers).status_code == 422


def test_replay_resource_limits_and_dataset_extension(tmp_path):
    from app.replay.replay import ReplayManager
    s = settings(replay_dir=str(tmp_path), max_replay_ticks=1)
    pub = publisher(lambda r: httpx.Response(200, json={"data": {}}))
    manager = ReplayManager(s, StaticExposureSource([]), pub)
    with pytest.raises(ValueError, match="maximum of 1"):
        manager._load(ReplayRequest(csv_text=CSV))
    with pytest.raises(ValueError, match="CSV file name"):
        manager._load(ReplayRequest(dataset="../sample.txt"))


def test_read_api_endpoints_require_service_auth(client):
    assert client.get("/api/v1/prices/MF-DEMO-EQ").status_code == 401
    assert client.get("/api/v1/risk/assets/MF-DEMO-EQ").status_code == 401
    assert client.get("/api/v1/risk/exposures").status_code == 401
    assert client.get("/api/v1/replay/unknown-job").status_code == 401


def test_csv_provider_rejects_missing_columns_and_bad_rows():
    with pytest.raises(ValueError, match="must contain"):
        CSVPriceProvider("timestamp,asset_id\n2026-01-01T00:00:00Z,A\n")
    with pytest.raises(ValueError, match="invalid CSV row 2"):
        CSVPriceProvider("timestamp,asset_id,price\nnot-a-date,A,100\n")
    with pytest.raises(ValueError, match="no price observations"):
        CSVPriceProvider("timestamp,asset_id,price\n")


def test_settings_reject_invalid_resource_limits():
    with pytest.raises(ValueError, match="request and replay limits"):
        settings(max_request_bytes=100, max_replay_ticks=100, max_active_replays=1)
    with pytest.raises(ValueError, match="request and replay limits"):
        settings(max_request_bytes=1024, max_replay_ticks=0, max_active_replays=1)
