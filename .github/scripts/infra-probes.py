#!/usr/bin/env python3
"""Hosted smoke probes: fixed synthetic endpoints, no application or external API."""
import argparse
import base64
import hashlib
import importlib.util
import json
from pathlib import Path
import smtplib
import socket
import urllib.request

spec = importlib.util.spec_from_file_location("runtime_ci", Path(__file__).with_name("runtime-ci.py"))
runtime = importlib.util.module_from_spec(spec)
spec.loader.exec_module(runtime)
MARKER = b"PIXELDESK_SYNTHETIC_INFRA"


def http_get(url):
    # Disable ambient proxy configuration; all callers use verified private/loopback IPs.
    with urllib.request.build_opener(urllib.request.ProxyHandler({})).open(url, timeout=3) as response:
        if response.status != 200:
            raise ValueError("unexpected_http_status")
        return response.read(65536)


def http_probe(address):
    for host in (address, "127.0.0.1", "localhost"):
        if MARKER not in http_get("http://" + host + ":9000/"):
            raise ValueError("missing_synthetic_http_marker")


def websocket_probe():
    key = base64.b64encode(b"SYNTHETIC-KEY-16").decode()  # 16 bytes, not a credential.
    with socket.create_connection(("127.0.0.1", 9000), timeout=3) as connection:
        connection.sendall(("GET /ws HTTP/1.1\r\nHost: localhost:9000\r\nUpgrade: websocket\r\n"
                            "Connection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: "
                            + key + "\r\n\r\n").encode())
        reader = connection.makefile("rb")
        with reader:
            headers = []
            for _ in range(32):
                line = reader.readline(1024)
                if line == b"\r\n":
                    break
                headers.append(line)
            else:
                raise ValueError("oversized_websocket_headers")
            expected = base64.b64encode(hashlib.sha1((key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").encode()).digest())
            fields = dict(line.split(b":", 1) for line in headers[1:] if b":" in line)
            fields = {key.lower(): value.strip() for key, value in fields.items()}
            if not headers or b" 101 " not in headers[0] or fields.get(b"sec-websocket-accept") != expected:
                raise ValueError("invalid_websocket_upgrade")
            mask = b"TEST"
            connection.sendall(bytes([0x81, 0x80 | len(MARKER)]) + mask
                               + bytes(value ^ mask[i % 4] for i, value in enumerate(MARKER)))
            if reader.read(2) != bytes([0x81, len(MARKER)]) or reader.read(len(MARKER)) != MARKER:
                raise ValueError("invalid_websocket_echo")


def smtp_probe(address):
    with smtplib.SMTP(address, 1025, timeout=3) as smtp:
        smtp.sendmail("synthetic@example.invalid", ["sink@example.invalid"],
                      "Subject: PIXELDESK_SYNTHETIC_INFRA\r\n\r\nSynthetic CI data only.\r\n")
    messages = json.loads(http_get("http://127.0.0.1:8025/api/v2/messages"))
    if not any(item.get("Content", {}).get("Headers", {}).get("Subject") == [MARKER.decode()]
               for item in messages.get("items", [])):
        raise ValueError("synthetic_smtp_message_missing")


def port_probe(identity):
    failed = False
    for role in ("db", "redis", "mailhog", "app"):
        try:
            net, container = runtime.snapshot(identity, role)
            runtime.service_address(identity, role, net, container)
            if role in runtime.PORTS:
                mode, _ = runtime.endpoint(identity, role, net, container)
                print("Smoke ports: role=" + role + " mode=" + mode, flush=True)
                if role == "app" and mode != "relay":
                    raise ValueError("forced_unpublished_app_contract_failed")
            elif any((container.get("ports") or {}).values()):
                raise ValueError("unexpected_database_or_redis_publication")
        except (runtime.ContractError, ValueError):
            failed = True
            print("Smoke ports: role=" + role + " result=failed", flush=True)
    if failed:
        raise ValueError("service_network_or_port_contract_failed")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("probe", choices=["http", "websocket", "smtp", "ports"])
    args = parser.parse_args()
    # The same guard as the full harness, before any sockets or Docker command.
    identity = runtime.hosted_identity()
    runtime.localhost_checked()
    if args.probe == "ports":
        port_probe(identity)
    elif args.probe == "websocket":
        websocket_probe()
    else:
        role = "app" if args.probe == "http" else "mailhog"
        _, address = runtime.endpoint(identity, role, *runtime.snapshot(identity, role))
        (http_probe if args.probe == "http" else smtp_probe)(address)


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, runtime.ContractError, smtplib.SMTPException):
        raise SystemExit("Synthetic infrastructure probe failed; no external error text emitted") from None
