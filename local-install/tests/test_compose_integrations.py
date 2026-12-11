"""Static source contracts only: no Docker, .env loading or network access.

Run with Python >= 3.11 and PyYAML. These checks do not replace Compose's own
interpolation/merge validation or an isolated application startup test.
"""

import ipaddress
from pathlib import Path
import tomllib
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[2]
OVERLAY = ROOT / "docker-compose.integrations.yml"
PINS = {
    "LIBREDESK_AI_FEEDBACK__INTERNAL_HTTP_IP": "172.30.240.5",
    "LIBREDESK_AI_STYLE__INTERNAL_HTTP_IP": "172.30.240.5",
    "LIBREDESK_AI_PROVENANCE__INTERNAL_HTTP_IP": "172.30.240.5",
    "LIBREDESK_AI_LEARNING__ANONYMIZER_INTERNAL_HTTP_IP": "172.30.240.7",
}
FORM_DSN = "LIBREDESK_FORM_RECIPIENTS__DATABASE_DSN"


class UniqueKeyLoader(yaml.SafeLoader):
    def construct_mapping(self, node, deep=False):
        keys = set()
        for key_node, _ in node.value:
            key = self.construct_object(key_node, deep=deep)
            if key in keys:
                raise ValueError("Duplicate YAML mapping key; values withheld")
            keys.add(key)
        return super().construct_mapping(node, deep=deep)


def read_compose(path):
    return yaml.load(path.read_text(encoding="utf-8"), Loader=UniqueKeyLoader)


class OptionalIntegrationComposeContracts(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.base = read_compose(ROOT / "docker-compose.yml")
        cls.test = read_compose(ROOT / "docker-compose.test.yml")
        cls.overlay = read_compose(OVERLAY)
        cls.n8n = read_compose(ROOT / "local-install/n8n/docker-compose.yml")

    def test_base_and_test_do_not_inject_ai_pins(self):
        for config in (self.base, self.test):
            env = config["services"]["app"]["environment"]
            self.assertTrue(all(key not in env for key in PINS), "Base/test injects an AI pin")

    def test_core_start_does_not_wait_for_supplemental_services(self):
        # Full provisioning must not make an AI outage a Compose startup gate.
        dependencies = self.base["services"]["app"]["depends_on"]
        self.assertEqual(set(dependencies), {"db", "redis"})
        self.assertEqual(dependencies["db"]["condition"], "service_healthy")
        self.assertEqual(dependencies["redis"]["condition"], "service_started")

    def test_form_database_is_unset_passthrough_not_empty_interpolation(self):
        env = self.base["services"]["app"]["environment"]
        self.assertIn(FORM_DSN, env)
        self.assertIsNone(env[FORM_DSN], "Unset form DSN must not be interpolated to an empty string")

    def test_overlay_only_adds_the_four_legacy_pins(self):
        self.assertEqual(set(self.overlay), {"services"})
        self.assertEqual(set(self.overlay["services"]), {"app"})
        self.assertEqual(set(self.overlay["services"]["app"]), {"environment"})
        env = self.overlay["services"]["app"]["environment"]
        self.assertTrue(env == PINS, "Overlay changes the legacy pin contract")

    def test_overlay_is_explicit_and_does_not_add_credentials(self):
        self.assertNotIn(OVERLAY.name, {
            "compose.override.yaml", "compose.override.yml",
            "docker-compose.override.yml", "docker-compose.override.yaml",
        })
        self.assertNotIn("include", self.base)
        self.assertNotIn("extends", self.base["services"]["app"])
        env = self.overlay["services"]["app"]["environment"]
        self.assertTrue(all("IP" in key and ipaddress.ip_address(value).is_private
                            for key, value in env.items()))

    def test_existing_resource_identity_is_retained(self):
        self.assertNotIn("name", self.base, "Base must not force a new project identity")
        for service, container in {"app": "libredesk_app", "db": "libredesk_db", "redis": "libredesk_redis"}.items():
            self.assertEqual(self.base["services"][service]["container_name"], container)
        self.assertEqual(set(self.base["volumes"]), {"postgres-data", "redis-data"})
        self.assertEqual(self.base["services"]["app"]["networks"], ["libredesk", "integrations"])
        self.assertEqual(self.base["services"]["app"]["volumes"], [
            "./uploads:/libredesk/uploads:rw", "./config.toml:/libredesk/config.toml",
        ])
        network = self.base["networks"]["integrations"]
        self.assertEqual(network["name"], "libredesk_integrations")
        self.assertEqual(network["ipam"]["config"], [{
            "subnet": "172.30.240.0/24", "gateway": "172.30.240.1",
            "ip_range": "172.30.240.128/25",
        }])

    def test_pins_match_optional_n8n_bundle_outside_dynamic_pool(self):
        network = self.base["networks"]["integrations"]
        subnet = ipaddress.ip_network(network["ipam"]["config"][0]["subnet"])
        dynamic = ipaddress.ip_network(network["ipam"]["config"][0]["ip_range"])
        self.assertEqual(self.n8n["networks"]["integrations"]["name"], network["name"])
        self.assertTrue(self.n8n["networks"]["integrations"]["external"])
        for service, pin in [("n8n", "LIBREDESK_AI_FEEDBACK__INTERNAL_HTTP_IP"),
                             ("anonymizer", "LIBREDESK_AI_LEARNING__ANONYMIZER_INTERNAL_HTTP_IP")]:
            address = self.n8n["services"][service]["networks"]["integrations"]["ipv4_address"]
            self.assertEqual(address, PINS[pin])
            self.assertIn(ipaddress.ip_address(address), subnet)
            self.assertNotIn(ipaddress.ip_address(address), dynamic)

    def test_sample_optional_settings_are_completely_empty(self):
        with (ROOT / "config.sample.toml").open("rb") as handle:
            config = tomllib.load(handle)
        for prefix in ("ai_feedback", "ai_style", "ai_provenance"):
            self.assertTrue(all(config[prefix][field] == "" for field in (
                "endpoint", "token", "internal_http_endpoint", "internal_http_ip",
            )), "Sample contains an enabled/partial integration")
        self.assertFalse(config["ai_learning"]["database_dsn"], "Sample enables Learning DB")
        self.assertFalse(config["ai_learning"]["case_publisher_enabled"])
        self.assertFalse(config["form_recipients"]["database_dsn"], "Sample enables form DB")


if __name__ == "__main__":
    unittest.main()
