package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	kit "ihub-plugin-net-atlas/kit"
)

type offlinePrefixRow struct {
	cidr, cc, country, city string
	lat, lon                float64
	org, asn, category      string
}

type compiledPrefix struct {
	net netip.Prefix
	rec map[string]any
}

var offlineNets []compiledPrefix

func init() {
	for _, row := range offlinePrefixRows {
		p, err := netip.ParsePrefix(row.cidr)
		if err != nil {
			continue
		}
		offlineNets = append(offlineNets, compiledPrefix{
			net: p.Masked(),
			rec: map[string]any{
				"country_code": row.cc,
				"country":      row.country,
				"city":         row.city,
				"lat":          row.lat,
				"lon":          row.lon,
				"org":          row.org,
				"asn":          row.asn,
				"category":     row.category,
				"source":       "offline",
			},
		})
	}
	sort.SliceStable(offlineNets, func(i, j int) bool {
		return offlineNets[i].net.Bits() > offlineNets[j].net.Bits()
	})
}

func classifyOrg(org, fallback string) string {
	low := strings.ToLower(org)
	for _, pair := range orgCategoryHints {
		if strings.Contains(low, pair[0]) {
			return pair[1]
		}
	}
	return fallback
}

func isLocalIP(ipStr string) bool {
	addr, err := netip.ParseAddr(ipStr)
	if err != nil {
		return true
	}
	return addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() ||
		addr.IsMulticast() || addr.IsUnspecified() || addr.IsLinkLocalMulticast()
}

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

type geoResolver struct {
	cacheFile string
	mu        sync.Mutex
	cache     map[string]map[string]any
	pending   map[string]bool
	failedFor map[string]time.Time
	dirty     bool
	lastFlush time.Time
	batchURL  string
	client    *http.Client
}

func newGeoResolver(cacheFile string) *geoResolver {
	g := &geoResolver{
		cacheFile: cacheFile,
		cache:     map[string]map[string]any{},
		pending:   map[string]bool{},
		failedFor: map[string]time.Time{},
		batchURL:  "http://ip-api.com/batch",
		client:    &http.Client{Timeout: 2500 * time.Millisecond},
	}
	if raw, err := os.ReadFile(cacheFile); err == nil {
		var m map[string]map[string]any
		if json.Unmarshal(raw, &m) == nil && m != nil {
			g.cache = m
		}
	}
	return g
}

