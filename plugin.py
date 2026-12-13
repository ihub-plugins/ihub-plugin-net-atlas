"""Net Atlas adapter (standalone third-party ihub plugin).

Live 3D WebGL network globe & local outbound traffic auditor:
- Reads active TCP/UDP sockets via lsof and RX/TX throughput via netstat -ib.
- Resolves GeoIP/ASN offline-first (zero API key) with optional persistent cache.
- Serves an interactive 3D cyber globe panel, a live wall card, MCP tools, and CLI commands.
"""

from __future__ import annotations

import importlib.util
import json
import mimetypes
import pathlib
import sys
from typing import Any

from fastapi import Body
from fastapi.responses import FileResponse, JSONResponse

from ihub.plugin_api import ToolError, clip, ok, translator

_HERE = pathlib.Path(__file__).resolve().parent
_PANEL_DIR = _HERE / "panel"


def _load_impl(name: str):
    """Load sibling helper module by file path so hot reloads never reuse stale code."""
    spec = importlib.util.spec_from_file_location(f"ihub_plugin_net_atlas_{name}", _HERE / f"{name}.py")
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


_CFG = _load_impl("net_atlas_config")
_GEO = _load_impl("net_atlas_geo")
_PROBE_MOD = _load_impl("net_atlas_probe")

t = translator("net-atlas")

_RESOLVER = _GEO.GeoResolver(_CFG.geocache_path())
_PROBE = _PROBE_MOD.NetAtlasProbe(_RESOLVER)

_ASSET_TYPES = {
    ".js": "text/javascript; charset=utf-8",
    ".css": "text/css; charset=utf-8",
    ".svg": "image/svg+xml",
    ".html": "text/html; charset=utf-8",
}

_ALLOWED_ASSETS = frozenset({
    "style.css",
    "three.min.js",
    "continents.js",
    "globe.js",
    "app.js",
})


def _home_from_opts(opts: dict[str, Any]) -> dict[str, Any]:
    return {
        "label": str(opts.get("home_label") or "Local"),
        "lat": float(opts.get("home_lat") or 37.7749),
        "lon": float(opts.get("home_lon") or -122.4194),
    }


def _get_snapshot(*, include_local: bool = False, process: str = "", offline: bool = False) -> dict[str, Any]:
    opts = _CFG.load_options()
    use_offline = bool(offline) or bool(opts.get("offline_mode"))
    use_local = bool(include_local) or bool(opts.get("include_local"))
    try:
        snap = _PROBE.snapshot(
            home=_home_from_opts(opts),
            include_local=use_local,
            process_filter=process,
            offline=use_offline,
            ignored_processes=opts.get("ignored_processes") or [],
        )
    except RuntimeError as exc:
        raise ToolError(t("err.probe_failed", reason=str(exc)))
    snap["theme"] = _CFG.host_theme()
    snap["options"] = opts
    return snap


def _get_audit(*, offline: bool = False) -> dict[str, Any]:
    opts = _CFG.load_options()
    use_offline = bool(offline) or bool(opts.get("offline_mode"))
    try:
        return _PROBE.audit(home=_home_from_opts(opts), offline=use_offline)
    except RuntimeError as exc:
        raise ToolError(t("err.probe_failed", reason=str(exc)))


# ---------------------------------------------------------------- Wall card


