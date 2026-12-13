#!/usr/bin/env python3
"""Standalone verification script for ihub-plugin-net-atlas."""

from __future__ import annotations

import json
import pathlib
import re
import sys
import tempfile

ROOT = pathlib.Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT))


def check_manifest_and_i18n() -> None:
    manifest = json.loads((ROOT / "plugin.json").read_text(encoding="utf-8"))
    assert manifest["schema"] == 1
    assert manifest["id"] == "net-atlas"
    assert (ROOT / manifest["presentation"]["panel"]).is_file()

    en = json.loads((ROOT / "locales" / "en.json").read_text(encoding="utf-8"))
    zh = json.loads((ROOT / "locales" / "zh-CN.json").read_text(encoding="utf-8"))
    assert set(en.keys()) == set(zh.keys()), f"Locale mismatch: {set(en) ^ set(zh)}"

    # Check all @keys in plugin.json exist in locales
    def walk(obj):
        if isinstance(obj, str) and obj.startswith("@"):
            k = obj[1:]
            assert k in en, f"Missing @key in en.json: {k}"
            assert k in zh, f"Missing @key in zh-CN.json: {k}"
        elif isinstance(obj, dict):
            for v in obj.values():
                walk(v)
        elif isinstance(obj, list):
            for v in obj:
                walk(v)

    walk(manifest)

    # Check all t("...") calls in plugin.py exist in locales
    code = (ROOT / "plugin.py").read_text(encoding="utf-8")
    for m in re.finditer(r'\bt\(\s*"([^"]+)"', code):
        k = m.group(1)
        assert k in en, f"Missing t() key in en.json: {k}"
        assert k in zh, f"Missing t() key in zh-CN.json: {k}"

    # Check panel assets exist
    for asset in ("index.html", "style.css", "three.min.js", "continents.js", "globe.js", "app.js"):
        assert (ROOT / "panel" / asset).is_file(), f"Missing panel asset: {asset}"

    print("[ok] manifest, i18n parity, and panel assets verified")


def check_probe_and_geo() -> None:
    import net_atlas_config as cfg
    import net_atlas_geo as geo
    import net_atlas_probe as probe_mod

    with tempfile.TemporaryDirectory() as td:
        resolver = geo.GeoResolver(pathlib.Path(td) / "geocache.json")
        home = {"label": "San Francisco, US", "lat": 37.7749, "lon": -122.4194}

        # Offline CIDR checks
        g_google = resolver.lookup("142.250.190.46", home=home, allow_online=False)
        assert g_google["country_code"] == "US" and "Google" in g_google["org"]
        g_cf = resolver.lookup("1.1.1.1", home=home, allow_online=False)
        assert "Cloudflare" in g_cf["org"]
        g_local = resolver.lookup("127.0.0.1", home=home, allow_online=False)
        assert g_local["category"] == "local"

        # Live local probe (offline mode)
        probe = probe_mod.NetAtlasProbe(resolver)
        snap = probe.snapshot(home=home, include_local=False, offline=True)
        assert snap["ok"] is True
        assert "summary" in snap and "throughput" in snap and "arcs" in snap
        audit = probe.audit(home=home, offline=True)
        assert audit["ok"] is True
        print(
            f"[ok] live probe verified: {snap['summary']['total']} external conns, "
            f"{snap['summary']['countries']} regions, {snap['summary']['processes']} processes"
        )


if __name__ == "__main__":
    check_manifest_and_i18n()
    check_probe_and_geo()
    print("ALL CHECKS PASSED")
