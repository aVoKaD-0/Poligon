"""Read the exact published Platform registration fixture, never invent version IDs."""
from copy import deepcopy
from dataclasses import dataclass
import hashlib
from importlib.resources import files
from pathlib import Path

from pydantic import TypeAdapter
from .capabilities import definition, definition_hash, schema_hashes
from .models import ID, dumps, loads


class CatalogError(ValueError):
    pass


@dataclass(frozen=True)
class SharedCatalog:
    _document: dict
    _template: dict
    _source: dict

    def version(self, kind):
        return deepcopy(next(v for v in self._document["versions"] if v["kind"] == kind))

    @property
    def template(self):
        return deepcopy(self._template)

    @property
    def source(self):
        return deepcopy(self._source)

    @property
    def registration_command(self):
        return self._document["registration_command"]


def load_catalog(path: str | Path | None = None) -> SharedCatalog:
    data = files("poligon_intelligence").joinpath("data")
    try:
        source = loads(data.joinpath("platform-source.json").read_bytes())
        payloads = {}
        for item in source["contracts"]:
            resource = item["resource"]
            raw = Path(path).read_bytes() if path is not None and resource == "platform-integration.v1.json" else data.joinpath(resource).read_bytes()
            if hashlib.sha256(raw).hexdigest() != item["sha256"]:
                raise CatalogError("Catalog bytes differ from the pinned published Platform contract")
            payloads[resource] = loads(raw)
        document, template = payloads["platform-integration.v1.json"], payloads["scenario-integration.v1.json"]
        if type(document.get("schema_version")) is not int or document["schema_version"] != 1 or document.get("profile") != "local-text.v1":
            raise CatalogError("Unsupported Platform integration catalog")
        versions = document["versions"]
        if not isinstance(versions, list) or len(versions) != 3:
            raise CatalogError("Catalog must contain environment, simulator and evaluator")
        kinds, ids = set(), set()
        for row in versions:
            kind = row["kind"]
            if not isinstance(kind, str) or kind not in {"environment", "simulator", "evaluator"} or kind in kinds:
                raise CatalogError("Unsupported or repeated catalog kind")
            TypeAdapter(ID).validate_python(row["id"])
            if row["id"] in ids:
                raise CatalogError("Repeated catalog version ID")
            kinds.add(kind); ids.add(row["id"])
            digest = hashlib.sha256(dumps(row["definition"]).encode()).hexdigest()
            if digest != row["definition_sha256"]:
                raise CatalogError("Catalog definition checksum mismatch")
            if kind in {"simulator", "evaluator"} and (row["definition"] != definition(kind) or digest != definition_hash(kind)):
                raise CatalogError("Published catalog definition differs from this Intelligence provider")
            if kind == "environment" and row["definition"] != {
                "schema_version": 1, "template_id": "field-service", "template_version": "v1", "capability_version": "field-service.v1"
            }:
                raise CatalogError("Unsupported Environment definition")
        if document["provider_schema_hashes"]["intelligence"] != schema_hashes():
            raise CatalogError("Catalog schema hashes differ from this Intelligence provider")
        if not isinstance(document["registration_command"], str) or not document["registration_command"]:
            raise CatalogError("Catalog lacks the provider registration command")
        return SharedCatalog(document, template, source)
    except CatalogError:
        raise
    except (OSError, ValueError, TypeError, KeyError, StopIteration) as error:
        raise CatalogError("Published Platform catalog is missing or invalid; refresh the pinned upstream contracts") from error
