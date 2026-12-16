"""Deterministic runtime contracts: no Docker daemon, socket binding or real services."""
import asyncio
from contextlib import redirect_stdout
import importlib.util
import io
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("runtime_ci", Path(__file__).with_name("runtime-ci.py"))
runtime = importlib.util.module_from_spec(spec)
spec.loader.exec_module(runtime)
IDENTITY = "pixeldesk-ci-123-1"


def topology(role="mailhog"):
    net = {"id": "a" * 64, "name": IDENTITY + "-net", "label": IDENTITY,
           "internal": True, "driver": "bridge", "ipv6": False,
           "ipam": [{"Subnet": "172.25.0.0/24"}]}
    container = {"id": "b" * 64, "name": "/" + IDENTITY + "-" + role,
                 "label": IDENTITY, "status": "running", "exit_code": 0,
                 "networks": {IDENTITY + "-net": {"NetworkID": net["id"],
                                                  "IPAddress": "172.25.0.3", "Gateway": "172.25.0.1"}},
                 "ports": {str(runtime.PORTS.get(role, 9000)) + "/tcp": None}}
    return net, container


class RuntimeContracts(unittest.TestCase):
    def test_missing_publication_selects_only_fixed_relay_targets(self):
        for role, port in runtime.PORTS.items():
            net, container = topology(role)
            for ports in (None, {}, {str(port) + "/tcp": None}, {str(port) + "/tcp": []}):
                with self.subTest(role=role, ports=ports):
                    container["ports"] = ports
                    self.assertEqual(runtime.endpoint(IDENTITY, role, net, container), ("relay", "172.25.0.3"))

    def test_actual_loopback_publication_does_not_need_relay(self):
        for role, port in runtime.PORTS.items():
            net, container = topology(role)
            container["ports"] = {str(port) + "/tcp": [{"HostIp": "127.0.0.1", "HostPort": str(port)}]}
            self.assertEqual(runtime.endpoint(IDENTITY, role, net, container)[0], "published")

    def test_invalid_network_ownership_and_extra_network_are_rejected(self):
        changes = [
            ("net", "label", "SYNTHETIC_OTHER_OWNER"), ("net", "internal", False),
            ("net", "driver", "host"), ("net", "ipv6", True),
            ("net", "name", "unrelated"), ("net", "id", "c" * 64),
            ("container", "label", "SYNTHETIC_OTHER_OWNER"),
            ("container", "name", "/unrelated"), ("container", "status", "exited"),
            ("container", "networks", {IDENTITY + "-net": {}, "bridge": {}}),
        ]
        for scope, key, value in changes:
            with self.subTest(scope=scope, key=key):
                net, container = topology()
                (net if scope == "net" else container)[key] = value
                with self.assertRaises(runtime.ContractError):
                    runtime.endpoint(IDENTITY, "mailhog", net, container)

    def test_invalid_target_addresses_and_subnets_are_rejected(self):
        for address in ["127.0.0.1", "::1", "example.test", "8.8.8.8", "169.254.1.1",
                        "172.25.0.0", "172.25.0.255", "172.25.0.1", "172.26.0.3"]:
            with self.subTest(address=address):
                net, container = topology()
                container["networks"][IDENTITY + "-net"]["IPAddress"] = address
                with self.assertRaises(runtime.ContractError):
                    runtime.endpoint(IDENTITY, "mailhog", net, container)
        net, container = topology()
        net["ipam"] = [{"Subnet": "0.0.0.0/0"}]
        with self.assertRaises(runtime.ContractError):
            runtime.endpoint(IDENTITY, "mailhog", net, container)

    def test_nonallowlisted_ports_and_public_bindings_are_rejected(self):
        for role in ["db", "redis", "smtp", "SYNTHETIC_EXTERNAL"]:
            with self.subTest(role=role), self.assertRaises(runtime.ContractError):
                runtime.endpoint(IDENTITY, role, *topology())
        for ports in [
            {"8025/tcp": [{"HostIp": "0.0.0.0", "HostPort": "8025"}]},
            {"8025/tcp": [{"HostIp": "::1", "HostPort": "8025"}]},
            {"8025/tcp": [{"HostIp": "127.0.0.1", "HostPort": "80"}]},
            {"5432/tcp": [{"HostIp": "127.0.0.1", "HostPort": "5432"}]},
        ]:
            net, container = topology()
            container["ports"] = ports
            with self.subTest(ports=ports), self.assertRaises(runtime.ContractError):
                runtime.endpoint(IDENTITY, "mailhog", net, container)

    def test_scoped_inspection_never_requests_env_or_full_inspect(self):
        calls = []
        net, container = topology()
        def run(args, **kwargs):
            calls.append((args, kwargs))
            return SimpleNamespace(stdout=json.dumps(net if args[1] == "network" else container), stderr="")
        self.assertEqual(runtime.snapshot(IDENTITY, "mailhog", run), (net, container))
        self.assertEqual(len(calls), 2)
        for args, kwargs in calls:
            self.assertIn("--format", args)
            self.assertNotIn(".Config.Env", " ".join(args))
            self.assertTrue(kwargs["check"])
            self.assertEqual(kwargs["timeout"], 10)

    def test_diagnostics_continue_after_a_failed_service_without_raw_logs(self):
        def snapshots(identity, role, run):
            if role == "db":
                raise runtime.ContractError("scoped_docker_command_failed")
            return topology(role)
        def commands(args, run):
            return "29.6.2 29.6.2" if args[1] == "version" else "Ready to accept connections SYNTHETIC_PRIVATE_MARKER"
        output = io.StringIO()
        with patch.object(runtime, "snapshot", side_effect=snapshots), patch.object(runtime, "command", side_effect=commands), redirect_stdout(output):
            runtime.report(IDENTITY)
        text = output.getvalue()
        self.assertIn("role=db result=scoped_docker_command_failed", text)
        self.assertIn("role=redis status=running", text)
        self.assertIn("role=app status=running", text)
        self.assertIn("category=redis_ready", text)
        self.assertNotIn("SYNTHETIC_PRIVATE_MARKER", text)

    def test_logs_emit_fixed_categories_only(self):
        marker = "SYNTHETIC_PRIVATE_REQUEST_URL_TOKEN_PROMPT"
        self.assertEqual(runtime.safe_events("db", "password authentication failed " + marker), ["postgres_authentication_failed"])
        self.assertEqual(runtime.safe_events("app", marker), [])
        self.assertEqual(runtime.safe_events("app", "x" * 65536 + "Server started at " + marker), [])

    def test_cleanup_removes_only_matching_container_id(self):
        _, container = topology("db")
        calls = []
        def run(args, **kwargs):
            calls.append(args)
            return SimpleNamespace(stdout=json.dumps(container) if args[1] == "inspect" else "", stderr="")
        runtime.remove_owned(IDENTITY, "db", run)
        self.assertEqual(calls[-1], ["docker", "rm", "-f", "--volumes", "b" * 64])
        calls.clear()
        container["label"] = "SYNTHETIC_OTHER_OWNER"
        with self.assertRaises(runtime.ContractError):
            runtime.remove_owned(IDENTITY, "db", run)
        self.assertFalse(any(args[1] == "rm" for args in calls))

    def test_cleanup_network_checks_label_and_removes_by_id(self):
        net, _ = topology()
        calls = []
        def run(args, **kwargs):
            calls.append(args)
            return SimpleNamespace(stdout=json.dumps(net) if "inspect" in args else "", stderr="")
        runtime.remove_network(IDENTITY, run)
        self.assertEqual(calls[-1], ["docker", "network", "rm", "a" * 64])
        net["label"] = "SYNTHETIC_OTHER_OWNER"
        calls.clear()
        with self.assertRaises(runtime.ContractError):
            runtime.remove_network(IDENTITY, run)
        self.assertFalse(any("rm" in args for args in calls))

    def test_missing_container_is_safe_but_daemon_failure_is_not_ignored(self):
        def missing(args, **kwargs):
            raise subprocess.CalledProcessError(1, args, stderr="Error: No such object: synthetic")
        runtime.remove_owned(IDENTITY, "app", missing)
        def unavailable(args, **kwargs):
            raise subprocess.CalledProcessError(1, args, stderr="SYNTHETIC_DAEMON_FAILURE")
        with self.assertRaises(runtime.ContractError):
            runtime.remove_owned(IDENTITY, "app", unavailable)

    def test_localhost_is_loopback_with_ipv4_available(self):
        def resolver(addresses):
            return lambda *a, **k: [(None, None, None, None, (v, 0)) for v in addresses]
        with redirect_stdout(io.StringIO()):
            runtime.localhost_checked(resolver(["127.0.0.1", "::1"]))
        for addresses in [["::1"], ["127.0.0.1", "192.0.2.1"]]:
            with self.subTest(addresses=addresses), self.assertRaises(runtime.ContractError):
                runtime.localhost_checked(resolver(addresses))

    def test_cli_rejects_local_execution_before_docker_or_sockets(self):
        env = {k: v for k, v in os.environ.items() if not k.startswith(("GITHUB_", "RUNNER_"))}
        result = subprocess.run(["python3", str(Path(runtime.__file__)), "guard"], env=env,
                                capture_output=True, text=True, timeout=5)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("temporary GitHub-hosted", result.stderr)


