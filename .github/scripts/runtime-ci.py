#!/usr/bin/env python3
"""Hosted CI only: scoped Docker diagnostics and two fixed loopback TCP relays."""
import argparse
import asyncio
from contextlib import suppress
import importlib.util
import ipaddress
import json
import os
from pathlib import Path
import re
import signal
import socket
import subprocess

PORTS = {"mailhog": 8025, "app": 9000}
ROLES = ("db", "redis", "mailhog", "metadata", "lifecycle-1", "lifecycle-2", "lifecycle-3", "app")
COMMON_EVENTS = {"connect: connection refused": "internal_connection_refused",
                 "no route to host": "internal_route_unavailable", "no such host": "service_dns_failed",
                 "password authentication failed": "database_authentication_failed",
                 "SQLSTATE 42501": "database_permission_denied", "SQLSTATE 42P01": "database_schema_missing",
                 "SQLSTATE 42703": "database_column_missing", "SQLSTATE 28P01": "database_authentication_failed",
                 "exec format error": "binary_format_incompatible", "unknown flag:": "invalid_cli_argument"}
NETWORK_FORMAT = ('{"id":{{json .Id}},"name":{{json .Name}},'
                  '"label":{{json (index .Labels "pixeldesk.ci")}},'
                  '"internal":{{json .Internal}},"driver":{{json .Driver}},'
                  '"ipv6":{{json .EnableIPv6}},"ipam":{{json .IPAM.Config}}}')
CONTAINER_FORMAT = ('{"id":{{json .Id}},"name":{{json .Name}},'
                    '"label":{{json (index .Config.Labels "pixeldesk.ci")}},'
                    '"status":{{json .State.Status}},"exit_code":{{json .State.ExitCode}},'
                    '"networks":{{json .NetworkSettings.Networks}},'
                    '"ports":{{json .NetworkSettings.Ports}}}')
EVENTS = {
    "db": {"database system is ready to accept connections": "postgres_ready",
           "password authentication failed": "postgres_authentication_failed",
           "database system is shut down": "postgres_stopped"},
    "redis": {"Ready to accept connections": "redis_ready"},
    "mailhog": {"Serving under http://": "mailhog_http_started",
                "[SMTP] Binding to address:": "mailhog_smtp_started"},
    "app": {"Server started at": "app_listening",
            "encryption_key must be exactly 32": "invalid_encryption_configuration",
            "error connecting to DB": "database_connection_failed"},
    "lifecycle": {"installation failed:": "installation_failed",
                  "upgrade failed:": "upgrade_failed",
                  "invalid initial system password": "invalid_system_password",
                  "encryption_key must be exactly 32": "invalid_encryption_configuration"},
}


class ContractError(Exception):
    """Fixed technical category only; never includes external command output."""


def command(args, run=subprocess.run, missing_ok=False):
    try:
        result = run(args, check=True, capture_output=True, text=True, timeout=10)
    except subprocess.CalledProcessError as error:
        if missing_ok and any(marker in (error.stderr or "") for marker in ("No such object:", "No such container:", "No such network:")):
            return None
        raise ContractError("scoped_docker_command_failed") from None
    except (OSError, subprocess.SubprocessError):
        raise ContractError("scoped_docker_command_failed") from None
    return result.stdout + getattr(result, "stderr", "") if args[:2] == ["docker", "logs"] else result.stdout


def identity_checked(identity):
    if not re.fullmatch(r"pixeldesk-ci-[1-9][0-9]*-[1-9][0-9]*", identity):
        raise ContractError("invalid_resource_identity")
    return identity


def snapshot(identity, role, run=subprocess.run):
    identity_checked(identity)
    if role not in ROLES:
        raise ContractError("invalid_container_role")
    try:
        net = json.loads(command(["docker", "network", "inspect", "--format", NETWORK_FORMAT,
                                  identity + "-net"], run))
        container = json.loads(command(["docker", "inspect", "--format", CONTAINER_FORMAT,
                                       identity + "-" + role], run))
    except (ValueError, TypeError):
        raise ContractError("invalid_scoped_metadata") from None
    if not isinstance(net, dict) or not isinstance(container, dict):
        raise ContractError("invalid_scoped_metadata")
    return net, container


def owned(identity, role, container):
    return (container.get("name") == "/" + identity + "-" + role
            and container.get("label") == identity
            and re.fullmatch(r"[a-f0-9]{64}", container.get("id", "")) is not None)


def network_owned(identity, net):
    return (net.get("name") == identity + "-net" and net.get("label") == identity
            and re.fullmatch(r"[a-f0-9]{64}", net.get("id", "")) is not None)


