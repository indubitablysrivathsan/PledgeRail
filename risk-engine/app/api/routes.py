import hmac
import logging
from datetime import datetime, timezone

from fastapi import APIRouter, Depends, Header, HTTPException, Request, Query

from app.models.schemas import AssetRisk, PriceUpdate, ProcessResult, RecalcRequest, ReplayRequest, ReplayStatus, StressRequest, StressReport
from app.monitoring.exposures import ExposureUnavailable

log = logging.getLogger("risk.api")
router = APIRouter()


def service_auth(request: Request, x_service_key: str = Header(default="")):
    secret = request.app.state.settings.service_secret
    if not secret or not hmac.compare_digest(x_service_key, secret):
        raise HTTPException(status_code=401, detail="invalid service key")


@router.get("/health")
def health():
    return {"status": "ok"}


@router.get("/metrics", dependencies=[Depends(service_auth)])
def metrics(request: Request):
    with request.app.state.metrics_lock:
        data = dict(request.app.state.http_metrics)
        data["status_codes"] = dict(data["status_codes"])
    data["average_duration_ms"] = round(data["duration_ms_total"] / data["requests"], 2) if data["requests"] else 0
    data.pop("duration_ms_total", None)
    return data


@router.get("/ready")
def ready(request: Request):
    st = request.app.state
    return {"status": "ready", "assets_tracked": len(st.store.assets()), "outbox": st.publisher.outbox_status()}


@router.post("/api/v1/prices", response_model=ProcessResult, dependencies=[Depends(service_auth)])
def receive_price(u: PriceUpdate, request: Request):
    res = request.app.state.monitor.handle_price(u)
    log.info("price event=%s asset=%s status=%s breached=%s", u.event_id, u.asset_id, res.status, res.potentially_breached)
    return res


@router.get("/api/v1/prices/{asset_id}", dependencies=[Depends(service_auth)])
def get_prices(asset_id: str, request: Request, limit: int = Query(default=50, ge=1, le=500)):
    h = request.app.state.store.history(asset_id, limit)
    if not h:
        raise HTTPException(404, "unknown asset")
    return {"asset_id": asset_id, "prices": [{"timestamp": t.timestamp, "price": t.price, "volume": t.volume, "sequence_number": t.sequence_number, "event_id": t.event_id} for t in h]}


@router.get("/api/v1/risk/assets/{asset_id}", response_model=AssetRisk, dependencies=[Depends(service_auth)])
def asset_risk(asset_id: str, request: Request):
    try:
        r = request.app.state.monitor.asset_risk(asset_id)
    except ExposureUnavailable as e:
        raise HTTPException(503, str(e)) from e
    if r.observations == 0:
        raise HTTPException(404, "unknown asset")
    return r


@router.post("/api/v1/risk/recalculate", response_model=list[ProcessResult], dependencies=[Depends(service_auth)])
def recalc(body: RecalcRequest, request: Request):
    return request.app.state.monitor.recalculate(body.asset_ids)


@router.get("/api/v1/risk/exposures", dependencies=[Depends(service_auth)])
def exposures(request: Request):
    mon = request.app.state.monitor
    try:
        snapshot = mon.exposures.exposures()
    except ExposureUnavailable as e:
        raise HTTPException(503, str(e)) from e
    out = []
    for e in snapshot:
        ltv = mon.indicative_ltv_bps(e)
        out.append({"credit_line_id": e.credit_line_id, "drawn": e.drawn, "indicative_ltv_bps": ltv,
                    "potential_breach": None if ltv is None else ltv >= request.app.state.settings.watch_bps,
                    "risk_status": "UNKNOWN" if ltv is None else "AVAILABLE",
                    "unknown_assets": sorted(p.asset_id for p in e.positions if mon.store.latest(p.asset_id) is None),
                    "assets": sorted({p.asset_id for p in e.positions})})
    return {"as_of": datetime.now(timezone.utc), "exposures": out}


@router.post("/api/v1/replay/start", response_model=ReplayStatus, dependencies=[Depends(service_auth)])
def replay_start(req: ReplayRequest, request: Request):
    try:
        return request.app.state.replay.start(req)
    except FileNotFoundError:
        raise HTTPException(404, "dataset not found")
    except ValueError as e:
        raise HTTPException(400, str(e))


@router.post("/api/v1/replay/stress", response_model=StressReport, dependencies=[Depends(service_auth)])
def replay_stress(req: StressRequest, request: Request):
    try:
        return request.app.state.replay.stress(req)
    except FileNotFoundError:
        raise HTTPException(404, "dataset not found")
    except ValueError as e:
        raise HTTPException(400, str(e))


@router.get("/api/v1/replay/{job_id}", response_model=ReplayStatus, dependencies=[Depends(service_auth)])
def replay_get(job_id: str, request: Request):
    st = request.app.state.replay.get(job_id)
    if not st:
        raise HTTPException(404, "unknown job")
    return st


@router.post("/api/v1/replay/{job_id}/stop", response_model=ReplayStatus, dependencies=[Depends(service_auth)])
def replay_stop(job_id: str, request: Request):
    st = request.app.state.replay.stop(job_id)
    if not st:
        raise HTTPException(404, "unknown job")
    return st



@router.get("/api/v1/operations/outbox", dependencies=[Depends(service_auth)])
def outbox_status(request: Request):
    return request.app.state.publisher.outbox_status()
