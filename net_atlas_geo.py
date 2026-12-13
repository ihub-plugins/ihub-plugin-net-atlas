"""Offline-first GeoIP & ASN resolver for net-atlas.

Resolution order:
1. Loopback / RFC1918 / link-local -> local node (uses configured home coordinates).
2. Persistent local disk cache (~/.ihub/net-atlas-geocache.json).
3. Built-in curated offline CIDR database (major global clouds, CDNs, AI labs, ISPs).
4. Optional background enrichment via ip-api.com/batch (no API key, disabled in offline mode).
   Results are cached permanently on disk so repeat polls make zero network requests.
"""

from __future__ import annotations

import ipaddress
import json
import threading
import time
import urllib.request
from typing import Any

# (cidr, country_code, country_name, city, lat, lon, org, asn, category)
_OFFLINE_PREFIXES_RAW: list[tuple[str, str, str, str, float, float, str, str, str]] = [
    # Apple
    ("17.0.0.0/8", "US", "United States", "Cupertino", 37.3230, -122.0322, "Apple Inc.", "AS714", "cloud"),
    # Google / YouTube / GCP
    ("8.8.4.0/24", "US", "United States", "Mountain View", 37.4056, -122.0775, "Google DNS", "AS15169", "cloud"),
    ("8.8.8.0/24", "US", "United States", "Mountain View", 37.4056, -122.0775, "Google DNS", "AS15169", "cloud"),
    ("34.64.0.0/10", "US", "United States", "Council Bluffs", 41.2619, -95.8608, "Google Cloud", "AS396982", "cloud"),
    ("34.128.0.0/10", "US", "United States", "Mountain View", 37.4056, -122.0775, "Google Cloud", "AS396982", "cloud"),
    ("35.184.0.0/13", "US", "United States", "Council Bluffs", 41.2619, -95.8608, "Google Cloud", "AS15169", "cloud"),
    ("35.192.0.0/12", "US", "United States", "The Dalles", 45.5946, -121.1787, "Google Cloud", "AS15169", "cloud"),
    ("35.224.0.0/12", "US", "United States", "Ashburn", 39.0438, -77.4874, "Google Cloud", "AS15169", "cloud"),
    ("64.233.160.0/19", "US", "United States", "Mountain View", 37.4056, -122.0775, "Google LLC", "AS15169", "cloud"),
    ("74.125.0.0/16", "US", "United States", "Mountain View", 37.4056, -122.0775, "Google LLC", "AS15169", "cloud"),
    ("142.250.0.0/15", "US", "United States", "Mountain View", 37.4056, -122.0775, "Google LLC", "AS15169", "cloud"),
    ("172.217.0.0/16", "US", "United States", "Mountain View", 37.4056, -122.0775, "Google LLC", "AS15169", "cloud"),
    ("172.253.0.0/16", "US", "United States", "Mountain View", 37.4056, -122.0775, "Google LLC", "AS15169", "cloud"),
    ("216.58.192.0/19", "US", "United States", "Mountain View", 37.4056, -122.0775, "Google LLC", "AS15169", "cloud"),
    ("216.239.32.0/19", "US", "United States", "Mountain View", 37.4056, -122.0775, "Google LLC", "AS15169", "cloud"),
    ("2607:f8b0::/32", "US", "United States", "Mountain View", 37.4056, -122.0775, "Google LLC", "AS15169", "cloud"),
    # Cloudflare
    ("1.1.1.0/24", "US", "United States", "San Francisco", 37.7749, -122.4194, "Cloudflare DNS", "AS13335", "cloud"),
    ("1.0.0.0/24", "US", "United States", "San Francisco", 37.7749, -122.4194, "Cloudflare DNS", "AS13335", "cloud"),
    ("104.16.0.0/12", "US", "United States", "San Francisco", 37.7749, -122.4194, "Cloudflare CDN", "AS13335", "cloud"),
    ("162.158.0.0/15", "US", "United States", "San Jose", 37.3382, -121.8863, "Cloudflare CDN", "AS13335", "cloud"),
    ("172.64.0.0/13", "US", "United States", "San Francisco", 37.7749, -122.4194, "Cloudflare CDN", "AS13335", "cloud"),
    ("188.114.96.0/20", "NL", "Netherlands", "Amsterdam", 52.3676, 4.9041, "Cloudflare EU", "AS13335", "cloud"),
    ("2606:4700::/32", "US", "United States", "San Francisco", 37.7749, -122.4194, "Cloudflare CDN", "AS13335", "cloud"),
    # GitHub
    ("140.82.112.0/20", "US", "United States", "Ashburn", 39.0438, -77.4874, "GitHub Inc.", "AS36459", "dev"),
    ("185.199.108.0/22", "US", "United States", "San Francisco", 37.7749, -122.4194, "GitHub Pages", "AS54113", "dev"),
    ("192.30.252.0/22", "US", "United States", "San Francisco", 37.7749, -122.4194, "GitHub Inc.", "AS36459", "dev"),
    # Anthropic / OpenAI
    ("160.79.104.0/23", "US", "United States", "San Francisco", 37.7749, -122.4194, "Anthropic PBC", "AS399358", "ai"),
    ("23.98.142.176/28", "US", "United States", "San Francisco", 37.7749, -122.4194, "OpenAI", "AS8075", "ai"),
    # Amazon AWS
    ("3.0.0.0/9", "US", "United States", "Ashburn", 39.0438, -77.4874, "Amazon AWS", "AS16509", "cloud"),
    ("13.32.0.0/15", "US", "United States", "Seattle", 47.6062, -122.3321, "Amazon CloudFront", "AS16509", "cloud"),
    ("13.52.0.0/14", "US", "United States", "San Jose", 37.3382, -121.8863, "Amazon AWS West", "AS16509", "cloud"),
    ("18.128.0.0/9", "US", "United States", "Ashburn", 39.0438, -77.4874, "Amazon AWS", "AS16509", "cloud"),
    ("34.192.0.0/10", "US", "United States", "Ashburn", 39.0438, -77.4874, "Amazon AWS", "AS16509", "cloud"),
    ("35.156.0.0/14", "DE", "Germany", "Frankfurt", 50.1109, 8.6821, "Amazon AWS EU", "AS16509", "cloud"),
    ("44.192.0.0/10", "US", "United States", "Boardman", 45.8399, -119.7006, "Amazon AWS", "AS16509", "cloud"),
    ("52.0.0.0/10", "US", "United States", "Ashburn", 39.0438, -77.4874, "Amazon AWS", "AS16509", "cloud"),
    ("54.64.0.0/11", "JP", "Japan", "Tokyo", 35.6762, 139.6503, "Amazon AWS Tokyo", "AS16509", "cloud"),
    ("54.144.0.0/12", "US", "United States", "Ashburn", 39.0438, -77.4874, "Amazon AWS", "AS16509", "cloud"),
    ("54.160.0.0/11", "US", "United States", "Seattle", 47.6062, -122.3321, "Amazon AWS", "AS16509", "cloud"),
    ("54.192.0.0/12", "US", "United States", "Seattle", 47.6062, -122.3321, "Amazon CloudFront", "AS16509", "cloud"),
    ("99.84.0.0/16", "US", "United States", "Seattle", 47.6062, -122.3321, "Amazon CloudFront", "AS16509", "cloud"),
    # Microsoft Azure
    ("13.64.0.0/11", "US", "United States", "Redmond", 47.6740, -122.1215, "Microsoft Azure", "AS8075", "cloud"),
    ("20.0.0.0/11", "US", "United States", "Boydton", 36.6676, -78.3875, "Microsoft Azure", "AS8075", "cloud"),
    ("20.32.0.0/11", "US", "United States", "San Jose", 37.3382, -121.8863, "Microsoft Azure", "AS8075", "cloud"),
    ("40.64.0.0/10", "US", "United States", "Redmond", 47.6740, -122.1215, "Microsoft Azure", "AS8075", "cloud"),
    ("52.96.0.0/12", "US", "United States", "Redmond", 47.6740, -122.1215, "Microsoft 365", "AS8075", "cloud"),
    ("52.160.0.0/11", "NL", "Netherlands", "Amsterdam", 52.3676, 4.9041, "Microsoft Azure EU", "AS8075", "cloud"),
    ("104.40.0.0/13", "US", "United States", "San Jose", 37.3382, -121.8863, "Microsoft Azure", "AS8075", "cloud"),
    ("2603:1000::/24", "US", "United States", "Redmond", 47.6740, -122.1215, "Microsoft Azure", "AS8075", "cloud"),
    # Fastly
    ("151.101.0.0/16", "US", "United States", "San Francisco", 37.7749, -122.4194, "Fastly CDN", "AS54113", "cloud"),
    ("199.232.0.0/16", "US", "United States", "San Francisco", 37.7749, -122.4194, "Fastly CDN", "AS54113", "cloud"),
    # Akamai
    ("23.0.0.0/12", "US", "United States", "Cambridge", 42.3736, -71.1097, "Akamai Technologies", "AS20940", "cloud"),
    ("23.32.0.0/11", "US", "United States", "Cambridge", 42.3736, -71.1097, "Akamai Technologies", "AS20940", "cloud"),
    ("23.192.0.0/11", "US", "United States", "Cambridge", 42.3736, -71.1097, "Akamai Technologies", "AS20940", "cloud"),
    ("104.64.0.0/10", "US", "United States", "Cambridge", 42.3736, -71.1097, "Akamai Technologies", "AS20940", "cloud"),
    ("184.24.0.0/13", "US", "United States", "Cambridge", 42.3736, -71.1097, "Akamai Technologies", "AS20940", "cloud"),
    # Meta / Facebook / Instagram / WhatsApp
    ("31.13.24.0/21", "IE", "Ireland", "Dublin", 53.3498, -6.2603, "Meta Platforms", "AS32934", "cloud"),
    ("31.13.64.0/18", "US", "United States", "Menlo Park", 37.4530, -122.1817, "Meta Platforms", "AS32934", "cloud"),
    ("157.240.0.0/16", "US", "United States", "Menlo Park", 37.4530, -122.1817, "Meta Platforms", "AS32934", "cloud"),
    ("2a03:2880::/32", "IE", "Ireland", "Dublin", 53.3498, -6.2603, "Meta Platforms", "AS32934", "cloud"),
    # X / Twitter
    ("104.244.40.0/21", "US", "United States", "Sacramento", 38.5816, -121.4944, "X Corp", "AS13414", "cloud"),
    # Telegram
    ("91.108.4.0/22", "NL", "Netherlands", "Amsterdam", 52.3676, 4.9041, "Telegram Messenger", "AS62041", "cloud"),
    ("91.108.56.0/22", "SG", "Singapore", "Singapore", 1.3521, 103.8198, "Telegram Messenger", "AS62041", "cloud"),
    ("149.154.160.0/20", "NL", "Netherlands", "Amsterdam", 52.3676, 4.9041, "Telegram Messenger", "AS62041", "cloud"),
    # Alibaba Cloud
    ("47.74.0.0/15", "SG", "Singapore", "Singapore", 1.3521, 103.8198, "Alibaba Cloud", "AS45102", "cloud"),
    ("47.88.0.0/14", "US", "United States", "San Jose", 37.3382, -121.8863, "Alibaba Cloud US", "AS45102", "cloud"),
    ("47.92.0.0/12", "CN", "China", "Hangzhou", 30.2741, 120.1551, "Alibaba Cloud", "AS37963", "cloud"),
    ("106.11.0.0/16", "CN", "China", "Hangzhou", 30.2741, 120.1551, "Alibaba Group", "AS37963", "cloud"),
    ("120.24.0.0/14", "CN", "China", "Shenzhen", 22.5431, 114.0579, "Alibaba Cloud", "AS37963", "cloud"),
    # Tencent Cloud
    ("43.128.0.0/13", "SG", "Singapore", "Singapore", 1.3521, 103.8198, "Tencent Cloud Intl", "AS132203", "cloud"),
    ("49.51.0.0/16", "US", "United States", "San Jose", 37.3382, -121.8863, "Tencent Cloud US", "AS132203", "cloud"),
    ("119.28.0.0/15", "HK", "Hong Kong", "Hong Kong", 22.3193, 114.1694, "Tencent Cloud", "AS132203", "cloud"),
    ("129.226.0.0/16", "HK", "Hong Kong", "Hong Kong", 22.3193, 114.1694, "Tencent Cloud", "AS132203", "cloud"),
    # ByteDance / TikTok
    ("110.249.128.0/17", "CN", "China", "Beijing", 39.9042, 116.4074, "ByteDance", "AS138699", "cloud"),
    ("130.44.212.0/22", "SG", "Singapore", "Singapore", 1.3521, 103.8198, "ByteDance SG", "AS396986", "cloud"),
    # DigitalOcean / Hetzner / Linode / Oracle / Tailscale
    ("64.225.0.0/16", "US", "United States", "New York", 40.7128, -74.0060, "DigitalOcean", "AS14061", "cloud"),
    ("104.131.0.0/16", "US", "United States", "New York", 40.7128, -74.0060, "DigitalOcean", "AS14061", "cloud"),
    ("138.68.0.0/16", "US", "United States", "San Francisco", 37.7749, -122.4194, "DigitalOcean", "AS14061", "cloud"),
    ("159.65.0.0/16", "GB", "United Kingdom", "London", 51.5074, -0.1278, "DigitalOcean", "AS14061", "cloud"),
    ("65.108.0.0/15", "FI", "Finland", "Helsinki", 60.1699, 24.9384, "Hetzner Online", "AS24940", "cloud"),
    ("95.216.0.0/15", "FI", "Finland", "Helsinki", 60.1699, 24.9384, "Hetzner Online", "AS24940", "cloud"),
    ("135.181.0.0/16", "DE", "Germany", "Falkenstein", 50.4779, 12.3713, "Hetzner Online", "AS24940", "cloud"),
    ("139.162.0.0/16", "JP", "Japan", "Tokyo", 35.6762, 139.6503, "Akamai Linode", "AS63949", "cloud"),
    ("129.146.0.0/16", "US", "United States", "Phoenix", 33.4484, -112.0740, "Oracle Cloud", "AS31898", "cloud"),
    ("100.64.0.0/10", "LOCAL", "Tailscale / CGNAT", "Mesh VPN", 0.0, 0.0, "Tailscale / CGNAT", "CGNAT", "local"),
    # China Telecom / Unicom / Mobile (broad fallback blocks)
    ("114.114.114.0/24", "CN", "China", "Nanjing", 32.0603, 118.7969, "114DNS", "AS4134", "cloud"),
    ("223.5.5.0/24", "CN", "China", "Hangzhou", 30.2741, 120.1551, "AliDNS", "AS37963", "cloud"),
    # Regional RIR broad fallbacks (approximate only; superseded by online cache when enabled)
    ("1.0.0.0/8", "AP", "Asia-Pacific", "APNIC Region", 22.3193, 114.1694, "APNIC", "", "external"),
    ("14.0.0.0/8", "CN", "China", "APNIC Region", 31.2304, 121.4737, "APNIC", "", "external"),
    ("27.0.0.0/8", "JP", "Japan", "Tokyo", 35.6762, 139.6503, "APNIC", "", "external"),
    ("45.0.0.0/8", "US", "United States", "ARIN Region", 37.7749, -122.4194, "ARIN", "", "external"),
    ("66.0.0.0/8", "US", "United States", "ARIN Region", 39.0438, -77.4874, "ARIN", "", "external"),
    ("72.0.0.0/8", "US", "United States", "ARIN Region", 40.7128, -74.0060, "ARIN", "", "external"),
    ("76.0.0.0/8", "US", "United States", "ARIN Region", 37.7749, -122.4194, "ARIN", "", "external"),
    ("80.0.0.0/8", "DE", "Germany", "RIPE Region", 50.1109, 8.6821, "RIPE NCC", "", "external"),
    ("85.0.0.0/8", "GB", "United Kingdom", "London", 51.5074, -0.1278, "RIPE NCC", "", "external"),
    ("91.0.0.0/8", "NL", "Netherlands", "Amsterdam", 52.3676, 4.9041, "RIPE NCC", "", "external"),
    ("103.0.0.0/8", "SG", "Singapore", "Singapore", 1.3521, 103.8198, "APNIC", "", "external"),
    ("116.0.0.0/8", "CN", "China", "Shanghai", 31.2304, 121.4737, "APNIC", "", "external"),
    ("121.0.0.0/8", "KR", "South Korea", "Seoul", 37.5665, 126.9780, "APNIC", "", "external"),
    ("185.0.0.0/8", "DE", "Germany", "Frankfurt", 50.1109, 8.6821, "RIPE NCC", "", "external"),
    ("198.0.0.0/8", "US", "United States", "ARIN Region", 37.7749, -122.4194, "ARIN", "", "external"),
    ("203.0.0.0/8", "AU", "Australia", "Sydney", -33.8688, 151.2093, "APNIC", "", "external"),
]

