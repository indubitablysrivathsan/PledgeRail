from datetime import datetime
from typing import Literal, Optional

from pydantic import BaseModel, Field, ConfigDict, model_validator

PRICE_SCALE = 10_000  # prices are integers in 1/10_000 INR, identical to the Go backend


class PriceUpdate(BaseModel):
    event_id: str = Field(min_length=1)
    asset_id: str = Field(min_length=1)
    price: int = Field(gt=0, description="1/10_000 INR per unit")
    timestamp: datetime
    source: str = "publisher"
    sequence_number: int = Field(default=0, ge=0)


class RiskMetrics(BaseModel):
    """Field names match the Go backend's risk_metrics contract exactly (no extras allowed there)."""
    volatility_bps: Optional[int] = None
    recommended_haircut_bps: Optional[int] = None
    drawdown_bps: Optional[int] = None
    potential_breach: Optional[bool] = None


class RevalueRequest(BaseModel):
    event_id: str
    asset_id: str
    price: int
    price_timestamp: datetime
    affected_credit_line_ids: list[str] = Field(default_factory=list)
    risk_metrics: RiskMetrics
    source: str = "risk-engine"


class Position(BaseModel):
    asset_id: str = Field(min_length=1)
    units: int = Field(gt=0)  # micro-units
    asset_class: str = Field(min_length=1)


class Exposure(BaseModel):
    credit_line_id: str = Field(min_length=1)
    drawn: int = Field(ge=0)  # paise
    sanctioned: int = Field(ge=0)
    positions: list[Position]


class SubmissionResult(BaseModel):
    status: Literal["SENT", "FAILED", "SKIPPED", "REJECTED"]
    attempts: int = 0
    detail: Optional[str] = None
    ack: Optional[dict] = None


class ProcessResult(BaseModel):
    event_id: str
    status: Literal["ACCEPTED", "DUPLICATE", "REJECTED_STALE", "REJECTED_INVALID"]
    reason: Optional[str] = None
    affected_credit_line_ids: list[str] = Field(default_factory=list)
    potentially_breached: list[str] = Field(default_factory=list)
    metrics: Optional[RiskMetrics] = None
    submission: Optional[SubmissionResult] = None
    exposure_status: Optional[Literal["AVAILABLE", "UNAVAILABLE"]] = None
    unknown_credit_line_ids: list[str] = Field(default_factory=list)


class AssetRisk(BaseModel):
    asset_id: str
    asset_class: Optional[str] = None
    latest_price: Optional[int]
    observations: int
    volatility_observations: int
    sampling_gap_reset: bool = False
    volatility_bps: Optional[int]
    drawdown_bps: Optional[int]
    recommended_haircut_bps: Optional[int]
    liquidity_score: Optional[float]
    methodology: str = "prototype: daily-close log-return volatility; floor + z*daily_vol*sqrt(horizon) + volume-activity add-on, capped at class max. Missing volume uses full add-on; insufficient history or unknown class yields no recommendation. Not regulatory advice."


class RecalcRequest(BaseModel):
    asset_ids: list[str] = Field(default_factory=list, max_length=500)


class ReplayRequest(BaseModel):
    model_config = ConfigDict(extra="forbid")
    dataset: Optional[str] = Field(None, description="file name inside REPLAY_DATA_DIR")
    csv_text: Optional[str] = Field(None, description="inline CSV with timestamp,asset_id,price[,volume]")
    events_per_second: float = Field(0, ge=0, allow_inf_nan=False)  # 0 = as fast as possible
    batch_size: int = Field(1, ge=1, le=5000)
    submit: bool = Field(False, description="forward events to the Go backend (it will reject prices that do not match ledger attestations)")

    @model_validator(mode="after")
    def validate_source(self):
        if bool(self.dataset) == bool(self.csv_text):
            raise ValueError("provide exactly one of dataset or csv_text")
        return self


class ReplayStatus(BaseModel):
    job_id: str
    state: Literal["PENDING", "RUNNING", "COMPLETED", "STOPPED", "FAILED"]
    total: int = 0
    processed: int = 0
    accepted: int = 0
    rejected: int = 0
    breaches: int = 0
    error: Optional[str] = None


class StressRequest(BaseModel):
    model_config = ConfigDict(extra="forbid")
    dataset: Optional[str] = Field(None, description="file name inside REPLAY_DATA_DIR")
    csv_text: Optional[str] = Field(None, description="inline CSV with timestamp,asset_id,price[,volume]")
    shock_bps: int = Field(ge=1, lt=10000, description="uniform collateral price decline applied after the historical replay")

    @model_validator(mode="after")
    def validate_source(self):
        if bool(self.dataset) == bool(self.csv_text):
            raise ValueError("provide exactly one of dataset or csv_text")
        return self


class StressAssetResult(BaseModel):
    asset_id: str
    baseline_price: int
    stressed_price: int
    baseline_breached_credit_lines: list[str] = Field(default_factory=list)
    stressed_breached_credit_lines: list[str] = Field(default_factory=list)
    baseline_haircut_bps: Optional[int] = None
    stressed_haircut_bps: Optional[int] = None
    baseline_drawdown_bps: Optional[int] = None
    stressed_drawdown_bps: Optional[int] = None


class StressReport(BaseModel):
    shock_bps: int
    assets_tested: int
    baseline_breached_credit_lines: list[str] = Field(default_factory=list)
    stressed_breached_credit_lines: list[str] = Field(default_factory=list)
    newly_breached_credit_lines: list[str] = Field(default_factory=list)
    unknown_credit_lines: list[str] = Field(default_factory=list)
    assets: list[StressAssetResult] = Field(default_factory=list)
    note: str = "Simulation only. No events are submitted to the Go backend and no ledger state is changed."
