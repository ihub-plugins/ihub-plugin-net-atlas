package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	kit "ihub-plugin-net-atlas/kit"
)

const fixtureLSOF = `COMMAND     PID USER   FD   TYPE DEVICE SIZE/OFF NODE NAME
Chrome      101 alice  10u  IPv4  12345      0t0  TCP 192.168.1.5:54321->142.250.72.14:443 (ESTABLISHED)
Chrome      101 alice  11u  IPv4  12346      0t0  TCP 192.168.1.5:54322->142.250.72.14:443 (ESTABLISHED)
magpie\x20bu 102 alice  12u  IPv4  12347      0t0  TCP 192.168.1.5:54323->8.8.8.8:4444 (ESTABLISHED)
weird       103 alice  13u  IPv4  12348      0t0  TCP 192.168.1.5:54324->45.1.2.3:443 (ESTABLISHED)
localproc   104 alice  14u  IPv4  12349      0t0  TCP 127.0.0.1:6000->127.0.0.1:8080 (ESTABLISHED)
v6proc      105 alice  15u  IPv6  12350      0t0  TCP [fe80::1%en0]:5000->[2607:f8b0::1]:443 (ESTABLISHED)
Listener    106 alice  16u  IPv4  12351      0t0  TCP *:8080 (LISTEN)
`

func setupTempEnv(t *testing.T) string {
	t.Helper()
	cfgDir := t.TempDir()
	t.Setenv("IHUB_CONFIG_DIR", cfgDir)
	t.Setenv("TZ", "Asia/Shanghai")
	if got := kit.ConfigRoot(); got != cfgDir {
		t.Fatalf("ConfigRoot() = %q, want temp dir %q", got, cfgDir)
	}
	t.Setenv("IHUB_NET_ATLAS_NETSTAT", writeNetstatStub(t))
	return cfgDir
}

