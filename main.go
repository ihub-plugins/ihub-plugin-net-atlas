package main

import (
	"encoding/json"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	kit "ihub-plugin-net-atlas/kit"
)

var allowedAssets = map[string]bool{
	"style.css":     true,
	"three.min.js":  true,
	"continents.js": true,
	"globe.js":      true,
	"app.js":        true,
}

var assetTypes = map[string]string{
	".js":   "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".svg":  "image/svg+xml",
	".html": "text/html; charset=utf-8",
}

func pluginDir() string {
	dir := strings.TrimSpace(os.Getenv("IHUB_PLUGIN_DIR"))
	if dir == "" {
		return "."
	}
	return dir
}

func parseBoolQuery(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

type atlasServer struct {
	probe *netProbe
}

func newAtlasServer() *atlasServer {
	geo := newGeoResolver(geocachePath())
	return &atlasServer{probe: newNetProbe(geo)}
}

func (s *atlasServer) getSnapshot(includeLocal bool, process string, offline bool) (map[string]any, error) {
	opts := loadOptions()
	useOffline := offline || pyBool(opts["offline_mode"])
	useLocal := includeLocal || pyBool(opts["include_local"])
	snap, err := s.probe.snapshot(
		homeFromOpts(opts), useLocal, process, useOffline, stringListFromOpt(opts["ignored_processes"]),
	)
	if err != nil {
		return nil, err
	}
	snap["theme"] = hostTheme()
	snap["options"] = opts
	return snap, nil
}

func (s *atlasServer) tileCell(locale string) kit.Cell {
	cell := kit.Cell{
		ID:         "net-atlas.live",
		Title:      tr(locale, "tile.title", nil),
		Status:     "ok",
		Href:       "/?tool=net-atlas",
		Zone:       "status",
		Order:      58,
		StaleAfter: 45,
		Source:     "net-atlas:live",
		UpdatedAt:  time.Now().Unix(),
	}
	snap, err := s.getSnapshot(false, "", false)
	if err != nil {
		msg := tr(locale, "err.probe_failed", map[string]any{"reason": err.Error()})
		cell.Status = "warn"
		cell.Summary = clipText(msg, 80)
		cell.SourceError = &kit.SourceError{Message: msg}
		return cell
	}

	sum := snap["summary"].(map[string]any)
	tp := snap["throughput"].(map[string]any)
	procs := snap["processes"].([]map[string]any)
	total := mapInt(sum, "total")
	countryN := mapInt(sum, "countries")
	notableN := mapInt(sum, "notable")
	rxHuman := mapStr(tp, "rx_human")
	txHuman := mapStr(tp, "tx_human")

	summary := tr(locale, "tile.empty", nil)
	if total != 0 {
		summary = tr(locale, "tile.summary", map[string]any{
			"conns": total, "countries": countryN, "rx": rxHuman, "tx": txHuman,
		})
	}
	if notableN > 0 {
		cell.Status = "warn"
	}

	detail := make([]kit.DetailItem, 0, 4)
	for _, p := range firstN(procs, 4) {
		countries := toStrSlice(p["countries"])
		region := strings.Join(firstN(countries, 2), ",")
		if region == "" {
			region = "NET"
		}
		detail = append(detail, kit.DetailItem{Text: tr(locale, "tile.detail.row", map[string]any{
			"proc": clipText(mapStr(p, "process"), 22), "conns": mapInt(p, "count"), "region": region,
		})})
	}

	heroItems := make([]map[string]any, 0, 3)
	for _, p := range firstN(procs, 3) {
		countries := toStrSlice(p["countries"])
		region := "NET"
		if len(countries) > 0 {
			region = countries[0]
		}
		heroItems = append(heroItems, map[string]any{
			"proc":    clipText(mapStr(p, "process"), 20),
			"count":   mapInt(p, "count"),
			"notable": mapInt(p, "notable") > 0,
			"region":  region,
		})
	}

	history := tp["history"].([]map[string]any)
	lastHist := make([]map[string]any, 0, 24)
	if len(history) > 24 {
		lastHist = append(lastHist, history[len(history)-24:]...)
	} else {
		lastHist = append(lastHist, history...)
	}

	cell.Summary = clipText(summary, 80)
	cell.Detail = detail
	cell.Blocks = []kit.Block{
		{Label: tr(locale, "tile.block.conns", nil), Value: strconv.Itoa(total)},
		{Label: tr(locale, "tile.block.countries", nil), Value: strconv.Itoa(countryN)},
		{Label: tr(locale, "tile.block.notable", nil), Value: strconv.Itoa(notableN)},
	}
	cell.Embed = &kit.CellEmbed{
		HTML: heroHTML,
		Data: map[string]any{
			"conns":   total,
			"regions": countryN,
			"notable": notableN,
			"rate":    "↓" + rxHuman + " ↑" + txHuman,
			"history": lastHist,
			"items":   heroItems,
			"labels": map[string]any{
				"conns":   tr(locale, "hero.conns", nil),
				"regions": tr(locale, "hero.regions", nil),
				"notable": tr(locale, "hero.notable", nil),
				"quiet":   tr(locale, "hero.quiet", nil),
			},
		},
	}
	return cell
}

func toStrSlice(v any) []string {
	switch xs := v.(type) {
	case []string:
		return xs
	case []any:
		out := make([]string, 0, len(xs))
		for _, x := range xs {
			out = append(out, pyStr(x))
		}
		return out
	default:
		return []string{}
	}
}

// NewHandler builds the plugin HTTP handler with fresh per-instance caches/probers.
func NewHandler() http.Handler {
	srv := newAtlasServer()
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		kit.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"settings": map[string]any{"ui_language": kit.ConfiguredLocale()},
		})
	})

	mux.HandleFunc("GET /tile/cells", func(w http.ResponseWriter, r *http.Request) {
		cell := srv.tileCell(kit.Locale(r))
		kit.WriteJSON(w, http.StatusOK, map[string]any{"cells": []kit.Cell{cell}})
	})

	mux.HandleFunc("GET /api/net-atlas/snapshot", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		snap, err := srv.getSnapshot(
			parseBoolQuery(q.Get("include_local")), q.Get("process"), parseBoolQuery(q.Get("offline")),
		)
		if err != nil {
			kit.WriteJSON(w, http.StatusBadRequest, map[string]any{
				"ok": false, "error": tr(kit.Locale(r), "err.probe_failed", map[string]any{"reason": err.Error()}),
			})
			return
		}
		kit.WriteJSON(w, http.StatusOK, snap)
	})

	mux.HandleFunc("GET /api/net-atlas/audit", func(w http.ResponseWriter, r *http.Request) {
		offlineParam := parseBoolQuery(r.URL.Query().Get("offline"))
		opts := loadOptions()
		useOffline := offlineParam || pyBool(opts["offline_mode"])
		rep, err := srv.probe.audit(homeFromOpts(opts), useOffline)
		if err != nil {
			kit.WriteJSON(w, http.StatusBadRequest, map[string]any{
				"ok": false, "error": tr(kit.Locale(r), "err.probe_failed", map[string]any{"reason": err.Error()}),
			})
			return
		}
		kit.WriteJSON(w, http.StatusOK, rep)
	})

	mux.HandleFunc("GET /api/net-atlas/options", func(w http.ResponseWriter, r *http.Request) {
		kit.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"options": loadOptions(),
			"theme":   hostTheme(),
			"path":    configPath(),
		})
	})

	mux.HandleFunc("POST /api/net-atlas/options", func(w http.ResponseWriter, r *http.Request) {
		locale := kit.Locale(r)
		var body any
		dec := json.NewDecoder(io.LimitReader(r.Body, 512*1024))
		if err := dec.Decode(&body); err != nil {
			kit.WriteJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": tr(locale, "err.bad_options", nil)})
			return
		}
		payload, ok := body.(map[string]any)
		if !ok {
			kit.WriteJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": tr(locale, "err.bad_options", nil)})
			return
		}
		saved := saveOptions(payload)
		kit.WriteJSON(w, http.StatusOK, map[string]any{
			"ok": true, "options": saved, "path": configPath(),
		})
	})

	mux.HandleFunc("GET /api/net-atlas/assets/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		locale := kit.Locale(r)
		if name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") || !allowedAssets[name] {
			kit.WriteJSON(w, http.StatusNotFound, map[string]any{
				"ok": false, "error": tr(locale, "err.not_found", map[string]any{"name": name}),
			})
			return
		}
		target := filepath.Join(pluginDir(), "panel", name)
		data, err := os.ReadFile(target)
		if err != nil {
			kit.WriteJSON(w, http.StatusNotFound, map[string]any{
				"ok": false, "error": tr(locale, "err.not_found", map[string]any{"name": name}),
			})
			return
		}
		ext := strings.ToLower(filepath.Ext(target))
		media := assetTypes[ext]
		if media == "" {
			media = mime.TypeByExtension(ext)
		}
		if media == "" {
			media = "application/octet-stream"
		}
		w.Header().Set("Content-Type", media)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	})

	return mux
}

func main() {
	if err := kit.Run("net-atlas", NewHandler()); err != nil {
		log.Fatal(err)
	}
}
