from contextlib import redirect_stdout
import io
import os
from pathlib import Path
import runpy
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

from poligon_intelligence.models import Scenario, dumps, loads
from poligon_intelligence.platform_catalog import CatalogError, load_catalog
from poligon_intelligence.rpc_config import RpcConfig
from poligon_intelligence.scenario_export import platform_definition
from poligon_intelligence.scenarios import catalog, vary

ROOT = Path(__file__).resolve().parents[1]


class CatalogExportTests(unittest.TestCase):
    def call_export(self, *args):
        with patch.object(sys, "argv", ["export_platform_scenarios.py", *map(str, args)]), redirect_stdout(io.StringIO()) as stream:
            runpy.run_path(str(ROOT / "scripts/export_platform_scenarios.py"), run_name="__main__")
        return loads(stream.getvalue())

    def integration_env(self, **extra):
        return dict(PLATFORM_SERVICE_TOKEN="platform-fixture", RUNNER_SERVICE_TOKEN="runner-fixture",
                    INTELLIGENCE_SIMULATOR_VERSION_ID="", INTELLIGENCE_EVALUATOR_VERSION_ID="",
                    INTELLIGENCE_CATALOG_PATH="", **extra)

    def test_default_export_matches_published_platform_fixture(self):
        shared = load_catalog()
        value = platform_definition(catalog()["timeout-after-save"])
        self.assertEqual(value, shared.template)
        self.assertEqual(value["template_id"], "field-service")
        self.assertEqual(value["template_version"], "v1")
        self.assertEqual(value["simulator_version_id"], shared.version("simulator")["id"])

    def test_explicit_dataset_binding_changes_only_resource_identity(self):
        uid = "00000000-0000-4000-8000-000000000123"
        before = platform_definition(catalog()["timeout-after-save"])
        after = platform_definition(catalog()["timeout-after-save"], dataset_item_id=uid)
        before["dataset_item_id"] = uid
        self.assertEqual(after, before)
        with self.assertRaises(ValueError): platform_definition(catalog()["create"], dataset_item_id="not-uuid")

    def test_existing_scenarios_and_variations_preserve_goal_and_conditions(self):
        for scenario in list(catalog().values()) + [vary(catalog()["create"], 7, "Тестоград, Новая 3")]:
            with self.subTest(scenario=scenario.id):
                if scenario.initial.orders:
                    with self.assertRaises(ValueError): platform_definition(scenario)
                else:
                    value = platform_definition(scenario)
                    self.assertEqual(Scenario.model_validate(value["client_known_facts"]["intelligence_scenario"]), scenario)
                    self.assertEqual(value["client_goal"], scenario.goal)
                    self.assertEqual(value["fault_rules"], scenario.fault_rules)

    def test_manifest_distinguishes_catalog_ids_templates_and_published_versions(self):
        with tempfile.TemporaryDirectory(dir=Path(__file__).parent) as tmp:
            output = Path(tmp) / "export"
            manifest = self.call_export("--output", output)
            self.assertFalse(manifest["catalog_registration_checked"])
            self.assertFalse(manifest["scenario_versions_published"])
            self.assertEqual(manifest["exports"][0]["dataset_item_binding"], "template_requires_platform_resource_id")
            self.assertEqual(loads((output / "timeout-after-save.json").read_text(encoding="utf-8")), load_catalog().template)
            bound = self.call_export("--output", output, "--dataset-item-id", "00000000-0000-4000-8000-000000000123")
            self.assertEqual(bound["exports"][0]["dataset_item_binding"], "caller_supplied_platform_resource")

    def test_bad_catalog_and_initial_orders_create_no_export_files(self):
        with tempfile.TemporaryDirectory(dir=Path(__file__).parent) as tmp:
            output = Path(tmp) / "must-not-exist"
            bad = Path(tmp) / "bad-catalog.json"
            bad.write_text("{}", encoding="utf-8")
            with self.assertRaises(CatalogError): self.call_export("--output", output, "--catalog", bad)
            self.assertFalse(output.exists())
            with self.assertRaises(ValueError): self.call_export("--output", output, "--scenario", "create", "--scenario", "cancel")
            self.assertFalse(output.exists())

    def test_shared_dataset_binding_cannot_be_applied_to_multiple_templates(self):
        with self.assertRaises(SystemExit), redirect_stdout(io.StringIO()), patch("sys.stderr", new=io.StringIO()):
            self.call_export("--scenario", "create", "--scenario", "repeat", "--dataset-item-id", "00000000-0000-4000-8000-000000000123")

    def test_catalog_tampering_is_rejected(self):
        shared = load_catalog()
        document = loads((ROOT / "src/poligon_intelligence/data/platform-integration.v1.json").read_text())
        document["versions"][1]["id"] = "00000000-0000-4000-8000-000000000123"
        with tempfile.TemporaryDirectory(dir=Path(__file__).parent) as tmp:
            path = Path(tmp) / "changed.json"; path.write_text(dumps(document), encoding="utf-8")
            with self.assertRaises(CatalogError): load_catalog(path)

    def test_provider_definition_and_schema_drift_are_rejected(self):
        from poligon_intelligence.capabilities import definition
        with patch("poligon_intelligence.platform_catalog.definition", side_effect=lambda kind: {**definition(kind), "unexpected": True}):
            with self.assertRaises(CatalogError): load_catalog()
        with patch("poligon_intelligence.platform_catalog.schema_hashes", return_value={"Scenario": "0" * 64}):
            with self.assertRaises(CatalogError): load_catalog()

    def test_integration_config_uses_published_ids_by_default(self):
        with patch.dict(os.environ, self.integration_env()):
            config = RpcConfig.from_environment("integration")
        shared = load_catalog()
        self.assertEqual(config.simulator_version_id, shared.version("simulator")["id"])
        self.assertEqual(config.evaluator_version_id, shared.version("evaluator")["id"])

    def test_old_or_wrong_configured_ids_are_rejected(self):
        env = self.integration_env(); env["INTELLIGENCE_SIMULATOR_VERSION_ID"] = "a0000000-0000-4000-8000-000000000002"
        with patch.dict(os.environ, env), self.assertRaises(ValueError): RpcConfig.from_environment("integration")

    def test_missing_catalog_is_not_replaced_by_demo_ids(self):
        env = self.integration_env(); env["INTELLIGENCE_CATALOG_PATH"] = str(ROOT / "output/no-such-catalog.json")
        with patch.dict(os.environ, env), self.assertRaises(CatalogError): RpcConfig.from_environment("integration")

    def test_standalone_profile_does_not_depend_on_the_catalog(self):
        with patch.dict(os.environ, {"INTELLIGENCE_TOKEN": "legacy"}), patch("poligon_intelligence.platform_catalog.load_catalog", side_effect=AssertionError("unexpected catalog read")):
            self.assertEqual(RpcConfig.from_environment("standalone").token, "legacy")

    def test_provider_export_preserves_exact_embedded_schema_bytes(self):
        probe = runpy.run_path(str(ROOT / "scripts/verify_go_clients.py"))
        commit = "dd89ab16af83b719a28d393bfcd46d75f4fa12c2"
        with tempfile.TemporaryDirectory(dir=Path(__file__).parent) as tmp, patch.dict(os.environ, {"GIT_CONFIG_COUNT": "0"}):
            target = Path(tmp)
            probe["export_component"](commit, "environment", target)
            original = subprocess.check_output(["git", "show", commit + ":environment/contracts/schemas/finalization.json"], cwd=ROOT)
            self.assertEqual((target / "environment/contracts/schemas/finalization.json").read_bytes(), original)


if __name__ == "__main__": unittest.main()
