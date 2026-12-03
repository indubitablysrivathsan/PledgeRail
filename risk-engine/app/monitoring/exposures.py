import json
from abc import ABC, abstractmethod
from typing import Optional

import httpx

from app.config.settings import Settings
from app.models.schemas import Exposure


class ExposureUnavailable(Exception):
    """The exposure snapshot could not be retrieved or validated."""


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
    """Read-only, service-key-authenticated snapshot from the Go backend."""

    def __init__(self, s: Settings, client: Optional[httpx.Client] = None):
        self.s, self.client = s, client or httpx.Client(timeout=10.0)

    def exposures(self) -> list[Exposure]:
        try:
            r = self.client.get(f"{self.s.backend_url}/api/v1/margin/exposures",
                                headers={"X-Risk-Engine-Key": self.s.service_secret})
            r.raise_for_status()
            data = r.json()["data"]
            if not isinstance(data, list):
                raise ValueError("exposure data must be a list")
            return [Exposure(**e) for e in data]
        except (httpx.HTTPError, ValueError, KeyError, TypeError) as e:
            raise ExposureUnavailable(f"backend exposure snapshot unavailable: {e}") from e