# Pre-compile networks sorted by prefixlen descending (most specific match wins)
_V4_NETS: list[tuple[ipaddress.IPv4Network, dict[str, Any]]] = []
_V6_NETS: list[tuple[ipaddress.IPv6Network, dict[str, Any]]] = []

for _cidr, _cc, _cn, _city, _lat, _lon, _org, _asn, _cat in _OFFLINE_PREFIXES_RAW:
    _net = ipaddress.ip_network(_cidr, strict=False)
    _rec = {
        "country_code": _cc,
        "country": _cn,
        "city": _city,
        "lat": _lat,
        "lon": _lon,
        "org": _org,
        "asn": _asn,
        "category": _cat,
        "source": "offline",
    }
    if isinstance(_net, ipaddress.IPv4Network):
        _V4_NETS.append((_net, _rec))
    else:
        _V6_NETS.append((_net, _rec))

_V4_NETS.sort(key=lambda item: item[0].prefixlen, reverse=True)
_V6_NETS.sort(key=lambda item: item[0].prefixlen, reverse=True)

_ORG_CATEGORY_HINTS: tuple[tuple[str, str], ...] = (
    ("anthropic", "ai"),
    ("openai", "ai"),
    ("github", "dev"),
    ("gitlab", "dev"),
    ("vercel", "dev"),
    ("npmjs", "dev"),
    ("pypi", "dev"),
    ("google", "cloud"),
    ("apple", "cloud"),
    ("cloudflare", "cloud"),
    ("amazon", "cloud"),
    ("aws", "cloud"),
    ("microsoft", "cloud"),
    ("azure", "cloud"),
    ("fastly", "cloud"),
    ("akamai", "cloud"),
    ("alibaba", "cloud"),
    ("tencent", "cloud"),
    ("meta ", "cloud"),
    ("facebook", "cloud"),
    ("digitalocean", "cloud"),
    ("hetzner", "cloud"),
    ("oracle", "cloud"),
    ("linode", "cloud"),
    ("bytedance", "cloud"),
    ("telegram", "cloud"),
)


