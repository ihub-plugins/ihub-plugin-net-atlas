# Net Atlas · ihub Plugin

Live 3D WebGL network globe and local outbound traffic auditor for [ihub](https://github.com/inkandcoin/ihub).

Directly inspects active TCP/UDP sockets (`lsof`) and interface throughput (`netstat -ib` on macOS, `/proc/net/dev` on Linux) on your machine — **no API key required, offline-first**.

## Features

- **Real-time 3D WebGL Globe** (Three.js r169, MIT, bundled offline) with procedural dot-matrix continents, Fresnel atmospheric halo, animated Bezier flight arcs, traveling data packets, pulsing destination beacons, orbit/zoom, click-to-focus, and automatic 2D Canvas fallback.
- **Offline-first GeoIP & ASN**: built-in curated CIDR prefix table for major clouds, CDNs, AI labs, and ISPs, plus optional persistent local GeoIP cache (`~/.ihub/net-atlas-geocache.json`) and a one-click **Offline** mode toggle in the HUD.
- **Process & Security Audit**: filter arcs by process or category (`Cloud`, `AI / Dev`, `Notable`), highlight non-standard ports and unidentified hosts, and inspect reverse DNS + ASN.
- **ihub Native Faces**:
  - **Panel**: `GET /api/plugins/net-atlas/panel`
  - **Wall Card**: live RX/TX sparkline + active connections, regions, notable count, and top processes
  - **HTTP API**: `GET /api/net-atlas/snapshot`, `GET /api/net-atlas/audit`, `GET`/`POST /api/net-atlas/options`
  - **MCP Tools**: `net_atlas_snapshot`, `net_atlas_audit`
  - **CLI**: `ihub net-atlas` (status), `ihub net-atlas audit`, `ihub net-atlas snapshot`

## Install

From a local checkout:

```bash
ihub plugin install /Users/yifeitao/Projects/ihub/ihub-plugin-net-atlas --id net-atlas --force
```

Or once pushed to GitHub:

```bash
ihub plugin install ihub-plugins/ihub-plugin-net-atlas
```

## Verify

```bash
python3 scripts/verify.py
```

## License

MIT. Bundled `panel/three.min.js` (r169) is MIT.