HERO = """<!doctype html><meta charset="utf-8">
<style>
  :root { color-scheme: dark light; }
  * { box-sizing: border-box; }
  body {
    margin: 0; padding: 2px 1px 0; color: #e6e8ea; background: transparent;
    font: 12px/1.35 system-ui, -apple-system, "PingFang SC", sans-serif;
    -webkit-font-smoothing: antialiased; overflow: hidden;
    display: flex; flex-direction: column; height: 100vh; justify-content: space-between;
  }
  body.light { color: #14181d; }
  .top { display: flex; align-items: baseline; justify-content: space-between; gap: 10px; }
  .counts { display: flex; align-items: baseline; gap: 12px; }
  .stat { display: flex; align-items: baseline; gap: 4px; }
  .dot { width: 7px; height: 7px; border-radius: 50%; display: inline-block; align-self: center; }
  .dot.conn { background: #38bdf8; }
  .dot.reg { background: #818cf8; }
  .dot.flag { background: #f59e0b; }
  .num { font-size: 22px; font-weight: 450; letter-spacing: -0.5px; font-variant-numeric: tabular-nums; }
  .lbl { font-size: 10.5px; color: #93a0ad; }
  body.light .lbl, body.light .rate, body.light .sub { color: #5c6773; }
  .rate { font-size: 10.5px; font-variant-numeric: tabular-nums; color: #93a0ad; white-space: nowrap; }
  .spark { width: 100%; height: 22px; display: block; margin: 2px 0; }
  .list { display: flex; flex-direction: column; gap: 2.5px; overflow: hidden; }
  .row { display: flex; align-items: center; justify-content: space-between; gap: 6px; font-size: 11px; white-space: nowrap; }
  .left { display: flex; align-items: center; gap: 5px; overflow: hidden; }
  .pill { font-size: 9.5px; padding: 1px 5px; border-radius: 99px; background: rgba(56,189,248,.16); color: #38bdf8; flex: 0 0 auto; }
  .pill.flag { background: rgba(245,158,11,.22); color: #fbbf24; }
  body.light .pill { color: #0284c7; }
  body.light .pill.flag { color: #b45309; }
  .proc { overflow: hidden; text-overflow: ellipsis; font-weight: 500; }
  .meta { font-size: 10.5px; color: #93a0ad; font-variant-numeric: tabular-nums; flex: 0 0 auto; }
  .sub { font-size: 11px; color: #93a0ad; }
</style>
<div class="top">
  <div class="counts">
    <div class="stat"><i class="dot conn"></i><span class="num" id="nConn">0</span><span class="lbl" id="lConn"></span></div>
    <div class="stat"><i class="dot reg"></i><span class="num" id="nReg">0</span><span class="lbl" id="lReg"></span></div>
    <div class="stat"><i class="dot flag"></i><span class="num" id="nFlag">0</span><span class="lbl" id="lFlag"></span></div>
  </div>
  <div class="rate" id="rate"></div>
</div>
<svg class="spark" id="spark" viewBox="0 0 180 22" preserveAspectRatio="none">
  <polyline id="rxLine" fill="none" stroke="#38bdf8" stroke-width="1.4" stroke-linejoin="round" stroke-linecap="round" points=""></polyline>
  <polyline id="txLine" fill="none" stroke="#a78bfa" stroke-width="1.2" stroke-linejoin="round" stroke-linecap="round" opacity="0.8" points=""></polyline>
</svg>
<div class="list" id="list"></div>
<script>
  const $ = (id) => document.getElementById(id)
  const sparkPoints = (vals, maxV) => {
    if (!vals.length) return ''
    const n = vals.length
    const step = n > 1 ? 180 / (n - 1) : 180
    return vals.map((v, i) => `${(i * step).toFixed(1)},${(20 - (v / maxV) * 18).toFixed(1)}`).join(' ')
  }
  const paint = (msg) => {
    const d = msg.data || {}
    document.body.classList.toggle('light', msg.theme === 'light')
    const L = d.labels || {}
    $('nConn').textContent = String(d.conns ?? 0)
    $('nReg').textContent = String(d.regions ?? 0)
    $('nFlag').textContent = String(d.notable ?? 0)
    $('lConn').textContent = L.conns || 'Conns'
    $('lReg').textContent = L.regions || 'Regions'
    $('lFlag').textContent = L.notable || 'Notable'
    $('rate').textContent = d.rate || ''
    const hist = Array.isArray(d.history) ? d.history : []
    const rxVals = hist.map((h) => Number(h.rx || 0))
    const txVals = hist.map((h) => Number(h.tx || 0))
    const maxV = Math.max(1024, ...rxVals, ...txVals)
    $('rxLine').setAttribute('points', sparkPoints(rxVals, maxV))
    $('txLine').setAttribute('points', sparkPoints(txVals, maxV))
    const list = $('list')
    list.innerHTML = ''
    const items = Array.isArray(d.items) ? d.items : []
    if (!items.length) {
      const p = document.createElement('div')
      p.className = 'sub'
      p.textContent = L.quiet || ''
      list.append(p)
      return
    }
    for (const it of items.slice(0, 3)) {
      const row = document.createElement('div')
      row.className = 'row'
      const left = document.createElement('div')
      left.className = 'left'
      const pill = document.createElement('span')
      pill.className = 'pill' + (it.notable ? ' flag' : '')
      pill.textContent = it.region || 'NET'
      const proc = document.createElement('span')
      proc.className = 'proc'
      proc.textContent = it.proc || ''
      left.append(pill, proc)
      const meta = document.createElement('span')
      meta.className = 'meta'
      meta.textContent = String(it.count || 0)
      row.append(left, meta)
      list.append(row)
    }
  }
  addEventListener('message', (event) => {
    const msg = event.data
    if (!msg || msg.type !== 'ihub:cell') return
    paint(msg)
  })
</script>
"""


