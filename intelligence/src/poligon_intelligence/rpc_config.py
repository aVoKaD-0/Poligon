"""Explicit local profiles; secrets are excluded from representations and errors."""
from dataclasses import dataclass, field
import os

from pydantic import TypeAdapter
from .models import ID


@dataclass(frozen=True)
class RpcConfig:
    profile: str = "standalone"
    token: str = field(default="", repr=False)
    insecure_local: bool = False
    platform_token: str = field(default="", repr=False)
    runner_token: str = field(default="", repr=False)
    simulator_version_id: str | None = None
    evaluator_version_id: str | None = None

    def __post_init__(self):
        if self.profile not in {"standalone", "integration"}:
            raise ValueError("unknown Intelligence RPC profile")
        for value in (self.token, self.platform_token, self.runner_token):
            if value and (not value.isascii() or value.strip() != value or any(c in value for c in "\r\n\x00")):
                raise ValueError("invalid service token configuration")
        for value in (self.simulator_version_id, self.evaluator_version_id):
            if value is not None:
                TypeAdapter(ID).validate_python(value)
        if self.profile == "integration":
            if self.insecure_local or self.token:
                raise ValueError("integration profile cannot use standalone authentication")
            if not self.platform_token or not self.runner_token or self.platform_token == self.runner_token:
                raise ValueError("integration requires distinct PLATFORM_SERVICE_TOKEN and RUNNER_SERVICE_TOKEN")
            if self.simulator_version_id and self.simulator_version_id == self.evaluator_version_id:
                raise ValueError("simulator and evaluator must have different version IDs")
        elif not self.token and not self.insecure_local:
            raise ValueError("set INTELLIGENCE_TOKEN or opt into --insecure-local")

    @classmethod
    def from_environment(cls, profile="standalone", insecure_local=False):
        integration = profile == "integration"
        simulator = os.environ.get("INTELLIGENCE_SIMULATOR_VERSION_ID") or None
        evaluator = os.environ.get("INTELLIGENCE_EVALUATOR_VERSION_ID") or None
        if integration:
            from .platform_catalog import load_catalog
            shared = load_catalog(os.environ.get("INTELLIGENCE_CATALOG_PATH") or None)
            expected_simulator, expected_evaluator = shared.version("simulator")["id"], shared.version("evaluator")["id"]
            if simulator not in (None, expected_simulator) or evaluator not in (None, expected_evaluator):
                raise ValueError("Configured version IDs differ from the pinned published Platform catalog")
            simulator, evaluator = expected_simulator, expected_evaluator
        return cls(profile=profile, insecure_local=insecure_local,
            token="" if integration else os.environ.get("INTELLIGENCE_TOKEN", ""),
            platform_token=os.environ.get("PLATFORM_SERVICE_TOKEN", "") if integration else "",
            runner_token=os.environ.get("RUNNER_SERVICE_TOKEN", "") if integration else "",
            simulator_version_id=simulator, evaluator_version_id=evaluator)
