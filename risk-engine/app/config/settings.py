import os
from dataclasses import dataclass, field
from pathlib import Path

# Real market history shipped with the risk engine (built by scripts/build_price_history.py).
# Resolved from this file, so it works from a venv in any directory and inside the container.
BUNDLED_PRICE_HISTORY = str(Path(__file__).resolve().parents[2] / "data" / "historical_prices.csv")


def _i(k: str, d: int) -> int:
    return int(os.environ.get(k, d))


@dataclass
class Settings:
    backend_url: str = field(default_factory=lambda: os.environ.get("BACKEND_URL", "http://localhost:8080"))
    service_secret: str = field(default_factory=lambda: os.environ.get("RISK_ENGINE_SECRET", ""))
    max_price_age_s: int = field(default_factory=lambda: _i("MAX_PRICE_AGE_HOURS", 24) * 3600)
    watch_bps: int = field(default_factory=lambda: _i("MARGIN_WATCH_BPS", 4600))
    margin_call_bps: int = field(default_factory=lambda: _i("MARGIN_CALL_BPS", 5200))
    vol_window: int = field(default_factory=lambda: _i("VOL_WINDOW", 20))
    vol_max_gap_days: int = field(default_factory=lambda: _i("VOL_MAX_GAP_DAYS", 5))
    submit_max_attempts: int = field(default_factory=lambda: _i("SUBMIT_MAX_ATTEMPTS", 4))
    submit_backoff_s: float = field(default_factory=lambda: float(os.environ.get("SUBMIT_BACKOFF_SECONDS", "0.5")))
    exposure_file: str = field(default_factory=lambda: os.environ.get("EXPOSURE_FILE", ""))
    submit_replay_events: bool = field(default_factory=lambda: os.environ.get("SUBMIT_REPLAY_EVENTS", "false") == "true")
    replay_dir: str = field(default_factory=lambda: os.environ.get("REPLAY_DATA_DIR", "data"))
    price_provider: str = field(default_factory=lambda: (os.environ.get("PRICE_PROVIDER") or "csv").lower())
    price_history_file: str = field(default_factory=lambda: os.environ.get("PRICE_HISTORY_FILE") or BUNDLED_PRICE_HISTORY)
    price_history_max_points: int = field(default_factory=lambda: _i("PRICE_HISTORY_MAX_POINTS", 1000))
    price_store_path: str = field(default_factory=lambda: os.environ.get("PRICE_STORE_PATH", "data/prices.db"))
    outbox_path: str = field(default_factory=lambda: os.environ.get("RISK_OUTBOX_PATH", "data/risk_outbox.db"))
    outbox_retry_interval_s: float = field(default_factory=lambda: float(os.environ.get("OUTBOX_RETRY_INTERVAL_SECONDS", "5")))
    max_request_bytes: int = field(default_factory=lambda: _i("MAX_REQUEST_BYTES", 5 * 1024 * 1024))
    max_replay_ticks: int = field(default_factory=lambda: _i("MAX_REPLAY_TICKS", 100000))
    max_active_replays: int = field(default_factory=lambda: _i("MAX_ACTIVE_REPLAYS", 2))


    def __post_init__(self):
        if self.price_provider not in ("mock", "csv"):
            raise ValueError("PRICE_PROVIDER must be mock or csv")
        if self.price_provider == "csv" and not self.price_history_file:
            raise ValueError("PRICE_HISTORY_FILE is required when PRICE_PROVIDER=csv")
        if self.vol_window < 2 or self.vol_max_gap_days < 2:
            raise ValueError("VOL_WINDOW must be at least 2 and VOL_MAX_GAP_DAYS at least 2")
        if self.price_history_max_points < 2:
            raise ValueError("PRICE_HISTORY_MAX_POINTS must be at least 2")
        if self.submit_max_attempts < 1 or self.submit_backoff_s < 0 or self.outbox_retry_interval_s <= 0:
            raise ValueError("retry attempts must be positive; retry delays must be non-negative")
        if self.max_request_bytes < 1024 or self.max_replay_ticks < 1 or self.max_active_replays < 1:
            raise ValueError("request and replay limits must be positive (request limit >= 1024 bytes)")