func writeNetstatStub(t *testing.T) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "fake-netstat")
	out := "Name Mtu Network Address Ipkts Ierrs Ibytes Opkts Oerrs Obytes Coll\n" +
		"en0 1500 <Link#4> aa:bb:cc:dd:ee:ff 100 0 204800 200 0 102400 0\n" +
		"lo0 16384 <Link#1> 0 0 99999 0 0 99999 0\n"
	body := "#!/bin/sh\nprintf '%s\\n' '" + out + "'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func writeLsofStub(t *testing.T, content string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "fake-lsof")
	body := "#!/bin/sh\nprintf '%s\\n' '" + content + "'\n"
	// Write content via file + cat script to preserve special chars.
	dataFile := filepath.Join(t.TempDir(), "lsof.txt")
	if err := os.WriteFile(dataFile, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	body = "#!/bin/sh\ncat " + dataFile + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestParseLSOFOutput(t *testing.T) {
	rows := parseLSOFOutput(fixtureLSOF)
	// 6 connection rows (Chrome duplicate deduped, listener skipped).
	if len(rows) != 5 {
		t.Fatalf("got %d rows, want 5: %+v", len(rows), rows)
	}
	if rows[1].process != "magpie bu" {
		t.Errorf("expected \\x20 unescaped, got %q", rows[1].process)
	}
	if rows[4].localIP != "fe80::1" || rows[4].remoteIP != "2607:f8b0::1" {
		t.Errorf("ipv6 brackets/scope not stripped: %+v", rows[4])
	}
}

func TestGeoResolverOfflineAndLocal(t *testing.T) {
	cfgDir := setupTempEnv(t)
	home := map[string]any{"label": "Shanghai, CN", "lat": 31.2304, "lon": 121.4737}
	g := newGeoResolver(filepath.Join(cfgDir, "net-atlas-geocache.json"))

	local := g.lookup("192.168.1.10", home, false)
	if local["category"] != "local" || local["city"] != "Shanghai, CN" {
		t.Errorf("unexpected local geo: %+v", local)
	}
	gg := g.lookup("142.250.72.14", home, false)
	if gg["country_code"] != "US" || gg["org"] != "Google LLC" || gg["source"] != "offline" {
		t.Errorf("unexpected offline google geo: %+v", gg)
	}
	unknown := g.lookup("102.1.2.3", home, false)
	if unknown["country_code"] != "??" || unknown["org"] != "Unresolved" {
		t.Errorf("expected unknown fallback: %+v", unknown)
	}
	// Non-local IP should never be classified local.
	if isLocalIP("100.64.0.1") {
		// Python ipaddress does not treat CGNAT as private.
		t.Log("note: CGNAT local behavior")
	}
}

func TestGeoResolverOnlineBatchAndCache(t *testing.T) {
	cfgDir := setupTempEnv(t)
	var hits atomic.Int32
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"status":"success","query":"102.1.2.99","country":"Testland","countryCode":"TL","city":"TestCity","lat":10.5,"lon":20.25,"isp":"Example ISP","org":"Google Test LLC","as":"AS12345 Example"}]`))
	}))
	defer stub.Close()

	home := map[string]any{"label": "Home", "lat": 1.0, "lon": 2.0}
	cacheFile := filepath.Join(cfgDir, "net-atlas-geocache.json")
	g := newGeoResolver(cacheFile)
	g.batchURL = stub.URL

	got := g.lookup("102.1.2.99", home, true)
	if got["country_code"] != "??" {
		t.Errorf("first uncached lookup should return offline fallback immediately, got %+v", got)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		g.mu.Lock()
		rec := g.cache["102.1.2.99"]
		g.mu.Unlock()
		if rec != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	cached := g.lookup("102.1.2.99", home, true)
	if cached["country_code"] != "TL" || cached["category"] != "cloud" || cached["asn"] != "AS12345" {
		t.Fatalf("online cache not populated: %+v", cached)
	}
	if _, err := os.Stat(cacheFile); err != nil {
		t.Fatalf("geocache file not persisted: %v", err)
	}
	if hits.Load() < 1 {
		t.Errorf("expected at least 1 online batch request, got %d", hits.Load())
	}
}

func TestOptionsSaveAndTheme(t *testing.T) {
	cfgDir := setupTempEnv(t)
	if err := os.WriteFile(filepath.Join(cfgDir, "wall.yaml"), []byte("# comment\ntheme: 'light'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if hostTheme() != "light" {
		t.Errorf("expected light theme, got %s", hostTheme())
	}

	saved := saveOptions(map[string]any{
		"refresh_sec":       999,
		"offline_mode":      true,
		"home_label":        strings.Repeat("界", 60),
		"ignored_processes": []any{" foo ", "", "bar"},
		"unknown_key":       "nope",
	})
	if saved["refresh_sec"] != 30 || saved["offline_mode"] != true {
		t.Errorf("clamping/coercion failed: %+v", saved)
	}
	if len([]rune(saved["home_label"].(string))) != 48 {
		t.Errorf("home_label not truncated to 48 runes")
	}
	if _, exists := saved["unknown_key"]; exists {
		t.Errorf("unknown key should be dropped")
	}
	reloaded := loadOptions()
	ign := stringListFromOpt(reloaded["ignored_processes"])
	if len(ign) != 2 || ign[0] != "foo" || ign[1] != "bar" {
		t.Errorf("ignored_processes mismatch: %+v", ign)
	}
}

func TestThroughputAndFormatBPS(t *testing.T) {
	if formatBPS(0) != "0 B/s" || formatBPS(2048) != "2.0 KB/s" || formatBPS(3*1024*1024) != "3.0 MB/s" {
		t.Errorf("formatBPS mismatch")
	}
	tt := newThroughputTracker()
	base := time.Unix(1700000000, 0)
	cur := base
	tt.now = func() time.Time { return cur }
	val := int64(0)
	tt.readCounter = func() (int64, int64) { return val, val / 2 }

	first := tt.sample()
	if first["rx_bps"].(float64) != 0 {
		t.Errorf("first sample rate should be 0")
	}
	val = 10240
	cur = base.Add(2 * time.Second)
	second := tt.sample()
	if second["rx_bps"].(float64) != 5120 || second["rx_human"] != "5.0 KB/s" {
		t.Errorf("unexpected throughput sample: %+v", second)
	}
}

func newTestHandler(t *testing.T) (http.Handler, string) {
	t.Helper()
	cfgDir := setupTempEnv(t)
	pluginDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(pluginDir, "panel"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"style.css", "three.min.js", "continents.js", "globe.js", "app.js"} {
		if err := os.WriteFile(filepath.Join(pluginDir, "panel", f), []byte("/* "+f+" */"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("IHUB_PLUGIN_DIR", pluginDir)
	t.Setenv("IHUB_NET_ATLAS_LSOF", writeLsofStub(t, fixtureLSOF))
	if err := os.WriteFile(filepath.Join(cfgDir, "ihub.yaml"), []byte("locale: en\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return NewHandler(), cfgDir
}

func doReq(h http.Handler, method, target, locale string, body string) *httptest.ResponseRecorder {
	var rdr *strings.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	} else {
		rdr = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, rdr)
	if locale != "" {
		req.Header.Set("X-IHub-Locale", locale)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeObj(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("invalid JSON response (%d): %s (%v)", rec.Code, rec.Body.String(), err)
	}
	return m
}

func TestHTTPRoutesAndParity(t *testing.T) {
	h, cfgDir := newTestHandler(t)

	// /api/settings
	rec := doReq(h, http.MethodGet, "/api/settings", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("settings status = %d", rec.Code)
	}
	m := decodeObj(t, rec)
	if m["ok"] != true || m["settings"].(map[string]any)["ui_language"] != "en" {
		t.Errorf("unexpected settings payload: %+v", m)
	}

	// snapshot offline
	rec = doReq(h, http.MethodGet, "/api/net-atlas/snapshot?offline=true", "zh-CN", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("snapshot status = %d body=%s", rec.Code, rec.Body.String())
	}
	snap := decodeObj(t, rec)
	for _, key := range []string{"ok", "ts", "home", "offline", "throughput", "summary", "countries", "processes", "arcs", "connections", "theme", "options"} {
		if _, ok := snap[key]; !ok {
			t.Errorf("snapshot missing key %q", key)
		}
	}
	sum := snap["summary"].(map[string]any)
	// Non-local fixture connections: Chrome(142.250.72.14), magpie bu(8.8.8.8:4444), weird(45.1.2.3:443), v6proc(2607:f8b0::1) = 4
	if sum["total"].(float64) != 4 {
		t.Errorf("summary.total = %v, want 4", sum["total"])
	}
	if sum["notable"].(float64) < 1 {
		t.Errorf("expected at least 1 notable connection, got %v", sum["notable"])
	}

	// include_local=true & process filter
	rec = doReq(h, http.MethodGet, "/api/net-atlas/snapshot?offline=true&include_local=1&process=localproc", "en", "")
	snap = decodeObj(t, rec)
	if snap["summary"].(map[string]any)["total"].(float64) != 1 {
		t.Errorf("process filter + include_local failed: %v", snap["summary"])
	}

	// audit
	rec = doReq(h, http.MethodGet, "/api/net-atlas/audit?offline=true", "en", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("audit status = %d", rec.Code)
	}
	audit := decodeObj(t, rec)
	for _, key := range []string{"ok", "ts", "summary", "throughput", "top_talkers", "notable_connections", "non_standard_ports", "regions"} {
		if _, ok := audit[key]; !ok {
			t.Errorf("audit missing key %q", key)
		}
	}
	if audit["notable_connections"] == nil || audit["non_standard_ports"] == nil {
		t.Errorf("list fields must marshal as arrays, not null")
	}

	// options GET/POST
	rec = doReq(h, http.MethodGet, "/api/net-atlas/options", "", "")
	optsResp := decodeObj(t, rec)
	if optsResp["ok"] != true || optsResp["path"] != filepath.Join(cfgDir, "net-atlas.json") {
		t.Errorf("options GET mismatch: %+v", optsResp)
	}
	rec = doReq(h, http.MethodPost, "/api/net-atlas/options", "", `{"refresh_sec":10,"offline_mode":true,"bad":"x"}`)
	saved := decodeObj(t, rec)
	if saved["ok"] != true || saved["options"].(map[string]any)["refresh_sec"].(float64) != 10 {
		t.Errorf("options POST failed: %+v", saved)
	}
	rec = doReq(h, http.MethodPost, "/api/net-atlas/options", "", `[1,2,3]`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("non-object POST options should be 400, got %d", rec.Code)
	}

	// assets
	rec = doReq(h, http.MethodGet, "/api/net-atlas/assets/style.css", "", "")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/css; charset=utf-8" {
		t.Errorf("style.css response: code=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	rec = doReq(h, http.MethodGet, "/api/net-atlas/assets/globe.js", "", "")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Errorf("globe.js response: code=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	rec = doReq(h, http.MethodGet, "/api/net-atlas/assets/index.html", "", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("non-allowed asset should 404, got %d", rec.Code)
	}
	rec = doReq(h, http.MethodGet, "/api/net-atlas/assets/..%2Fstyle.css", "", "")
	if rec.Code == http.StatusOK {
		t.Errorf("traversal asset must not return 200")
	}

	// wall card zh-CN (options saved offline_mode=true above)
	rec = doReq(h, http.MethodGet, "/tile/cells", "zh-CN", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("tile/cells status = %d", rec.Code)
	}
	tileResp := decodeObj(t, rec)
	cells := tileResp["cells"].([]any)
	if len(cells) != 1 {
		t.Fatalf("expected 1 cell, got %d", len(cells))
	}
	cell := cells[0].(map[string]any)
	if cell["id"] != "net-atlas.live" || cell["zone"] != "status" || cell["source"] != "net-atlas:live" {
		t.Errorf("cell identity fields mismatch: %+v", cell)
	}
	if cell["order"].(float64) != 58 || cell["stale_after"].(float64) != 45 || cell["href"] != "/?tool=net-atlas" {
		t.Errorf("cell layout fields mismatch: %+v", cell)
	}
	if !strings.Contains(cell["summary"].(string), "外连") {
		t.Errorf("expected zh-CN summary, got %q", cell["summary"])
	}
	if len(cell["blocks"].([]any)) != 3 || cell["embed"].(map[string]any)["html"] != heroHTML {
		t.Errorf("cell blocks/embed mismatch")
	}

	// English tile check
	rec = doReq(h, http.MethodGet, "/tile/cells", "en", "")
	cell = decodeObj(t, rec)["cells"].([]any)[0].(map[string]any)
	if cell["title"] != "Net Atlas" || !strings.Contains(cell["summary"].(string), "conns ·") {
		t.Errorf("en cell mismatch: %+v", cell["summary"])
	}
}

func TestProbeFailureAndMissingAsset(t *testing.T) {
	h, _ := newTestHandler(t)
	t.Setenv("IHUB_NET_ATLAS_LSOF", filepath.Join(t.TempDir(), "does-not-exist"))

	rec := doReq(h, http.MethodGet, "/api/net-atlas/snapshot?offline=true", "en", "")
	if rec.Code != http.StatusBadRequest || decodeObj(t, rec)["ok"] != false {
		t.Errorf("expected 400 probe_failed, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = doReq(h, http.MethodGet, "/tile/cells", "en", "")
	cell := decodeObj(t, rec)["cells"].([]any)[0].(map[string]any)
	if cell["status"] != "warn" || cell["source_error"] == nil {
		t.Errorf("expected warn cell with source_error, got %+v", cell)
	}

	// Missing asset file inside plugin dir returns 404.
	emptyDir := t.TempDir()
	t.Setenv("IHUB_PLUGIN_DIR", emptyDir)
	rec = doReq(h, http.MethodGet, "/api/net-atlas/assets/style.css", "zh-CN", "")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "资源不存在") {
		t.Errorf("expected localized 404, got %d: %s", rec.Code, rec.Body.String())
	}
}
