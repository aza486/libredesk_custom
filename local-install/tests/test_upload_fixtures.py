"""Validate only synthetic fixture contracts; never display image data."""

import hashlib
import json
from pathlib import Path
import struct
import unittest
import zlib

FIXTURES = Path(__file__).resolve().parents[2] / "uploads-test"
ORIGINALS = {
    "5af2ee75-ba8e-450d-bfb9-28361ddf4876": ("square", 600, 600),
    "845f3c95-60d0-43f1-9ad7-25bb5e097116": ("landscape", 720, 360),
    "8a9d87de-3dc8-48dc-a672-53dc8479d6b8": ("portrait", 360, 720),
    "bd22b582-d0a9-490b-9c43-f8f6724dcc92": ("transparency", 600, 400),
}


def png_structure(data):
    if data[:8] != b"\x89PNG\r\n\x1a\n":
        raise ValueError("Not PNG")
    offset, kinds, header, compressed = 8, [], None, bytearray()
    while offset < len(data):
        if offset + 12 > len(data):
            raise ValueError("Truncated PNG chunk")
        length = struct.unpack_from(">I", data, offset)[0]
        kind = data[offset + 4:offset + 8]
        end = offset + 8 + length
        if end + 4 > len(data):
            raise ValueError("Truncated PNG payload")
        payload = data[offset + 8:end]
        if zlib.crc32(kind + payload) != struct.unpack_from(">I", data, end)[0]:
            raise ValueError("PNG CRC mismatch")
        if kind not in (b"IHDR", b"IDAT", b"IEND"):
            raise ValueError("Unexpected PNG metadata chunk; values withheld")
        if kind == b"IHDR":
            if header is not None or len(payload) != 13:
                raise ValueError("Invalid PNG header")
            header = struct.unpack(">IIBBBBB", payload)
        elif kind == b"IDAT":
            compressed.extend(payload)
        kinds.append(kind)
        offset = end + 4
        if kind == b"IEND":
            if payload or offset != len(data):
                raise ValueError("Data after PNG end")
            break
    if not kinds or kinds[0] != b"IHDR" or kinds[-1] != b"IEND" or not compressed:
        raise ValueError("Incomplete PNG")
    width, height, depth, color, compression, filtering, interlace = header
    if depth != 8 or color not in (2, 6) or any((compression, filtering, interlace)):
        raise ValueError("Unexpected fixture pixel encoding")
    stride = width * (4 if color == 6 else 3) + 1
    raw = zlib.decompress(compressed)
    if len(raw) != stride * height or any(raw[row * stride] > 4 for row in range(height)):
        raise ValueError("Invalid PNG raster length or filter")
    return width, height, color


class SyntheticUploadFixtures(unittest.TestCase):
    def test_manifest_and_png_contracts(self):
        manifest = json.loads((FIXTURES / "manifest.json").read_text())
        expected = set(ORIGINALS) | {"thumb_" + name for name in ORIGINALS}
        self.assertEqual(len(manifest["files"]), 8)
        self.assertEqual({row["filename"] for row in manifest["files"]}, expected)
        self.assertEqual(manifest["license"], "AGPL-3.0")
        for row in manifest["files"]:
            name = row["filename"]
            source = name.removeprefix("thumb_")
            shape, width, height = ORIGINALS[source]
            if name.startswith("thumb_"):
                width, height = 150, height * 150 // width
                self.assertEqual(row["source"], source)
            self.assertEqual((row["shape"], row["width"], row["height"]), (shape, width, height))
            self.assertEqual(row["mime_type"], "image/png")
            path = FIXTURES / name
            self.assertFalse(path.is_symlink())
            data = path.read_bytes()
            actual_width, actual_height, color = png_structure(data)
            self.assertEqual((actual_width, actual_height), (width, height))
            if shape == "transparency":
                self.assertEqual(color, 6)
            self.assertEqual(len(data), row["bytes"])
            self.assertEqual(hashlib.sha256(data).hexdigest(), row["sha256"])

    def test_checksums_cover_all_outputs_except_themselves(self):
        rows = [line.split("  ", 1) for line in (FIXTURES / "SHA256SUMS").read_text().splitlines()]
        names = [name for _, name in rows]
        self.assertEqual(len(rows), 9)
        self.assertEqual(set(names), set(ORIGINALS) | {"thumb_" + name for name in ORIGINALS} | {"manifest.json"})
        self.assertEqual(names, sorted(names))
        for expected, name in rows:
            self.assertEqual(Path(name).name, name)
            self.assertEqual(hashlib.sha256((FIXTURES / name).read_bytes()).hexdigest(), expected)


if __name__ == "__main__":
    unittest.main()
