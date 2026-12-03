"""Checks on the committed real-market price history (data/historical_prices.csv)."""
import os

import httpx
from fastapi.testclient import TestClient

from app.main import create_app
from app.monitoring.exposures import StaticExposureSource
from app.providers.base import CSVPriceProvider
from tests.test_risk import exposure, publisher, settings

DATA = os.path.join(os.path.dirname(__file__), "..", "data")
HISTORY = os.path.join(DATA, "historical_prices.csv")

# Must match the prices backend/internal/server/seed.go submits for each asset.
SEED_PRICES = {"MF-DEMO-EQ": 100, "EQ-ACME": 500, "BD-GSEC-34": 1000, "FD-BANKA-01": 1, "GOLD-1G": 7500}


def test_history_covers_every_seeded_asset_and_ends_at_the_seed_price():
    provider = CSVPriceProvider.from_file(HISTORY)
    assert sorted(provider.assets()) == sorted(SEED_PRICES)
    for asset, rupees in SEED_PRICES.items():
        history = provider.history(asset)
        assert len(history) > 1000, asset
        assert history[-1].price == rupees * 10_000, asset


def test_history_reproduces_the_4_june_2024_crash():
    by_day = {t.timestamp.date().isoformat(): t.price for t in CSVPriceProvider.from_file(HISTORY).history("MF-DEMO-EQ")}
    change = by_day["2024-06-04"] / by_day["2024-06-03"] - 1
    assert -0.0600 < change < -0.0585  # Nifty 50 closed 5.93% down


def test_history_has_no_data_glitches():
    provider = CSVPriceProvider.from_file(HISTORY)
    for asset in SEED_PRICES:
        prices = [t.price for t in provider.history(asset)]
        worst = max(max(b / a, a / b) for a, b in zip(prices, prices[1:]))
        assert worst < 1.5, f"{asset} has a day-on-day move of {worst:.1f}x"


def test_crash_window_files_load():
    for name in ("crash_2024_06_04.csv", "crash_2020_03.csv"):
        provider = CSVPriceProvider.from_file(os.path.join(DATA, name))
        assert sorted(provider.assets()) == sorted(SEED_PRICES), name


def test_real_history_gives_a_haircut_recommendation(tmp_path):
    s = settings(price_provider="csv", price_history_file=HISTORY, price_store_path=str(tmp_path / "prices.db"))
    app = create_app(s, publisher(lambda r: httpx.Response(200, json={"data": {}})), StaticExposureSource([exposure()]))
    risk = TestClient(app).get("/api/v1/risk/assets/MF-DEMO-EQ", headers={"X-Service-Key": "s3cret"}).json()
    assert risk["recommended_haircut_bps"] is not None
    assert risk["volatility_bps"] is not None
