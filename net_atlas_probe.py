"""Local network connection and throughput probe for net-atlas (macOS / Linux)."""

from __future__ import annotations

import collections
import re
import socket
import subprocess
import sys
import threading
import time
from typing import Any

# Standard well-known outbound destination ports
_COMMON_PORTS = frozenset({
    22, 53, 80, 123, 143, 443, 465, 587, 853, 993, 995,
    1194, 3478, 3479, 5222, 5223, 5228, 7844, 8080, 8443, 9418,
})

# Regex to parse lsof NAME column:
#   192.168.1.5:54321->142.250.190.46:443 (ESTABLISHED)
#   [fe80:e::1]:58663->[fe80:e::2]:49176 (ESTABLISHED)
_CONN_RE = re.compile(
    r"^(?P<local>(?:\[[^\]]+\]|[^:\s]+)):(?P<lport>\d+|\*)"
    r"->(?P<remote>(?:\[[^\]]+\]|[^:\s]+)):(?P<rport>\d+|\*)"
    r"(?:\s+\((?P<state>[^)]+)\))?$"
)


def _strip_brackets(host: str) -> str:
    h = host.strip()
    if h.startswith("[") and h.endswith("]"):
        h = h[1:-1]
    # Strip IPv6 scope id (e.g., fe80::1%en0 or fe80:e::1)
    if "%" in h:
        h = h.split("%", 1)[0]
    return h


def format_bps(bps: float) -> str:
    val = max(0.0, float(bps))
    if val < 1024:
        return f"{int(val)} B/s"
    if val < 1024 * 1024:
        return f"{val / 1024:.1f} KB/s"
    if val < 1024 * 1024 * 1024:
        return f"{val / (1024 * 1024):.1f} MB/s"
    return f"{val / (1024 * 1024 * 1024):.2f} GB/s"


class _RdnsCache:
    """Non-blocking background reverse DNS cache."""

    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._cache: dict[str, tuple[str, float]] = {}
        self._inflight: set[str] = set()

    def get(self, ip: str, resolve: bool = True) -> str:
        now = time.time()
        with self._lock:
            hit = self._cache.get(ip)
            if hit and (now - hit[1]) < 1800:
                return hit[0]
            if not resolve or ip in self._inflight or len(self._inflight) >= 16:
                return hit[0] if hit else ""
            self._inflight.add(ip)

        def _worker() -> None:
            host = ""
            try:
                old_timeout = socket.getdefaulttimeout()
                socket.setdefaulttimeout(1.2)
                try:
                    host = socket.gethostbyaddr(ip)[0]
                finally:
                    socket.setdefaulttimeout(old_timeout)
            except Exception:
                host = ""
            with self._lock:
                self._cache[ip] = (host, time.time())
                self._inflight.discard(ip)

        threading.Thread(target=_worker, daemon=True).start()
        return ""


class _ThroughputTracker:
    """Measures aggregate non-loopback RX/TX bytes per second via netstat -ib (macOS) or /proc/net/dev (Linux)."""

    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._prev_ts = 0.0
        self._prev_rx = 0
        self._prev_tx = 0
        self._rx_bps = 0.0
        self._tx_bps = 0.0
        self._history: collections.deque[dict[str, Any]] = collections.deque(maxlen=48)

    def _read_counters(self) -> tuple[int, int]:
        if sys.platform == "darwin":
            try:
                out = subprocess.check_output(
                    ["netstat", "-ib"], text=True, stderr=subprocess.DEVNULL, timeout=2.0
                )
            except Exception:
                return 0, 0
            seen_ifaces: set[str] = set()
            rx_total = 0
            tx_total = 0
            for line in out.splitlines()[1:]:
                parts = line.split()
                if len(parts) < 10:
                    continue
                name = parts[0].rstrip("*")
                if name.startswith("lo") or name in seen_ifaces:
                    continue
                # Link-layer row carries <Link#N> in Network column
                if "<Link#" not in parts[2]:
                    continue
                seen_ifaces.add(name)
                try:
                    # Columns: Name Mtu Network Address Ipkts Ierrs Ibytes Opkts Oerrs Obytes Coll
                    # Some interfaces omit Address, shifting indices by -1
                    if len(parts) >= 11:
                        ibytes = int(parts[6])
                        obytes = int(parts[9])
                    else:
                        ibytes = int(parts[5])
                        obytes = int(parts[8])
                    rx_total += ibytes
                    tx_total += obytes
                except ValueError:
                    continue
            return rx_total, tx_total

        # Linux fallback
        try:
            rx_total = tx_total = 0
            with open("/proc/net/dev", encoding="utf-8") as fh:
                for line in fh.readlines()[2:]:
                    if ":" not in line:
                        continue
                    iface, data = line.split(":", 1)
                    if iface.strip().startswith("lo"):
                        continue
                    cols = data.split()
                    if len(cols) >= 9:
                        rx_total += int(cols[0])
                        tx_total += int(cols[8])
            return rx_total, tx_total
        except Exception:
            return 0, 0

    def sample(self) -> dict[str, Any]:
        now = time.time()
        rx, tx = self._read_counters()
        with self._lock:
            if self._prev_ts > 0 and now > self._prev_ts and rx >= self._prev_rx and tx >= self._prev_tx:
                dt = now - self._prev_ts
                self._rx_bps = (rx - self._prev_rx) / dt
                self._tx_bps = (tx - self._prev_tx) / dt
            self._prev_ts = now
            self._prev_rx = rx
            self._prev_tx = tx
            self._history.append({
                "ts": int(now * 1000),
                "rx": round(self._rx_bps, 1),
                "tx": round(self._tx_bps, 1),
            })
            return {
                "rx_bps": round(self._rx_bps, 1),
                "tx_bps": round(self._tx_bps, 1),
                "rx_human": format_bps(self._rx_bps),
                "tx_human": format_bps(self._tx_bps),
                "history": list(self._history),
            }


