import asyncio
from contextlib import asynccontextmanager
import json
import logging
import sys
import threading
import time
import uuid

from fastapi import FastAPI, Request
from fastapi.responses import JSONResponse

from app.api.routes import router
from app.config.settings import Settings
from app.event_publisher.publisher import EventPublisher
from app.monitoring.exposures import BackendExposureSource, ExposureSource, StaticExposureSource
from app.monitoring.monitor import MonitoringService
from app.pricing.store import PriceStore
from app.pricing.repository import PriceRepository
from app.providers.base import CSVPriceProvider, MockPriceProvider, PriceProvider
from app.replay.replay import ReplayManager


log = logging.getLogger("risk.app")


class JsonFormatter(logging.Formatter):
    def format(self, r: logging.LogRecord) -> str:
        return json.dumps({"ts": self.formatTime(r), "level": r.levelname, "logger": r.name, "msg": r.getMessage()})


def create_app(settings: Settings | None = None, publisher: EventPublisher | None = None,
               exposures: ExposureSource | None = None, provider: PriceProvider | None = None) -> FastAPI:
    s = settings or Settings()
    h = logging.StreamHandler(sys.stdout)
    h.setFormatter(JsonFormatter())
    logging.basicConfig(level=logging.INFO, handlers=[h], force=True)
    @asynccontextmanager
    async def lifespan(app: FastAPI):
        async def retry_loop():
            while True:
                await asyncio.sleep(s.outbox_retry_interval_s)
                try:
                    results = await asyncio.to_thread(pub.retry_outbox)
                    if results:
                        logging.getLogger("risk.publisher").info(
                            "outbox retry cycle processed=%d pending=%d", len(results), pub.outbox_status()["pending"])
                except Exception:
                    logging.getLogger("risk.publisher").exception("outbox retry cycle failed")

        task = asyncio.create_task(retry_loop())
        app.state.outbox_task = task
        try:
            yield
        finally:
            task.cancel()
            try:
                await task
            except asyncio.CancelledError:
                pass
            pub.close()

    app = FastAPI(title="PledgeRail Risk Engine", version="0.1.0",
                  description="Monitors prices and requests revaluation. Never mutates ledger or financial state.",
                  lifespan=lifespan)
    app.state.http_metrics = {"requests": 0, "errors": 0, "in_flight": 0, "duration_ms_total": 0.0,
                              "status_codes": {}}
    app.state.metrics_lock = threading.Lock()

    @app.middleware("http")
    async def observe_requests(request: Request, call_next):
        started = time.perf_counter()
        request_id = request.headers.get("X-Request-ID", "")
        if not request_id or len(request_id) > 128 or not all(c.isalnum() or c in "._-" for c in request_id):
            request_id = uuid.uuid4().hex
        length = request.headers.get("content-length")
        if length and length.isdigit() and int(length) > s.max_request_bytes:
            response = JSONResponse(status_code=413, content={"detail": "request body exceeds configured limit"})
        else:
            with app.state.metrics_lock:
                app.state.http_metrics["in_flight"] += 1
            try:
                response = await call_next(request)
            except Exception:
                log.exception("unhandled request error request_id=%s", request_id)
                response = JSONResponse(status_code=500, content={"detail": "internal server error"})
            finally:
                with app.state.metrics_lock:
                    app.state.http_metrics["in_flight"] -= 1
        elapsed = (time.perf_counter() - started) * 1000
        with app.state.metrics_lock:
            metrics = app.state.http_metrics
            metrics["requests"] += 1
            metrics["errors"] += response.status_code >= 500
            metrics["duration_ms_total"] += elapsed
            key = str(response.status_code)
            metrics["status_codes"][key] = metrics["status_codes"].get(key, 0) + 1
        response.headers["X-Request-ID"] = request_id
        response.headers["X-Content-Type-Options"] = "nosniff"
        response.headers["Cache-Control"] = "no-store"
        log.info("http request_id=%s method=%s path=%s status=%d duration_ms=%.2f",
                 request_id, request.method, request.url.path, response.status_code, elapsed)
        return response

    store = PriceStore(max_age_s=s.max_price_age_s, max_points=s.price_history_max_points)
    repository = PriceRepository(s.price_store_path)
    if provider:
        prov = provider
    elif s.price_provider == "csv":
        prov = CSVPriceProvider.from_file(s.price_history_file)
    else:
        prov = MockPriceProvider()
    ticks = [t for a in prov.assets() for t in prov.history(a)]
    ticks.extend(repository.latest(s.price_history_max_points))
    for asset_id in {t.asset_id for t in ticks}:
        store.seed(sorted((t for t in ticks if t.asset_id == asset_id), key=lambda t: (t.timestamp, t.sequence_number)))
    pub = publisher or EventPublisher(s)
    exp = exposures or (StaticExposureSource.from_file(s.exposure_file) if s.exposure_file else BackendExposureSource(s))
    app.state.settings, app.state.store, app.state.publisher = s, store, pub
    app.state.price_repository = repository
    app.state.monitor = MonitoringService(s, store, exp, pub, repository=repository)
    app.state.replay = ReplayManager(s, exp, pub)
    app.include_router(router)

    return app


app = create_app()
