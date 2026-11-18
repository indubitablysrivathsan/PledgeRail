import os
from dataclasses import dataclass, field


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
    submit_max_attempts: int = field(default_factory=lambda: _i("SUBMIT_MAX_ATTEMPTS", 4))
    submit_backoff_s: float = field(default_factory=lambda: float(os.environ.get("SUBMIT_BACKOFF_SECONDS", "0.5")))
    exposure_file: str = field(default_factory=lambda: os.environ.get("EXPOSURE_FILE", ""))
    submit_replay_events: bool = field(default_factory=lambda: os.environ.get("SUBMIT_REPLAY_EVENTS", "false") == "true")
    replay_dir: str = field(default_factory=lambda: os.environ.get("REPLAY_DATA_DIR", "data"))