class RelayContracts(unittest.IsolatedAsyncioTestCase):
    async def test_shutdown_cancels_active_streams_and_closes_both_sides(self):
        handlers, streams = [], []
        class Loop:
            def add_signal_handler(self, sig, callback):
                handlers.append(callback)
        class Reader:
            async def read(self, size):
                await asyncio.Event().wait()
        class Writer:
            closed = False
            def close(self):
                self.closed = True
            async def wait_closed(self):
                pass
        async def open_connection(*args, **kwargs):
            writer = Writer()
            streams.append(writer)
            return Reader(), writer
        async def start(callback, *args, **kwargs):
            class Server:
                async def __aenter__(self):
                    writer = Writer()
                    streams.append(writer)
                    self.connection = asyncio.create_task(callback(Reader(), writer))
                    for _ in range(10):
                        await asyncio.sleep(0)
                    handlers[0]()
                async def __aexit__(self, *args):
                    pass
            return Server()
        with patch.object(runtime, "snapshot", return_value=topology()), patch.object(runtime.asyncio, "get_running_loop", return_value=Loop()), patch.object(runtime.asyncio, "start_server", side_effect=start), patch.object(runtime.asyncio, "open_connection", side_effect=open_connection), redirect_stdout(io.StringIO()):
            await runtime.serve(IDENTITY, "mailhog")
        self.assertEqual(len(streams), 2)
        self.assertTrue(all(stream.closed for stream in streams))

    async def test_raw_tcp_pump_preserves_http_upgrade_and_websocket_bytes(self):
        payload = [b"HTTP/1.1 101 Switching Protocols\r\n\r\n", b"\x81\x02ok", b""]
        class Reader:
            async def read(self, size):
                self.assert_size = size
                return payload.pop(0)
        class Writer:
            def __init__(self):
                self.data = b""
                self.eof = False
            def write(self, data):
                self.data += data
            async def drain(self):
                pass
            def write_eof(self):
                self.eof = True
        reader, writer = Reader(), Writer()
        await runtime.pump(reader, writer)
        self.assertEqual(writer.data, b"HTTP/1.1 101 Switching Protocols\r\n\r\n\x81\x02ok")
        self.assertEqual(reader.assert_size, 65536)
        self.assertTrue(writer.eof)

    async def test_stream_timeout_ends_without_retry(self):
        class Reader:
            calls = 0
            async def read(self, size):
                self.calls += 1
                raise asyncio.TimeoutError()
        reader = Reader()
        with self.assertRaises(asyncio.TimeoutError):
            await runtime.pump(reader, None)
        self.assertEqual(reader.calls, 1)

    async def test_server_binds_only_fixed_loopback_port_and_stops_without_network(self):
        handlers = []
        class Loop:
            def add_signal_handler(self, sig, callback):
                handlers.append(callback)
        class Server:
            async def __aenter__(self):
                handlers[0]()
            async def __aexit__(self, *args):
                pass
        async def start(callback, host, port, **kwargs):
            self.assertEqual((host, port), ("127.0.0.1", 8025))
            self.assertEqual(kwargs, {"family": socket.AF_INET, "limit": 65536, "backlog": 64})
            return Server()
        with patch.object(runtime, "snapshot", return_value=topology()), patch.object(runtime.asyncio, "get_running_loop", return_value=Loop()), patch.object(runtime.asyncio, "start_server", side_effect=start), redirect_stdout(io.StringIO()):
            await runtime.serve(IDENTITY, "mailhog")


