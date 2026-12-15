"""Synthetic smoke contracts; no Docker, actual sockets, browser or package manager."""
from contextlib import redirect_stdout
import importlib.util
import io
import json
from pathlib import Path
import subprocess
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("infra_probes", Path(__file__).with_name("infra-probes.py"))
probes = importlib.util.module_from_spec(spec)
spec.loader.exec_module(probes)


def topology(role):
    net = {"id": "a" * 64, "name": "pixeldesk-ci-123-1-net", "label": "pixeldesk-ci-123-1",
           "internal": True, "driver": "bridge", "ipv6": False, "ipam": [{"Subnet": "172.25.0.0/24"}]}
    container = {"id": "b" * 64, "name": "/pixeldesk-ci-123-1-" + role, "label": "pixeldesk-ci-123-1",
                 "status": "running", "ports": {}, "networks": {net["name"]: {"NetworkID": net["id"],
                 "IPAddress": "172.25.0.3", "Gateway": "172.25.0.1"}}}
    return net, container


class ProbeContracts(unittest.TestCase):
    def test_http_checks_direct_loopback_and_localhost_with_synthetic_content(self):
        calls = []
        def get(url):
            calls.append(url)
            return probes.MARKER
        with patch.object(probes, "http_get", side_effect=get):
            probes.http_probe("172.25.0.3")
        self.assertEqual(calls, ["http://172.25.0.3:9000/", "http://127.0.0.1:9000/", "http://localhost:9000/"])
        with patch.object(probes, "http_get", return_value=b"unexpected"), self.assertRaises(ValueError):
            probes.http_probe("172.25.0.3")

    def test_smtp_requires_actual_synthetic_message_in_http_api(self):
        content = json.dumps({"items": [{"Content": {"Headers": {"Subject": [probes.MARKER.decode()]}}}]}).encode()
        with patch.object(probes.smtplib, "SMTP") as smtp, patch.object(probes, "http_get", return_value=content):
            probes.smtp_probe("172.25.0.3")
            smtp.assert_called_once_with("172.25.0.3", 1025, timeout=3)
            sent = smtp.return_value.__enter__.return_value.sendmail.call_args.args
            self.assertEqual(sent[0:2], ("synthetic@example.invalid", ["sink@example.invalid"]))
        with patch.object(probes.smtplib, "SMTP"), patch.object(probes, "http_get", return_value=b'{"items": []}'), self.assertRaises(ValueError):
            probes.smtp_probe("172.25.0.3")

    def test_every_service_is_audited_even_after_first_failure(self):
        calls = []
        def snapshot(identity, role):
            calls.append(role)
            if role == "db":
                raise probes.runtime.ContractError("synthetic_unavailable")
            return topology(role)
        with patch.object(probes.runtime, "snapshot", side_effect=snapshot), redirect_stdout(io.StringIO()), self.assertRaises(ValueError):
            probes.port_probe("pixeldesk-ci-123-1")
        self.assertEqual(calls, ["db", "redis", "mailhog", "app"])

    def test_network_and_port_checks_fail_closed(self):
        def snapshot(identity, role):
            return topology(role)
        with patch.object(probes.runtime, "snapshot", side_effect=snapshot), redirect_stdout(io.StringIO()):
            probes.port_probe("pixeldesk-ci-123-1")
        for role, modification in [("db", "port"), ("redis", "network"), ("app", "published")]:
            def invalid(identity, name):
                net, container = topology(name)
                if name == role:
                    if modification in {"port", "published"}:
                        port = "9000" if name == "app" else "5432"
                        container["ports"] = {port + "/tcp": [{"HostIp": "127.0.0.1", "HostPort": port}]}
                    else:
                        net["internal"] = False
                return net, container
            with self.subTest(role=role), patch.object(probes.runtime, "snapshot", side_effect=invalid), redirect_stdout(io.StringIO()), self.assertRaises(ValueError):
                probes.port_probe("pixeldesk-ci-123-1")

    def test_websocket_requires_valid_upgrade_and_exact_echo_without_network(self):
        key = probes.base64.b64encode(b"SYNTHETIC-KEY-16").decode()
        accept = probes.base64.b64encode(probes.hashlib.sha1((key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").encode()).digest())
        response = (b"HTTP/1.1 101 Switching Protocols\r\nSec-WebSocket-Accept: " + accept
                    + b"\r\n\r\n" + bytes([0x81, len(probes.MARKER)]) + probes.MARKER)
        class Connection:
            def __enter__(self): return self
            def __exit__(self, *args): pass
            def sendall(self, data): self.sent.append(data)
            def makefile(self, mode): return io.BytesIO(self.response)
        connection = Connection()
        connection.sent, connection.response = [], response
        with patch.object(probes.socket, "create_connection", return_value=connection) as connect:
            probes.websocket_probe()
            connect.assert_called_once_with(("127.0.0.1", 9000), timeout=3)
        self.assertEqual(len(connection.sent), 2)
        connection.response = b"HTTP/1.1 400 Bad Request\r\n\r\n"
        with patch.object(probes.socket, "create_connection", return_value=connection), self.assertRaises(ValueError):
            probes.websocket_probe()

    def test_cli_rejects_local_host_before_any_network_or_docker(self):
        with patch.object(probes.runtime, "hosted_identity", side_effect=SystemExit("guard rejected")), patch.object(probes.socket, "create_connection") as connect, patch.object(probes.runtime, "snapshot") as inspect, patch("sys.argv", ["infra-probes.py", "websocket"]), self.assertRaises(SystemExit):
            probes.main()
        connect.assert_not_called()
        inspect.assert_not_called()


class SmokeBashContracts(unittest.TestCase):
    def shell(self, body):
        return subprocess.run(["bash", "-c", 'source "$1"\n' + body, "synthetic", str(ROOT / ".github/scripts/infra-smoke.sh")],
                              cwd=ROOT, capture_output=True, text=True, timeout=10)

    def test_pgvector_requires_final_tcp_sql_and_exact_vector_result(self):
        for mode, expected in [("ready", None), ("socket_only", "sql_execution_failed"),
                               ("sql_error", "sql_execution_failed"), ("timeout", "sql_execution_failed"),
                               ("wrong", "sql_result_unexpected"), ("empty", "sql_result_unexpected"),
                               ("extra", "sql_result_unexpected")]:
            with self.subTest(mode=mode):
                result = self.shell('''
identity=pixeldesk-ci-123-1
mode=''' + mode + '''
timeout() {
  test "$1" = 10s || return 20
  shift
  if [[ "$mode" == timeout ]]; then return 124; fi
  "$@"
}
docker() {
  # A socket-only initialization server would accept the old psql invocation.
  if [[ "$*" != *' psql -X -w -h 127.0.0.1 -p 5432 '* ]]; then printf '0\n'; return 0; fi
  [[ "$*" == *' -e PGPASSWORD=synthetic-ci-only -e PGCONNECT_TIMEOUT=2 '* ]] || return 19
  [[ "$*" == *' -U libredesk -d libredesk -v ON_ERROR_STOP=1 -Atq -c '* ]] || return 21
  [[ "$*" == *'CREATE EXTENSION IF NOT EXISTS vector;'* ]] || return 22
  [[ "$*" == *"SELECT '[1,2,3]'::vector <-> '[1,2,3]'::vector;"* ]] || return 23
  case "$mode" in
    ready) printf '0\n' ;;
    socket_only|sql_error) printf 'SYNTHETIC_PRIVATE_SQL_ERROR\n' >&2; printf '0\n'; return 7 ;;
    wrong) printf '1\n' ;;
    empty) return 0 ;;
    extra) printf '0\nSYNTHETIC_PRIVATE_SQL_RESULT\n' ;;
  esac
}
smoke_check pgvector smoke_pgvector
printf 'Synthetic failures=%s\n' "$failures"
''')
                self.assertEqual(result.returncode, 0, result.stderr)
                if expected is None:
                    self.assertIn("name=pgvector result=passed", result.stdout)
                    self.assertIn("Synthetic failures=0", result.stdout)
                    self.assertNotIn("category=", result.stderr)
                else:
                    self.assertIn("name=pgvector result=failed", result.stdout)
                    self.assertIn("Synthetic failures=1", result.stdout)
                    self.assertIn(f"category={expected}", result.stderr)
                self.assertNotIn("SYNTHETIC_PRIVATE", result.stdout + result.stderr)

    def test_failure_is_counted_and_independent_checks_continue(self):
        result = self.shell('''
smoke_check synthetic-failure bash -c 'exit 9'
smoke_check synthetic-success true
test "$failures" -eq 1
''')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("name=synthetic-failure result=failed", result.stdout)
        self.assertIn("name=synthetic-success result=passed", result.stdout)

    def test_main_continues_after_failure_then_exits_nonzero_and_cleans(self):
        # Override all resource/network/build/browser commands. Never execute them.
        result = self.shell('''
export GITHUB_WORKSPACE="$PWD"
python3() { return 0; }
runtime_initialize() { runtime_image=alpine:3.24.4; runtime=/synthetic; }
runtime_pull_image() { return 7; }
runtime_create_network() { return 0; }
runtime_start_service() { return 0; }
start_endpoint() { return 0; }
wait_services() { return 0; }
smoke_pgvector() { return 0; }
smoke_start_peer() { return 0; }
smoke_http_ready() { return 0; }
smoke_isolation() { return 0; }
env() { return 0; }
timeout() { return 0; }
runtime_exit() { local status="$?"; printf 'SYNTHETIC_CLEANUP exit=%s\\n' "$status"; exit "$status"; }
smoke_main
''')
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn("name=electron result=passed", result.stdout)
        self.assertIn("Infrastructure summary: failed=4", result.stdout)
        self.assertIn("SYNTHETIC_CLEANUP exit=1", result.stdout)

    def test_guard_failure_prevents_all_resource_work(self):
        result = self.shell('''
python3() { return 17; }
runtime_initialize() { echo UNSAFE_RESOURCE_WORK; }
smoke_main
''')
        self.assertEqual(result.returncode, 17)
        self.assertNotIn("UNSAFE_RESOURCE_WORK", result.stdout)

    def test_unapproved_image_and_unknown_service_never_reach_docker(self):
        result = self.shell('''
runtime_image=alpine:3.24.4
docker() { echo UNSAFE_DOCKER; return 0; }
if runtime_pull_image unapproved.invalid/synthetic:latest; then exit 99; fi
if runtime_start_service unknown; then exit 99; fi
''')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("UNSAFE_DOCKER", result.stdout)

    def test_interrupted_network_creation_is_registered_for_owned_cleanup(self):
        result = self.shell('''
identity=pixeldesk-ci-123-1
network=pixeldesk-ci-123-1-net
runtime="$(mktemp -d)"
trap 'rm -rf -- "$runtime"' EXIT
docker() { return 7; }
if runtime_create_network; then exit 99; fi
test "$network_created" = true
''')
        self.assertEqual(result.returncode, 0, result.stderr)


if __name__ == "__main__":
    unittest.main()