def classify_org(org: str, fallback: str = "external") -> str:
    low = (org or "").lower()
    for needle, cat in _ORG_CATEGORY_HINTS:
        if needle in low:
            return cat
    return fallback


def is_local_ip(ip_str: str) -> bool:
    try:
        addr = ipaddress.ip_address(ip_str)
    except ValueError:
        return True
    return bool(
        addr.is_private
        or addr.is_loopback
        or addr.is_link_local
        or addr.is_multicast
        or addr.is_unspecified
        or addr.is_reserved
    )


class GeoResolver:
    """Thread-safe offline-first GeoIP resolver with optional persistent online cache."""

    def __init__(self, cache_file) -> None:
        self._cache_file = cache_file
        self._lock = threading.Lock()
        self._cache: dict[str, dict[str, Any]] = {}
        self._pending: set[str] = set()
        self._failed_until: dict[str, float] = {}
        self._dirty = False
        self._last_flush = 0.0
        self._load_cache()

    def _load_cache(self) -> None:
        try:
            if self._cache_file.is_file():
                raw = json.loads(self._cache_file.read_text(encoding="utf-8"))
                if isinstance(raw, dict):
                    self._cache = raw
        except Exception:
            self._cache = {}

    def _flush_cache(self, force: bool = False) -> None:
        now = time.time()
        if not self._dirty:
            return
        if not force and (now - self._last_flush) < 5.0:
            return
        try:
            # Cap disk cache to 4000 most recent entries
            if len(self._cache) > 4000:
                keys = list(self._cache.keys())[-3500:]
                self._cache = {k: self._cache[k] for k in keys}
            self._cache_file.write_text(
                json.dumps(self._cache, ensure_ascii=False), encoding="utf-8"
            )
            self._dirty = False
            self._last_flush = now
        except Exception:
            pass

    def _offline_lookup(self, ip_str: str) -> dict[str, Any] | None:
        try:
            addr = ipaddress.ip_address(ip_str)
        except ValueError:
            return None
        nets = _V4_NETS if isinstance(addr, ipaddress.IPv4Address) else _V6_NETS
        for net, rec in nets:
            if addr in net:
                return dict(rec)
        return None

    def lookup(self, ip_str: str, home: dict[str, Any], allow_online: bool = True) -> dict[str, Any]:
        if is_local_ip(ip_str):
            return {
                "country_code": "LOCAL",
                "country": "Local Network",
                "city": home.get("label") or "Local",
                "lat": float(home.get("lat", 37.7749)),
                "lon": float(home.get("lon", -122.4194)),
                "org": "Local / LAN",
                "asn": "LOCAL",
                "category": "local",
                "source": "local",
            }

        with self._lock:
            cached = self._cache.get(ip_str)
        if cached:
            return dict(cached)

        offline = self._offline_lookup(ip_str)
        if allow_online:
            self._enqueue_online(ip_str)

        if offline:
            return offline

        return {
            "country_code": "??",
            "country": "Unknown",
            "city": "Unknown",
            "lat": 0.0,
            "lon": 0.0,
            "org": "Unresolved",
            "asn": "",
            "category": "external",
            "source": "unknown",
        }

    def _enqueue_online(self, ip_str: str) -> None:
        now = time.time()
        with self._lock:
            if ip_str in self._cache or ip_str in self._pending:
                return
            if self._failed_until.get(ip_str, 0.0) > now:
                return
            self._pending.add(ip_str)
            if len(self._pending) == 1:
                t = threading.Thread(target=self._batch_worker, daemon=True)
                t.start()

    def _batch_worker(self) -> None:
        # Short coalesce window so multiple IPs from one poll go in a single batch request
        time.sleep(0.15)
        with self._lock:
            batch = list(self._pending)[:80]
            for ip in batch:
                self._pending.discard(ip)
        if not batch:
            return
        try:
            payload = json.dumps(
                [{"query": ip, "fields": "status,query,country,countryCode,city,lat,lon,isp,org,as"} for ip in batch]
            ).encode("utf-8")
            req = urllib.request.Request(
                "http://ip-api.com/batch",
                data=payload,
                headers={"Content-Type": "application/json", "User-Agent": "ihub-net-atlas/0.1"},
                method="POST",
            )
            with urllib.request.urlopen(req, timeout=2.5) as resp:
                rows = json.loads(resp.read().decode("utf-8"))
            if isinstance(rows, list):
                with self._lock:
                    for row in rows:
                        if not isinstance(row, dict) or row.get("status") != "success":
                            continue
                        ip = str(row.get("query") or "")
                        if not ip:
                            continue
                        org = str(row.get("org") or row.get("isp") or "Unknown")
                        as_raw = str(row.get("as") or "")
                        asn = as_raw.split()[0] if as_raw else ""
                        self._cache[ip] = {
                            "country_code": str(row.get("countryCode") or "??"),
                            "country": str(row.get("country") or "Unknown"),
                            "city": str(row.get("city") or row.get("country") or "Unknown"),
                            "lat": float(row.get("lat") or 0.0),
                            "lon": float(row.get("lon") or 0.0),
                            "org": org,
                            "asn": asn,
                            "category": classify_org(org, "external"),
                            "source": "cache",
                        }
                        self._dirty = True
                    self._flush_cache(force=True)
        except Exception:
            retry_at = time.time() + 120.0
            with self._lock:
                for ip in batch:
                    self._failed_until[ip] = retry_at