class BashContracts(unittest.TestCase):
    def shell(self, body):
        script = str(ROOT / ".github/scripts/cypress-runtime.sh")
        return subprocess.run(["bash", "-c", 'source "$1"\n' + body, "synthetic", script],
                              capture_output=True, text=True, timeout=10)

    def test_wait_requires_final_tcp_and_authenticated_sql_after_socket_startup(self):
        result = self.shell('''
identity=pixeldesk-ci-123-1
mail_ip=172.25.0.3
tcp_checks=0
trace="$(mktemp)"
trap 'rm -f -- "$trace"' EXIT
timeout() { shift; "$@"; }
sleep() { :; }
docker() {
  if [[ "$*" == *pg_isready* ]]; then
    # A hostless probe would succeed immediately on the temporary socket server.
    if [[ "$*" != *' -h 127.0.0.1 -p 5432 '* ]]; then return 0; fi
    tcp_checks=$((tcp_checks + 1))
    (( tcp_checks >= 2 ))
  elif [[ "$*" == *psql* ]]; then
    [[ "$*" == *' -e PGPASSWORD=synthetic-ci-only -e PGCONNECT_TIMEOUT=2 '* ]] || return 19
    [[ "$*" == *' psql -X -w -h 127.0.0.1 -p 5432 -U libredesk -d libredesk -v ON_ERROR_STOP=1 -Atq -c SELECT 1;' ]] || return 20
    printf 'sql\n' >> "$trace"
    if (( tcp_checks == 2 )); then return 7; fi
    printf '1\n'
  elif [[ "$*" == *redis-cli* ]]; then printf 'PONG\n';
  else printf 'true\n'; fi
}
curl() { return 0; }
wait_services
test "$tcp_checks" -eq 3
test "$(wc -l < "$trace")" -eq 2
''')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("service=postgres result=unavailable", result.stdout)
        self.assertIn("service=postgres result=ready", result.stdout)

    def test_socket_only_startup_never_finishes_bounded_wait(self):
        result = self.shell('''
identity=pixeldesk-ci-123-1
mail_ip=172.25.0.3
tcp_checks=0
timeout() { shift; "$@"; }
sleep() { :; }
docker() {
  if [[ "$*" == *pg_isready* ]]; then
    if [[ "$*" != *' -h 127.0.0.1 -p 5432 '* ]]; then return 0; fi
    tcp_checks=$((tcp_checks + 1))
    return 1
  elif [[ "$*" == *psql* ]]; then return 0;
  elif [[ "$*" == *redis-cli* ]]; then printf 'PONG\n';
  else printf 'true\n'; fi
}
curl() { return 0; }
if wait_services; then exit 99; fi
test "$tcp_checks" -eq 30
report_health
''')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("service=postgres result=unavailable", result.stdout)
        self.assertNotIn("service=postgres result=ready", result.stdout)
        self.assertIn("service=redis result=ready", result.stdout)

    def test_sql_failure_and_unexpected_results_are_safe_and_independent(self):
        for mode, expected in [("error", "sql_execution_failed"), ("timeout", "sql_execution_failed"),
                               ("wrong", "sql_result_unexpected"), ("empty", "sql_result_unexpected"),
                               ("extra", "sql_result_unexpected"), ("ready", "ready")]:
            with self.subTest(mode=mode):
                result = self.shell('''
identity=pixeldesk-ci-123-1
mail_ip=172.25.0.3
mode=''' + mode + '''
timeout() {
  test "$1" = 3s || return 20
  shift
  if [[ "$mode" == timeout && "$*" == *psql* ]]; then return 124; fi
  "$@"
}
docker() {
  if [[ "$*" == *pg_isready* ]]; then return 0;
  elif [[ "$*" == *psql* ]]; then
    case "$mode" in
      error) printf 'SYNTHETIC_PRIVATE_ERROR\n' >&2; return 7 ;;
      wrong) printf 'SYNTHETIC_PRIVATE_SQL_RESULT\n' ;;
      empty) return 0 ;;
      extra) printf '1\nSYNTHETIC_PRIVATE_SQL_RESULT\n' ;;
      ready) printf '1\n' ;;
    esac
  elif [[ "$*" == *redis-cli* ]]; then printf 'PONG\n';
  else printf 'true\n'; fi
}
curl() { return 0; }
probe_services
report_health
''')
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn(f"service=postgres result={expected}", result.stdout)
                for service in ["redis", "mailhog-process", "mailhog-direct", "mailhog-loopback"]:
                    self.assertIn(f"service={service} result=ready", result.stdout)
                self.assertNotIn("SYNTHETIC_PRIVATE", result.stdout + result.stderr)

    def test_service_failures_do_not_short_circuit_other_probes(self):
        for failing in ["postgres", "redis", "mailhog-process", "mailhog-direct", "mailhog-loopback"]:
            result = self.shell('''
identity=pixeldesk-ci-123-1
mail_ip=172.25.0.3
timeout() { shift; "$@"; }
docker() {
  if [[ "$*" == *pg_isready* ]]; then [[ "$failing" != postgres ]];
  elif [[ "$*" == *psql* ]]; then printf '1\n';
  elif [[ "$*" == *redis-cli* ]]; then [[ "$failing" != redis ]] && printf 'PONG\n';
  else [[ "$failing" != mailhog-process ]] && printf 'true\n'; fi
}
curl() {
  if [[ "$*" == *172.25.0.3* ]]; then [[ "$failing" != mailhog-direct ]];
  else [[ "$failing" != mailhog-loopback ]]; fi
}
failing=''' + failing + '''
probe_services
report_health
''')
            self.assertEqual(result.returncode, 0, result.stderr)
            for service in ["postgres", "redis", "mailhog-process", "mailhog-direct", "mailhog-loopback"]:
                self.assertIn(f"service={service} result=" + ("unavailable" if service == failing else "ready"), result.stdout)

    def test_bounded_readiness_failure_is_reported(self):
        result = self.shell('''
probe_services() { health[postgres]=unavailable; health[redis]=ready; health[mailhog-process]=ready; health[mailhog-direct]=ready; health[mailhog-loopback]=ready; }
sleep() { :; }
if wait_services; then exit 99; else report_health; fi
''')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("service=postgres result=unavailable", result.stdout)
        self.assertIn("service=redis result=ready", result.stdout)

    def test_original_exit_survives_failed_diagnosis_and_cleanup(self):
        for original, expected in [(23, 23), (0, 1), (130, 130), (143, 143)]:
            with tempfile.TemporaryDirectory() as directory:
                target = Path(directory) / "owned-runtime"
                target.mkdir()
                result = self.shell('''
identity=pixeldesk-ci-123-1
runtime=''' + str(target) + '''
created=(db)
network_created=true
probe_services() { printf 'Synthetic probes attempted\n'; }
python3() { return 7; }
trap runtime_exit EXIT
phase=synthetic-failure
exit ''' + str(original))
                self.assertEqual(result.returncode, expected, result.stderr)
                self.assertFalse(target.exists())
                self.assertIn("Runtime phase: cleanup", result.stdout)
                self.assertIn(f"Runtime finished: exit={expected}", result.stdout)

    def test_err_trap_contains_phase_line_status_without_command(self):
        result = self.shell('''
trap 'runtime_error "$?" "$LINENO"' ERR
trap runtime_exit EXIT
runtime_phase synthetic-phase
bash -c 'exit 29'
''')
        self.assertEqual(result.returncode, 29)
        self.assertRegex(result.stderr, r"phase=synthetic-phase line=[0-9]+ exit=29")
        self.assertNotIn("bash -c", result.stderr)

    def test_relay_cleanup_does_not_signal_nonchildren(self):
        result = self.shell('''
relay_pids=(424242)
relay_is_child() { return 1; }
kill() { printf 'UNSAFE_SIGNAL\n'; }
wait() { :; }
stop_relays
''')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("UNSAFE_SIGNAL", result.stdout)

    def test_relay_cleanup_reaps_its_own_synthetic_child(self):
        result = self.shell('''
sleep 0.3 &
relay_pids=("$!")
relay_is_child "${relay_pids[0]}"
stop_relays
test -z "$(jobs -pr)"
''')
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_complete_harness_control_flow_with_only_fake_services(self):
        with tempfile.TemporaryDirectory() as directory:
            target = Path(directory)
            (target / "libredesk").write_text("SYNTHETIC_NOT_EXECUTED")
            (target / "libredesk").chmod(0o700)
            (target / "Dockerfile").write_text("FROM alpine:3.24.4\n")
            (target / "config.sample.toml").write_text("[form_recipients]\ntechnical_senders = []\n")
            result = self.shell('''
cd ''' + directory + '''
export GITHUB_ACTIONS=true RUNNER_ENVIRONMENT=github-hosted RUNNER_OS=Linux RUNNER_ARCH=X64
export GITHUB_WORKSPACE="$PWD" RUNNER_TEMP="$PWD" GITHUB_RUN_ID=123 GITHUB_RUN_ATTEMPT=1 GITHUB_RUN_NUMBER=7
export CYPRESS_BASE_URL=http://localhost:9000 CYPRESS_MAILHOG_URL=http://localhost:8025
export CYPRESS_SMTP_HOST=mailhog CYPRESS_SMTP_PORT=1025
export CYPRESS_SYSTEM_PASSWORD=SYNTHETIC_TEST_ONLY_PASSWORD
export LIBREDESK_SYSTEM_USER_PASSWORD="$CYPRESS_SYSTEM_PASSWORD"
timeout() { shift; "$@"; }
docker() {
  if [[ "$1" == run && "$*" == *' --workdir /work '* ]]; then
    grep -Fxq 'technical_senders = ["form-sender@example.org"]' "$runtime/config.toml" || return 37
  fi
  if [[ "$*" == *--version* ]]; then printf 'v0.0.0-ci.7 (#abcdef synthetic)\n';
  elif [[ "$*" == *redis-cli* ]]; then printf 'PONG\n';
  elif [[ "$*" == *psql* ]]; then printf '1\n';
  elif [[ "$*" == *inspect* ]]; then printf 'true\n'; fi
}
python3() { if [[ "$2" == endpoint ]]; then printf 'published 172.25.0.3\n'; fi; return 0; }
git() { printf 'abcdef\n'; }
curl() { return 0; }
node() { printf 'Synthetic Cypress invoked\n'; }
runtime_main
''')
            self.assertEqual(result.returncode, 0, result.stderr)
            phases = [line.removeprefix("Runtime phase: ") for line in result.stdout.splitlines() if line.startswith("Runtime phase: ")]
            self.assertEqual(phases, ["hosted-runner-contract", "image-pulls", "network-create", "postgres-start",
                                     "redis-start", "mailhog-start", "ports-mailhog", "service-healthchecks", "runtime-inputs",
                                     "binary-version", "fresh-install", "idempotent-install", "upgrade", "pixeldesk-server-start",
                                     "ports-app", "app-network-isolation", "http-readiness", "cypress-e2e", "cleanup"])
            self.assertIn("Synthetic Cypress invoked", result.stdout)
            self.assertFalse(list(target.glob("pixeldesk-runtime.*")))


if __name__ == "__main__":
    unittest.main()