func (g *geoResolver) flushCache(force bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.dirty {
		return
	}
	now := time.Now()
	if !force && now.Sub(g.lastFlush) < 5*time.Second {
		return
	}
	if len(g.cache) > 4000 {
		keys := make([]string, 0, len(g.cache))
		for k := range g.cache {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		trimmed := make(map[string]map[string]any, 3500)
		for _, k := range keys[len(keys)-3500:] {
			trimmed[k] = g.cache[k]
		}
		g.cache = trimmed
	}
	if raw, err := json.Marshal(g.cache); err == nil {
		if kit.WriteFileAtomic(g.cacheFile, raw, 0o644) == nil {
			g.dirty = false
			g.lastFlush = now
		}
	}
}

func (g *geoResolver) offlineLookup(ipStr string) map[string]any {
	addr, err := netip.ParseAddr(ipStr)
	if err != nil {
		return nil
	}
	addr = addr.WithZone("")
	for _, item := range offlineNets {
		if item.net.Contains(addr) {
			return cloneMap(item.rec)
		}
	}
	return nil
}

func (g *geoResolver) lookup(ipStr string, home map[string]any, allowOnline bool) map[string]any {
	if isLocalIP(ipStr) {
		lat, _ := toFloat(home["lat"])
		lon, _ := toFloat(home["lon"])
		city, _ := home["label"].(string)
		if city == "" {
			city = "Local"
		}
		return map[string]any{
			"country_code": "LOCAL",
			"country":      "Local Network",
			"city":         city,
			"lat":          lat,
			"lon":          lon,
			"org":          "Local / LAN",
			"asn":          "LOCAL",
			"category":     "local",
			"source":       "local",
		}
	}

	g.mu.Lock()
	cached := g.cache[ipStr]
	g.mu.Unlock()
	if cached != nil {
		return cloneMap(cached)
	}

	offline := g.offlineLookup(ipStr)
	if allowOnline {
		g.enqueueOnline(ipStr)
	}
	if offline != nil {
		return offline
	}

	return map[string]any{
		"country_code": "??",
		"country":      "Unknown",
		"city":         "Unknown",
		"lat":          0.0,
		"lon":          0.0,
		"org":          "Unresolved",
		"asn":          "",
		"category":     "external",
		"source":       "unknown",
	}
}

func (g *geoResolver) enqueueOnline(ipStr string) {
	now := time.Now()
	g.mu.Lock()
	if _, ok := g.cache[ipStr]; ok || g.pending[ipStr] || g.failedFor[ipStr].After(now) {
		g.mu.Unlock()
		return
	}
	g.pending[ipStr] = true
	startWorker := len(g.pending) == 1
	g.mu.Unlock()
	if startWorker {
		go g.batchWorker()
	}
}

func (g *geoResolver) batchWorker() {
	time.Sleep(150 * time.Millisecond)
	g.mu.Lock()
	batch := make([]string, 0, 80)
	for ip := range g.pending {
		if len(batch) >= 80 {
			break
		}
		batch = append(batch, ip)
	}
	for _, ip := range batch {
		delete(g.pending, ip)
	}
	g.mu.Unlock()
	if len(batch) == 0 {
		return
	}

	queries := make([]map[string]string, 0, len(batch))
	for _, ip := range batch {
		queries = append(queries, map[string]string{
			"query": ip, "fields": "status,query,country,countryCode,city,lat,lon,isp,org,as",
		})
	}
	payload, _ := json.Marshal(queries)
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.batchURL, bytes.NewReader(payload))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "ihub-net-atlas/0.1")
	resp, err := g.client.Do(req)
	if err != nil {
		g.markFailed(batch)
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		g.markFailed(batch)
		return
	}
	var rows []map[string]any
	if json.Unmarshal(body, &rows) != nil {
		g.markFailed(batch)
		return
	}

	g.mu.Lock()
	for _, row := range rows {
		if row["status"] != "success" {
			continue
		}
		ip := pyStr(row["query"])
		if ip == "" || ip == "None" {
			continue
		}
		org := pyStr(row["org"])
		if org == "" || org == "None" {
			org = pyStr(row["isp"])
		}
		if org == "" || org == "None" {
			org = "Unknown"
		}
		asRaw := strings.TrimSpace(pyStr(row["as"]))
		asn := ""
		if asRaw != "" && asRaw != "None" {
			asn = strings.Fields(asRaw)[0]
		}
		lat, _ := toFloat(row["lat"])
		lon, _ := toFloat(row["lon"])
		cc := pyStr(row["countryCode"])
		if cc == "" || cc == "None" {
			cc = "??"
		}
		country := pyStr(row["country"])
		if country == "" || country == "None" {
			country = "Unknown"
		}
		city := pyStr(row["city"])
		if city == "" || city == "None" {
			city = country
		}
		g.cache[ip] = map[string]any{
			"country_code": cc,
			"country":      country,
			"city":         city,
			"lat":          lat,
			"lon":          lon,
			"org":          org,
			"asn":          asn,
			"category":     classifyOrg(org, "external"),
			"source":       "cache",
		}
		g.dirty = true
	}
	g.mu.Unlock()
	g.flushCache(true)
}

func (g *geoResolver) markFailed(batch []string) {
	g.mu.Lock()
	retryAt := time.Now().Add(120 * time.Second)
	for _, ip := range batch {
		g.failedFor[ip] = retryAt
	}
	g.mu.Unlock()
}