def _read_lsof_connections() -> list[dict[str, Any]]:
    try:
        out = subprocess.check_output(
            ["lsof", "-nP", "-iTCP", "-iUDP"],
            text=True,
            stderr=subprocess.DEVNULL,
            timeout=3.0,
        )
    except FileNotFoundError as exc:
        raise RuntimeError("lsof binary not found") from exc
    except subprocess.SubprocessError:
        return []

    rows: list[dict[str, Any]] = []
    seen: set[tuple[str, int, str, str, int, str]] = set()
    for line in out.splitlines()[1:]:
        parts = line.split(None, 8)
        if len(parts) < 9:
            continue
        cmd, pid_str, user, _fd, ip_ver, _dev, _size, proto, name = parts
        if "->" not in name:
            continue
        m = _CONN_RE.match(name.strip())
        if not m:
            continue
        remote_ip = _strip_brackets(m.group("remote"))
        local_ip = _strip_brackets(m.group("local"))
        try:
            pid = int(pid_str)
            rport = int(m.group("rport")) if m.group("rport").isdigit() else 0
            lport = int(m.group("lport")) if m.group("lport").isdigit() else 0
        except ValueError:
            continue
        state = (m.group("state") or ("UDP" if proto == "UDP" else "ACTIVE")).upper()
        # Unescape lsof spaces (\x20)
        proc = cmd.replace("\\x20", " ")
        key = (proc, pid, proto, remote_ip, rport, state)
        if key in seen:
            continue
        seen.add(key)
        rows.append({
            "process": proc,
            "pid": pid,
            "user": user,
            "proto": proto,
            "ip_version": ip_ver,
            "local_ip": local_ip,
            "local_port": lport,
            "remote_ip": remote_ip,
            "remote_port": rport,
            "state": state,
        })
    return rows