def service_address(identity, role, net, container):
    identity_checked(identity)
    if role not in ROLES or not owned(identity, role, container):
        raise ContractError("unowned_relay_target")
    if not network_owned(identity, net) or net.get("internal") is not True or net.get("driver") != "bridge" or net.get("ipv6") is not False:
        raise ContractError("unsafe_runtime_network")
    links = container.get("networks") or {}
    if set(links) != {identity + "-net"} or container.get("status") != "running":
        raise ContractError("container_not_exclusively_running_on_ci_network")
    link = links[identity + "-net"]
    if link.get("NetworkID") != net["id"]:
        raise ContractError("network_identity_mismatch")
    try:
        address = ipaddress.IPv4Address(link["IPAddress"])
        subnets = [ipaddress.ip_network(v["Subnet"], strict=True) for v in net["ipam"]]
        private = [ipaddress.ip_network(v) for v in ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16")]
        valid = any(n.version == 4 and any(n.subnet_of(p) for p in private)
                    and address in n and address not in (n.network_address, n.broadcast_address)
                    and str(address) != link.get("Gateway") for n in subnets)
    except (ValueError, KeyError, TypeError):
        raise ContractError("invalid_private_container_address") from None
    if not valid or address.is_loopback or address.is_link_local:
        raise ContractError("invalid_private_container_address")
    return str(address)


def endpoint(identity, role, net, container):
    if role not in PORTS:
        raise ContractError("unowned_relay_target")
    address = service_address(identity, role, net, container)
    port = PORTS[role]
    bindings = container.get("ports") or {}
    published = False
    for key, entries in bindings.items():
        if not entries:
            continue
        if key != str(port) + "/tcp" or len(entries) != 1 or entries[0] != {"HostIp": "127.0.0.1", "HostPort": str(port)}:
            raise ContractError("unexpected_published_port")
        published = True
    return ("published" if published else "relay"), str(address)


def safe_events(role, text):
    # Emit fixed categories, never matching lines or captured strings.
    return sorted({event for marker, event in (COMMON_EVENTS | EVENTS.get(role, {})).items() if marker in text[:65536]})


def report(identity, run=subprocess.run):
    identity_checked(identity)
    network_reported = False
    try:
        versions = command(["docker", "version", "--format", "{{.Client.Version}} {{.Server.Version}}"], run).split()
        if len(versions) == 2 and all(re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+(?:[-+][A-Za-z0-9.-]{1,32})?", v) for v in versions):
            print("Runtime Docker versions: client=" + versions[0] + " server=" + versions[1], flush=True)
        else:
            print("Runtime Docker versions: unavailable", flush=True)
    except ContractError:
        print("Runtime Docker versions: unavailable", flush=True)
    for role in ROLES:
        try:
            net, container = snapshot(identity, role, run)
            if not network_reported:
                network_reported = True
                print("Runtime network: owned=" + str(network_owned(identity, net)).lower()
                      + " internal=" + str(net.get("internal") is True).lower()
                      + " bridge=" + str(net.get("driver") == "bridge").lower()
                      + " ipv6=" + str(net.get("ipv6") is True).lower(), flush=True)
            if not owned(identity, role, container):
                raise ContractError("resource_identity_refused")
            status = container.get("status")
            if status not in {"created", "running", "paused", "restarting", "removing", "exited", "dead"}:
                status = "unknown"
            exit_code = container.get("exit_code")
            if not isinstance(exit_code, int) or not 0 <= exit_code <= 255:
                exit_code = "unknown"
            links = set(container.get("networks") or {})
            scope = "ci_only" if links == {identity + "-net"} else "unexpected_or_missing"
            print(f"Runtime container: role={role} status={status} exit={exit_code} network={scope}", flush=True)
            if role in PORTS:
                try:
                    mode, _ = endpoint(identity, role, net, container)
                    print(f"Runtime ports: role={role} actual={mode} port={PORTS[role]}", flush=True)
                except ContractError as error:
                    print(f"Runtime ports: role={role} result={error}", flush=True)
            else:
                published = any((container.get("ports") or {}).values())
                print(f"Runtime ports: role={role} actual=" + ("unexpected_publication" if published else "none"), flush=True)
            logs = command(["docker", "logs", "--tail", "30", "--since", "5m", container["id"]], run)
            category = "lifecycle" if role.startswith("lifecycle-") else role
            for event in safe_events(category, logs):
                print(f"Runtime service event: role={role} category={event}", flush=True)
        except ContractError as error:
            print(f"Runtime diagnostic: role={role} result={error}", flush=True)


def remove_owned(identity, role, run=subprocess.run):
    identity_checked(identity)
    if role not in ROLES:
        raise ContractError("invalid_container_role")
    text = command(["docker", "inspect", "--format", CONTAINER_FORMAT,
                    identity + "-" + role], run, missing_ok=True)
    if text is None:
        return
    container = json.loads(text)
    if not owned(identity, role, container):
        raise ContractError("cleanup_identity_refused")
    command(["docker", "rm", "-f", "--volumes", container["id"]], run)


def remove_network(identity, run=subprocess.run):
    identity_checked(identity)
    text = command(["docker", "network", "inspect", "--format", NETWORK_FORMAT,
                    identity + "-net"], run, missing_ok=True)
    if text is None:
        return
    net = json.loads(text)
    if not network_owned(identity, net):
        raise ContractError("cleanup_network_identity_refused")
    command(["docker", "network", "rm", net["id"]], run)


def localhost_checked(resolve=socket.getaddrinfo):
    addresses = {entry[4][0] for entry in resolve("localhost", None, type=socket.SOCK_STREAM)}
    if "127.0.0.1" not in addresses or not addresses <= {"127.0.0.1", "::1"}:
        raise ContractError("unexpected_localhost_resolution")
    print("Runtime localhost: IPv4 loopback available; IPv6=" + str("::1" in addresses).lower(), flush=True)


async def pump(reader, writer):
    while True:
        data = await asyncio.wait_for(reader.read(65536), timeout=300)
        if not data:
            with suppress(OSError, RuntimeError):
                writer.write_eof()
            return
        writer.write(data)
        await asyncio.wait_for(writer.drain(), timeout=10)


async def serve(identity, role):
    net, container = snapshot(identity, role)
    mode, address = endpoint(identity, role, net, container)
    if mode != "relay":
        raise ContractError("relay_refused_for_published_port")
    active = set()
    stopped = asyncio.Event()
    loop = asyncio.get_running_loop()
    for sig in (signal.SIGINT, signal.SIGTERM):
        loop.add_signal_handler(sig, stopped.set)

    async def connected(reader, writer):
        task = asyncio.current_task()
        if len(active) >= 64:
            writer.close()
            return
        active.add(task)
        upstream = None
        pumps = []
        try:
            remote_reader, upstream = await asyncio.wait_for(
                asyncio.open_connection(address, PORTS[role], family=socket.AF_INET), timeout=3)
            pumps = [asyncio.create_task(pump(reader, upstream)), asyncio.create_task(pump(remote_reader, writer))]
            await asyncio.gather(*pumps)
        except (OSError, asyncio.TimeoutError):
            pass  # The client sees a connection failure, never a fabricated success.
        finally:
            for pending in pumps:
                pending.cancel()
            await asyncio.gather(*pumps, return_exceptions=True)
            for stream in (writer, upstream):
                if stream is not None:
                    stream.close()
                    with suppress(OSError, asyncio.TimeoutError):
                        await asyncio.wait_for(stream.wait_closed(), timeout=2)
            active.discard(task)

    server = await asyncio.start_server(connected, "127.0.0.1", PORTS[role], family=socket.AF_INET,
                                      limit=65536, backlog=64)
    print(f"Runtime relay ready: role={role} bind=127.0.0.1:{PORTS[role]}", flush=True)
    async with server:
        await stopped.wait()
    for task in list(active):
        task.cancel()
    await asyncio.gather(*list(active), return_exceptions=True)


def hosted_identity():
    """Shared entry guard before Docker/socket access; no command-line mutation."""
    spec = importlib.util.spec_from_file_location("runtime_preflight", Path(__file__).with_name("frontend-runner-preflight.py"))
    preflight = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(preflight)
    preflight.require_hosted_runner()
    if os.environ.get("DOCKER_HOST", "") not in {"", "unix:///var/run/docker.sock"} or os.environ.get("DOCKER_CONTEXT", "") not in {"", "default"}:
        raise ContractError("nonlocal_docker_daemon_refused")
    return identity_checked(f"pixeldesk-ci-{os.environ.get('GITHUB_RUN_ID')}-{os.environ.get('GITHUB_RUN_ATTEMPT')}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["guard", "endpoint", "serve", "report", "remove", "remove-network", "events"])
    parser.add_argument("identity", nargs="?")
    parser.add_argument("role", nargs="?")
    args = parser.parse_args()
    current_identity = hosted_identity()
    if args.action == "guard":
        localhost_checked()
        return
    identity_checked(args.identity or "")
    if args.identity != current_identity:
        raise ContractError("run_identity_mismatch")
    if args.action == "endpoint":
        print(*endpoint(args.identity, args.role, *snapshot(args.identity, args.role)))
    elif args.action == "serve":
        asyncio.run(serve(args.identity, args.role))
    elif args.action == "report":
        report(args.identity)
    elif args.action == "remove":
        remove_owned(args.identity, args.role)
    elif args.action == "remove-network":
        remove_network(args.identity)
    elif args.action == "events":
        import sys
        tail = b""
        while chunk := sys.stdin.buffer.read(65536):
            tail = (tail + chunk)[-65536:]
        for event in safe_events(args.role, tail.decode("utf-8", errors="replace")):
            print("Runtime lifecycle event: category=" + event, flush=True)


if __name__ == "__main__":
    try:
        main()
    except ContractError as error:
        raise SystemExit("Runtime helper failed: " + str(error)) from None
    except (OSError, ValueError, TypeError, KeyError, AttributeError):
        # No raw inspect/HTTP/URL/OS exception or traceback crosses this boundary.
        raise SystemExit("Runtime helper failed: invalid or unavailable scoped resource") from None
