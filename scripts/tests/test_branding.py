"""Offline source/asset contracts. No application, Docker, HTTP or DB startup.

Run: PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s scripts/tests -p 'test_branding.py'
"""

import importlib.util
from pathlib import Path
import json
import struct
import tomllib
import unittest
import zlib

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("branding_generator", ROOT / "scripts/generate_branding.py")
generator = importlib.util.module_from_spec(spec)
spec.loader.exec_module(generator)


def unique_object(pairs):
    obj = {}
    for key, value in pairs:
        if key in obj:
            raise ValueError("Duplicate JSON key")
        obj[key] = value
    return obj


def png_dimensions(data):
    if data[:8] != b"\x89PNG\r\n\x1a\n":
        raise ValueError("PNG signature")
    offset = 8
    chunks = []
    while offset < len(data):
        length = struct.unpack_from(">I", data, offset)[0]
        tag = data[offset + 4:offset + 8]
        body = data[offset + 8:offset + 8 + length]
        crc = struct.unpack_from(">I", data, offset + 8 + length)[0]
        if zlib.crc32(tag + body) & 0xFFFFFFFF != crc:
            raise ValueError("PNG CRC")
        if tag not in {b"IHDR", b"bKGD", b"IDAT", b"IEND"}:
            raise ValueError("Unexpected PNG metadata")
        chunks.append(tag)
        offset += length + 12
    if offset != len(data) or chunks[0] != b"IHDR" or chunks[-1] != b"IEND":
        raise ValueError("PNG structure")
    width, height, depth, color = struct.unpack_from(">IIBB", data, 16)
    if depth != 8 or color != 6:
        raise ValueError("Expected transparent RGBA PNG")
    return width, height


class PixelDeskBrandingContracts(unittest.TestCase):
    def test_svg_is_passive_and_rejects_active_or_external_content(self):
        source = (ROOT / "static/public/logo.svg").read_bytes()
        self.assertEqual(generator.checked_svg(source), source)
        for insertion in (b'<script/>', b'<image href="https://example.invalid/logo.png"/>',
                          b'<foreignObject/>', b'<path onload="alert(1)"/>'):
            with self.assertRaises(ValueError):
                generator.checked_svg(source.replace(b"</svg>", insertion + b"</svg>"))
        with self.assertRaises(ValueError):
            generator.checked_svg(source.replace(b"fill: #40bc81;", b"fill: url(https://example.invalid/a);"))

    def test_png_assets_are_transparent_real_png_at_expected_dimensions(self):
        for path, (width, height, _) in generator.PNG_TARGETS.items():
            with self.subTest(path=path):
                self.assertEqual(png_dimensions((ROOT / path).read_bytes()), (width, height))
        self.assertEqual((ROOT / "frontend/public/logo.png").read_bytes(),
                         (ROOT / "static/public/logo.png").read_bytes())

    def test_favicons_contain_all_six_valid_png_frames(self):
        original = (ROOT / generator.ICO_TARGETS[0]).read_bytes()
        self.assertEqual(original, (ROOT / generator.ICO_TARGETS[1]).read_bytes())
        self.assertEqual(struct.unpack_from("<HHH", original), (0, 1, 6))
        next_offset = 6 + 16 * 6
        for i, size in enumerate(generator.ICON_SIZES):
            w, h, palette, reserved, planes, depth, length, offset = struct.unpack_from("<BBBBHHII", original, 6 + 16 * i)
            self.assertEqual((w or 256, h or 256, palette, reserved, planes, depth), (size, size, 0, 0, 1, 32))
            self.assertEqual(offset, next_offset)
            self.assertEqual(png_dimensions(original[offset:offset + length]), (size, size))
            next_offset += length
        self.assertEqual(next_offset, len(original))

    def test_all_eleven_catalogs_keep_legacy_key_and_embed_identifiers(self):
        files = sorted((ROOT / "i18n").glob("*.json"))
        self.assertEqual(len(files), 11)
        for path in files:
            with self.subTest(locale=path.stem):
                data = json.loads(path.read_text(), object_pairs_hook=unique_object)
                self.assertIn("PixelDesk", data["globals.messages.welcomeToLibredesk"])
                self.assertNotIn("globals.messages.welcomeToPixelDesk", data)
                # Technical embed instructions must never suggest a renamed API.
                self.assertNotIn("PixelDeskSettings", data["admin.inbox.livechat.installation.identity.addJwt"])

    def test_legacy_true_cannot_enable_an_upstream_update_feed(self):
        sample = tomllib.loads((ROOT / "config.sample.toml").read_text())
        self.assertFalse(sample["app"]["check_updates"])
        source = (ROOT / "cmd/updates.go").read_text()
        self.assertRegex(source, r'const updateCheckURL = ""')
        body = source.split("func checkUpdates(", 1)[1]
        self.assertRegex(body, r'\{\s*(?://[^\n]*\n\s*)?if updateCheckURL == "" \{\s*return\s*\}')
        self.assertNotIn("updates.libredesk.io", source)
        main = (ROOT / "cmd/main.go").read_text()
        self.assertIn('if ko.Bool("app.check_updates") && updateCheckURL != ""', main)


if __name__ == "__main__":
    unittest.main()
