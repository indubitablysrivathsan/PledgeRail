import json
from abc import ABC, abstractmethod
from typing import Optional

import httpx

from app.config.settings import Settings
from app.models.schemas import Exposure


class ExposureSource(ABC):
    @abstractmethod
    def exposures(self) -> list[Exposure]: ...


class StaticExposureSource(ExposureSource):
    def __init__(self, items: list[Exposure]):
        self.items = items

    @classmethod
    def from_file(cls, path: str) -> "StaticExposureSource":
        with open(path, encoding="utf-8") as f:
            return cls([Exposure(**e) for e in json.load(f)])

    def exposures(self) -> list[Exposure]:
        return list(self.items)


class BackendExposureSource(ExposureSource):
    """Read-only pull of active credit-line exposures from the Go backend (service-key auth)."""

    def __init__(self, s: Settings, client: Optional[httpx.Client] = None):
        self.s, self.client = s, client or httpx.Client(timeout=10.0)

    def exposures(self) -> list[Exposure]:
        r = self.client.get(f"{self.s.backend_url}/api/v1/margin/exposures", headers={"X-Risk-Engine-Key": self.s.service_secret})
        r.raise_for_status()
        return [Exposure(**e) for e in r.json()["data"]]


class SafeExposureSource(ExposureSource):
    """Degrades to 'no exposures' if the backend is unreachable (the backend still discovers
    affected lines itself when the event lists none)."""

    def __init__(self, inner: ExposureSource):
        self.inner = inner

    def exposures(self) -> list[Exposure]:
        try:
            return self.inner.exposures()
        except Exception:  # noqa: BLE001
            return []