class NetAtlasProbe:
    """Combines socket inspection, GeoIP resolution, rDNS, and throughput tracking."""

    def __init__(self, geo_resolver) -> None:
        self._geo = geo_resolver
        self._rdns = _RdnsCache()
        self._throughput = _ThroughputTracker()

    def snapshot(
        self,
        *,
        home: dict[str, Any],
        include_local: bool = False,
        process_filter: str = "",
        offline: bool = False,
        ignored_processes: list[str] | None = None,
    ) -> dict[str, Any]:
        raw_conns = _read_lsof_connections()
        throughput = self._throughput.sample()
        proc_q = (process_filter or "").strip().lower()
        ignored = {p.lower() for p in (ignored_processes or [])}

        connections: list[dict[str, Any]] = []
        proc_counts: dict[str, dict[str, Any]] = {}
        arc_groups: dict[str, dict[str, Any]] = {}
        countries: dict[str, int] = {}
        notable_count = 0

        for c in raw_conns:
            proc_low = c["process"].lower()
            if proc_low in ignored:
                continue
            if proc_q and proc_q not in proc_low:
                continue

            geo = self._geo.lookup(c["remote_ip"], home=home, allow_online=not offline)
            is_local = geo["category"] == "local"
            if is_local and not include_local:
                continue

            rdns = "" if is_local else self._rdns.get(c["remote_ip"], resolve=not offline)

            # Heuristic notable flag: non-standard port on an unrecognized external org
            notable_reasons: list[str] = []
            if not is_local:
                if c["remote_port"] and c["remote_port"] not in _COMMON_PORTS and geo["category"] == "external":
                    notable_reasons.append("non_standard_port")
                if geo["org"] in ("Unresolved", "Unknown", "APNIC", "ARIN", "RIPE NCC") and not rdns:
                    notable_reasons.append("unidentified_host")

            category = "notable" if notable_reasons else geo["category"]
            if notable_reasons:
                notable_count += 1

            enriched = {
                **c,
                "rdns": rdns,
                "country_code": geo["country_code"],
                "country": geo["country"],
                "city": geo["city"],
                "lat": geo["lat"],
                "lon": geo["lon"],
                "org": geo["org"],
                "asn": geo["asn"],
                "category": category,
                "notable": bool(notable_reasons),
                "notable_reasons": notable_reasons,
            }
            connections.append(enriched)

            # Aggregate per process
            p_entry = proc_counts.get(c["process"])
            if not p_entry:
                p_entry = {
                    "process": c["process"],
                    "count": 0,
                    "notable": 0,
                    "countries": set(),
                    "orgs": set(),
                }
                proc_counts[c["process"]] = p_entry
            p_entry["count"] += 1
            if notable_reasons:
                p_entry["notable"] += 1
            p_entry["countries"].add(geo["country_code"])
            if geo["org"]:
                p_entry["orgs"].add(geo["org"])

            # Aggregate countries
            if not is_local:
                cc = geo["country_code"] or "??"
                countries[cc] = countries.get(cc, 0) + 1

            # Aggregate 3D globe arcs by destination coordinate bucket
            if not is_local and (geo["lat"] != 0.0 or geo["lon"] != 0.0):
                arc_key = f"{round(geo['lat'], 2)},{round(geo['lon'], 2)}"
                arc = arc_groups.get(arc_key)
                if not arc:
                    arc = {
                        "id": arc_key,
                        "city": geo["city"],
                        "country": geo["country"],
                        "country_code": geo["country_code"],
                        "lat": geo["lat"],
                        "lon": geo["lon"],
                        "count": 0,
                        "notable": 0,
                        "category": category,
                        "processes": set(),
                        "orgs": set(),
                        "ips": [],
                    }
                    arc_groups[arc_key] = arc
                arc["count"] += 1
                if notable_reasons:
                    arc["notable"] += 1
                    arc["category"] = "notable"
                arc["processes"].add(c["process"])
                if geo["org"]:
                    arc["orgs"].add(geo["org"])
                if len(arc["ips"]) < 6 and c["remote_ip"] not in arc["ips"]:
                    arc["ips"].append(c["remote_ip"])

        processes_list = sorted(
            [
                {
                    "process": v["process"],
                    "count": v["count"],
                    "notable": v["notable"],
                    "countries": sorted(v["countries"]),
                    "orgs": sorted(v["orgs"])[:4],
                }
                for v in proc_counts.values()
            ],
            key=lambda x: (-x["notable"], -x["count"], x["process"].lower()),
        )

        arcs_list = sorted(
            [
                {
                    **v,
                    "processes": sorted(v["processes"]),
                    "orgs": sorted(v["orgs"])[:4],
                }
                for v in arc_groups.values()
            ],
            key=lambda x: (-x["notable"], -x["count"]),
        )

        connections.sort(key=lambda x: (not x["notable"], x["process"].lower(), x["remote_ip"]))

        return {
            "ok": True,
            "ts": int(time.time() * 1000),
            "home": home,
            "offline": offline,
            "throughput": throughput,
            "summary": {
                "total": len(connections),
                "processes": len(processes_list),
                "countries": len(countries),
                "notable": notable_count,
                "arcs": len(arcs_list),
            },
            "countries": [
                {"code": k, "count": v}
                for k, v in sorted(countries.items(), key=lambda x: -x[1])
            ],
            "processes": processes_list,
            "arcs": arcs_list,
            "connections": connections,
        }

    def audit(self, *, home: dict[str, Any], offline: bool = False) -> dict[str, Any]:
        snap = self.snapshot(home=home, include_local=False, offline=offline)
        notable = [c for c in snap["connections"] if c["notable"]]
        non_std_ports = [
            c for c in snap["connections"]
            if c["remote_port"] and c["remote_port"] not in _COMMON_PORTS
        ]
        return {
            "ok": True,
            "ts": snap["ts"],
            "summary": snap["summary"],
            "throughput": {
                "rx_human": snap["throughput"]["rx_human"],
                "tx_human": snap["throughput"]["tx_human"],
            },
            "top_talkers": snap["processes"][:10],
            "notable_connections": notable[:25],
            "non_standard_ports": non_std_ports[:25],
            "regions": snap["countries"][:15],
        }