def _status() -> str:
    try:
        snap = _get_snapshot()
    except Exception:
        return t("status.empty")
    s = snap.get("summary") or {}
    if not s.get("total"):
        return t("status.empty")
    return t("status.active", conns=s["total"], countries=s["countries"])


def _tiles() -> list[dict[str, Any]]:
    return [
        {
            "id": "net-atlas.live",
            "zone": "status",
            "order": 58,
            "title": t("tile.title"),
            "source": "net-atlas:live",
            "stale_after": 45,
            "refresh": 10,
            "href": "/?tool=net-atlas",
            "group": "net-atlas",
            "critical": False,
            "enabled": True,
            "params": {},
            "fetch": _fetch_tiles,
            "span": "md",
            "page": 1,
        }
    ]


def _fetch_tiles(specs: list[dict[str, Any]]) -> dict[str, dict[str, Any]]:
    snap = _get_snapshot()
    s = snap["summary"]
    tp = snap["throughput"]
    procs = snap["processes"]

    summary = (
        t("tile.summary", conns=s["total"], countries=s["countries"], rx=tp["rx_human"], tx=tp["tx_human"])
        if s["total"]
        else t("tile.empty")
    )
    detail = [
        {
            "text": t(
                "tile.detail.row",
                proc=clip(p["process"], 22),
                conns=p["count"],
                region=",".join(p["countries"][:2]) or "NET",
            )
        }
        for p in procs[:4]
    ]
    hero_items = [
        {
            "proc": clip(p["process"], 20),
            "count": p["count"],
            "notable": p["notable"] > 0,
            "region": (p["countries"][0] if p["countries"] else "NET"),
        }
        for p in procs[:3]
    ]
    payload = ok(
        clip(summary, 80),
        status="warn" if s["notable"] > 0 else "ok",
        detail=detail,
        updated_at=None,
        blocks=[
            {"label": t("tile.block.conns"), "value": str(s["total"])},
            {"label": t("tile.block.countries"), "value": str(s["countries"])},
            {"label": t("tile.block.notable"), "value": str(s["notable"])},
        ],
        embed={
            "html": HERO,
            "data": {
                "conns": s["total"],
                "regions": s["countries"],
                "notable": s["notable"],
                "rate": f"↓{tp['rx_human']} ↑{tp['tx_human']}",
                "history": tp["history"][-24:],
                "items": hero_items,
                "labels": {
                    "conns": t("hero.conns"),
                    "regions": t("hero.regions"),
                    "notable": t("hero.notable"),
                    "quiet": t("hero.quiet"),
                },
            },
        },
    )
    return {spec["id"]: payload for spec in specs}


TOOL_META = {
    "ready": lambda: True,
    "status": _status,
    "tiles": _tiles,
}


# ---------------------------------------------------------------- HTTP routes


def _route_snapshot(include_local: bool = False, process: str = "", offline: bool = False) -> dict[str, Any]:
    return _get_snapshot(include_local=include_local, process=process, offline=offline)


