import asyncio
from contextlib import asynccontextmanager
import json
import logging
import sys

from fastapi import FastAPI

from app.api.routes import router
from app.config.settings import Settings
from app.event_publisher.publisher import EventPublisher
from app.monitoring.exposures import BackendExposureSource, ExposureSource, StaticExposureSource
from app.monitoring.monitor import MonitoringService
from app.pricing.store import PriceStore
from app.pricing.repository import PriceRepository
from app.providers.base import CSVPriceProvider, MockPriceProvider, PriceProvider
from app.replay.replay import ReplayManager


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
