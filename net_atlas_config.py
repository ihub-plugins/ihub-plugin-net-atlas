"""Configuration and host theme helpers for net-atlas."""

from __future__ import annotations

import json
import os
import pathlib
import time
from typing import Any

# Timezone -> default home coordinates (works 100% offline with zero network calls)
_TZ_HOMES: dict[str, tuple[str, float, float]] = {
    "America/Los_Angeles": ("San Francisco, US", 37.7749, -122.4194),
    "America/Vancouver": ("Vancouver, CA", 49.2827, -123.1207),
    "America/Denver": ("Denver, US", 39.7392, -104.9903),
    "America/Chicago": ("Chicago, US", 41.8781, -87.6298),
    "America/New_York": ("New York, US", 40.7128, -74.0060),
    "America/Toronto": ("Toronto, CA", 43.6532, -79.3832),
    "Europe/London": ("London, UK", 51.5074, -0.1278),
    "Europe/Paris": ("Paris, FR", 48.8566, 2.3522),
    "Europe/Berlin": ("Frankfurt, DE", 50.1109, 8.6821),
    "Europe/Amsterdam": ("Amsterdam, NL", 52.3676, 4.9041),
    "Europe/Zurich": ("Zurich, CH", 47.3769, 8.5417),
    "Asia/Shanghai": ("Shanghai, CN", 31.2304, 121.4737),
    "Asia/Chongqing": ("Chengdu, CN", 30.5728, 104.0668),
    "Asia/Hong_Kong": ("Hong Kong", 22.3193, 114.1694),
    "Asia/Taipei": ("Taipei", 25.0330, 121.5654),
    "Asia/Tokyo": ("Tokyo, JP", 35.6762, 139.6503),
    "Asia/Seoul": ("Seoul, KR", 37.5665, 126.9780),
    "Asia/Singapore": ("Singapore", 1.3521, 103.8198),
    "Australia/Sydney": ("Sydney, AU", -33.8688, 151.2093),
}


def _detect_local_home() -> dict[str, Any]:
    tz_name = os.environ.get("TZ", "").strip()
    if not tz_name:
        try:
            link = os.path.realpath("/etc/localtime")
            marker = "zoneinfo/"
            idx = link.find(marker)
            if idx != -1:
                tz_name = link[idx + len(marker) :]
        except OSError:
            pass
    if tz_name in _TZ_HOMES:
        label, lat, lon = _TZ_HOMES[tz_name]
        return {"label": label, "lat": lat, "lon": lon}
    # Offset-based fallback
    offset_hr = -time.timezone / 3600.0
    if -9.0 <= offset_hr <= -7.0:
        return {"label": "San Francisco, US", "lat": 37.7749, "lon": -122.4194}
    if 7.0 <= offset_hr <= 8.5:
        return {"label": "Shanghai, CN", "lat": 31.2304, "lon": 121.4737}
    if 8.5 < offset_hr <= 10.0:
        return {"label": "Tokyo, JP", "lat": 35.6762, "lon": 139.6503}
    if -1.0 <= offset_hr <= 2.5:
        return {"label": "London, UK", "lat": 51.5074, "lon": -0.1278}
    return {"label": "San Francisco, US", "lat": 37.7749, "lon": -122.4194}


def config_dir() -> pathlib.Path:
    root = os.environ.get("IHUB_CONFIG_DIR") or str(pathlib.Path.home() / ".ihub")
    p = pathlib.Path(root).expanduser()
    p.mkdir(parents=True, exist_ok=True)
    return p


def config_path() -> pathlib.Path:
    return config_dir() / "net-atlas.json"


def geocache_path() -> pathlib.Path:
    return config_dir() / "net-atlas-geocache.json"


def default_options() -> dict[str, Any]:
    home = _detect_local_home()
    return {
        "offline_mode": False,
        "include_local": False,
        "auto_rotate": True,
        "refresh_sec": 3,
        "home_label": home["label"],
        "home_lat": home["lat"],
        "home_lon": home["lon"],
        "ignored_processes": [],
    }


def load_options() -> dict[str, Any]:
    opts = default_options()
    path = config_path()
    if not path.is_file():
        return opts
    try:
        raw = json.loads(path.read_text(encoding="utf-8"))
        if isinstance(raw, dict):
            for key in opts:
                if key in raw and raw[key] is not None:
                    opts[key] = raw[key]
    except Exception:
        pass
    return opts


def save_options(updates: dict[str, Any]) -> dict[str, Any]:
    opts = load_options()
    allowed = set(default_options().keys())
    for key, val in updates.items():
        if key not in allowed:
            continue
        if key in ("offline_mode", "include_local", "auto_rotate"):
            opts[key] = bool(val)
        elif key == "refresh_sec":
            opts[key] = max(1, min(30, int(val)))
        elif key in ("home_lat", "home_lon"):
            opts[key] = float(val)
        elif key == "home_label":
            opts[key] = str(val).strip()[:48] or opts["home_label"]
        elif key == "ignored_processes" and isinstance(val, list):
            opts[key] = [str(x).strip() for x in val if str(x).strip()][:50]
    path = config_path()
    path.write_text(json.dumps(opts, ensure_ascii=False, indent=2), encoding="utf-8")
    return opts


def host_theme() -> str:
    """Read ihub's active wall theme (``dark`` | ``light``) from ``wall.yaml``."""
    wall = config_dir() / "wall.yaml"
    try:
        for line in wall.read_text(encoding="utf-8", errors="ignore").splitlines():
            text = line.split("#", 1)[0].strip()
            if not text.startswith("theme:"):
                continue
            value = text.split(":", 1)[1].strip().strip("'\"").lower()
            if value in ("light", "dark"):
                return value
    except OSError:
        pass
    return "dark"
