#!/usr/bin/env python3
"""Render checked-in PixelDesk SVG offline using installed librsvg/Cairo.

Usage: python3 scripts/generate_branding.py --check (default) or --write.
No docs/, network, package install or application build is involved.
Requires Python 3 and system librsvg-2, Cairo, GObject and GLib libraries.
"""

import argparse
import ctypes as C
import ctypes.util
import hashlib
from pathlib import Path
import struct
import tempfile
import xml.etree.ElementTree as ET

ROOT = Path(__file__).resolve().parents[1]
SOURCE = ROOT / "static/public/logo.svg"
FAVICON_SOURCE = ROOT / "scripts/branding/favicon.svg"
PNG_TARGETS = {
    "frontend/public/logo.png": (256, 256, 0),
    "static/public/logo.png": (256, 256, 0),
    "frontend/public/images/logo.png": (454, 309, 0),
    # Transparent breathing room prevents cropping in existing round launchers.
    "static/public/launcher-logo.png": (200, 200, 0.12),
}
ICO_TARGETS = ("frontend/public/favicon.ico", "static/public/favicon.ico")
ICON_SIZES = (16, 32, 48, 64, 128, 256)


def checked_svg(data, geometry="0 0 509.36 346.57"):
    if b"<!" in data:
        raise ValueError("SVG declarations/entities/comments are not allowed")
    root = ET.fromstring(data)
    ns = "{http://www.w3.org/2000/svg}"
    allowed = {"svg", "defs", "style", "g", "path"}
    attrs = {"id", "data-name", "viewBox", "class", "d"}
    if root.tag != ns + "svg" or root.get("viewBox") != geometry:
        raise ValueError("Unexpected SVG geometry")
    for elem in root.iter():
        if elem.tag not in {ns + name for name in allowed} or set(elem.attrib) - attrs:
            raise ValueError("Active or unsupported SVG content")
        if elem.tag == ns + "style":
            if "".join((elem.text or "").split()) != ".cls-1{fill:#40bc81;}":
                raise ValueError("Unexpected SVG stylesheet")
        elif (elem.text or "").strip():
            raise ValueError("Unexpected SVG text")
    return data


def library(name):
    location = ctypes.util.find_library(name)
    if not location:
        raise RuntimeError("Required system graphics library missing")
    return C.CDLL(location)


def function(lib, name, result, *args):
    fn = getattr(lib, name)
    fn.restype = result
    fn.argtypes = args
    return fn


class Rectangle(C.Structure):
    _fields_ = [(name, C.c_double) for name in ("x", "y", "width", "height")]


def render_all(data, *, png_targets=True, ico_targets=True):
    svg = library("rsvg-2")
    cairo = library("cairo")
    objects = library("gobject-2.0")
    glib = library("glib-2.0")
    create_handle = function(svg, "rsvg_handle_new_from_data", C.c_void_p, C.c_char_p, C.c_size_t, C.POINTER(C.c_void_p))
    render = function(svg, "rsvg_handle_render_document", C.c_int, C.c_void_p, C.c_void_p, C.POINTER(Rectangle), C.POINTER(C.c_void_p))
    surface_new = function(cairo, "cairo_image_surface_create", C.c_void_p, C.c_int, C.c_int, C.c_int)
    create = function(cairo, "cairo_create", C.c_void_p, C.c_void_p)
    write_png = function(cairo, "cairo_surface_write_to_png", C.c_int, C.c_void_p, C.c_char_p)
    destroy_context = function(cairo, "cairo_destroy", None, C.c_void_p)
    destroy_surface = function(cairo, "cairo_surface_destroy", None, C.c_void_p)
    unref = function(objects, "g_object_unref", None, C.c_void_p)
    free_error = function(glib, "g_error_free", None, C.c_void_p)
    error = C.c_void_p()
    handle = create_handle(data, len(data), C.byref(error))
    if not handle:
        if error.value:
            free_error(error)
        raise RuntimeError("SVG parsing failed")

    def png(width, height, padding=0):
        surface = surface_new(0, width, height)  # Cairo ARGB32, initially transparent.
        ctx = create(surface)
        viewport = Rectangle(width * padding, height * padding,
                             width * (1 - 2 * padding), height * (1 - 2 * padding))
        try:
            if not render(handle, ctx, C.byref(viewport), C.byref(error)):
                raise RuntimeError("SVG rendering failed")
            # Cairo adds no timestamps or private metadata.
            with tempfile.TemporaryDirectory(prefix="pixeldesk-branding-", dir="/tmp") as work:
                path = Path(work) / "logo.png"
                if write_png(surface, str(path).encode()) != 0:
                    raise RuntimeError("PNG encoding failed")
                return path.read_bytes()
        finally:
            if error.value:
                free_error(error)
                error.value = None
            destroy_context(ctx)
            destroy_surface(surface)

    try:
        outputs = {path: png(*spec) for path, spec in PNG_TARGETS.items()} if png_targets else {}
        if not ico_targets:
            return outputs
        icons = [png(size, size) for size in ICON_SIZES]
        ico = bytearray(struct.pack("<HHH", 0, 1, len(icons)))
        offset = 6 + 16 * len(icons)
        for size, data in zip(ICON_SIZES, icons):
            ico.extend(struct.pack("<BBBBHHII", size % 256, size % 256, 0, 0, 1, 32, len(data), offset))
            offset += len(data)
        for data in icons:
            ico.extend(data)
        outputs.update({path: bytes(ico) for path in ICO_TARGETS})
        return outputs
    finally:
        unref(handle)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    group = parser.add_mutually_exclusive_group()
    group.add_argument("--write", action="store_true")
    group.add_argument("--check", action="store_true")
    args = parser.parse_args()
    if not (ROOT / "go.mod").is_file() or not (ROOT / "frontend/public").is_dir() or SOURCE.is_symlink() or FAVICON_SOURCE.is_symlink():
        parser.error("Expected PixelDesk source checkout and regular SVG")
    targets = [ROOT / path for path in (*PNG_TARGETS, *ICO_TARGETS)]
    for target in targets:
        if target.is_symlink() or target.parent.resolve() != target.parent or (target.exists() and not target.is_file()):
            parser.error("Refusing unsafe asset target")
    outputs = render_all(checked_svg(SOURCE.read_bytes()), ico_targets=False)
    outputs.update(render_all(checked_svg(FAVICON_SOURCE.read_bytes(), "0 0 482.51 387.76"), png_targets=False))
    failures = []
    for name, data in outputs.items():
        target = ROOT / name
        if args.write:
            target.write_bytes(data)
        elif not target.exists() or target.read_bytes() != data:
            failures.append(name)
        print(hashlib.sha256(data).hexdigest(), name)
    if failures:
        parser.exit(1, "Asset mismatch: " + ", ".join(failures) + "\n")


if __name__ == "__main__":
    main()