def _route_audit(offline: bool = False) -> dict[str, Any]:
    return _get_audit(offline=offline)


def _route_options_get() -> dict[str, Any]:
    return {
        "ok": True,
        "options": _CFG.load_options(),
        "theme": _CFG.host_theme(),
        "path": str(_CFG.config_path()),
    }


def _route_options_save(payload: dict[str, Any] = Body(...)) -> dict[str, Any]:
    if not isinstance(payload, dict):
        raise ToolError(t("err.bad_options"))
    saved = _CFG.save_options(payload)
    return {"ok": True, "options": saved, "path": str(_CFG.config_path())}


def _route_asset(name: str):
    if not name or "/" in name or "\\" in name or ".." in name or name not in _ALLOWED_ASSETS:
        return JSONResponse(status_code=404, content={"ok": False, "error": t("err.not_found", name=name)})
    target = (_PANEL_DIR / name).resolve()
    if _PANEL_DIR.resolve() not in target.parents or not target.is_file():
        return JSONResponse(status_code=404, content={"ok": False, "error": t("err.not_found", name=name)})
    media = _ASSET_TYPES.get(target.suffix.lower()) or mimetypes.guess_type(target.name)[0] or "application/octet-stream"
    return FileResponse(target, media_type=media)


# ---------------------------------------------------------------- MCP face


def mcp_snapshot(include_local: bool = False, process: str = "", offline: bool = False) -> dict[str, Any]:
    return _get_snapshot(include_local=include_local, process=process, offline=offline)


def mcp_audit(offline: bool = False) -> dict[str, Any]:
    return _get_audit(offline=offline)


# ---------------------------------------------------------------- CLI face


def _cli_status(
    include_local: bool = False,
    process: str = "",
    offline: bool = False,
    json_out: bool = False,
) -> int:
    snap = _get_snapshot(include_local=include_local, process=process, offline=offline)
    if json_out:
        print(json.dumps(snap, ensure_ascii=False, indent=2))
        return 0
    conns = snap["connections"]
    if not conns:
        print(t("cli.empty"))
        return 0
    s = snap["summary"]
    tp = snap["throughput"]
    print(
        t(
            "cli.header",
            conns=s["total"],
            countries=s["countries"],
            procs=s["processes"],
            rx=tp["rx_human"],
            tx=tp["tx_human"],
        )
    )
    for c in conns[:30]:
        remote = f"{c['remote_ip']}:{c['remote_port']}"
        flag = "!" if c["notable"] else " "
        print(
            flag
            + t(
                "cli.row",
                proc=clip(c["process"], 16).ljust(16),
                proto=c["proto"].ljust(4),
                remote=remote.ljust(24),
                country=f"{c['country_code']} {clip(c['city'], 14)}".ljust(18),
                org=clip(c["rdns"] or c["org"], 32),
            )
        )
    return 0


def _cli_audit(offline: bool = False, json_out: bool = False) -> int:
    rep = _get_audit(offline=offline)
    if json_out:
        print(json.dumps(rep, ensure_ascii=False, indent=2))
        return 0
    s = rep["summary"]
    print(t("cli.audit.header", total=s["total"], notable=s["notable"]))
    notable = rep["notable_connections"]
    if not notable:
        print(t("cli.audit.clean"))
    else:
        print(t("cli.audit.notable"))
        for c in notable[:15]:
            print(f"  [!] {c['process']} -> {c['remote_ip']}:{c['remote_port']} ({c['country_code']} / {c['org']})")
    print(t("cli.audit.top"))
    for p in rep["top_talkers"][:8]:
        print(f"  - {p['process']}: {p['count']} ({', '.join(p['countries'][:4])})")
    return 0


def _cli_snapshot(include_local: bool = False, process: str = "", offline: bool = False) -> int:
    snap = _get_snapshot(include_local=include_local, process=process, offline=offline)
    print(json.dumps(snap, ensure_ascii=False, indent=2))
    return 0
