package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	kit "ihub-plugin-net-atlas/kit"
)

type tzHome struct {
	label string
	lat   float64
	lon   float64
}

var tzHomes = map[string]tzHome{
	"America/Los_Angeles": {"San Francisco, US", 37.7749, -122.4194},
	"America/Vancouver":   {"Vancouver, CA", 49.2827, -123.1207},
	"America/Denver":      {"Denver, US", 39.7392, -104.9903},
	"America/Chicago":     {"Chicago, US", 41.8781, -87.6298},
	"America/New_York":    {"New York, US", 40.7128, -74.0060},
	"America/Toronto":     {"Toronto, CA", 43.6532, -79.3832},
	"Europe/London":       {"London, UK", 51.5074, -0.1278},
	"Europe/Paris":        {"Paris, FR", 48.8566, 2.3522},
	"Europe/Berlin":       {"Frankfurt, DE", 50.1109, 8.6821},
	"Europe/Amsterdam":    {"Amsterdam, NL", 52.3676, 4.9041},
	"Europe/Zurich":       {"Zurich, CH", 47.3769, 8.5417},
	"Asia/Shanghai":       {"Shanghai, CN", 31.2304, 121.4737},
	"Asia/Chongqing":      {"Chengdu, CN", 30.5728, 104.0668},
	"Asia/Hong_Kong":      {"Hong Kong", 22.3193, 114.1694},
	"Asia/Taipei":         {"Taipei", 25.0330, 121.5654},
	"Asia/Tokyo":          {"Tokyo, JP", 35.6762, 139.6503},
	"Asia/Seoul":          {"Seoul, KR", 37.5665, 126.9780},
	"Asia/Singapore":      {"Singapore", 1.3521, 103.8198},
	"Australia/Sydney":    {"Sydney, AU", -33.8688, 151.2093},
}

var fallbackSF = tzHome{"San Francisco, US", 37.7749, -122.4194}

func detectLocalHome() tzHome {
	tzName := strings.TrimSpace(os.Getenv("TZ"))
	if tzName == "" {
		if link, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
			const marker = "zoneinfo/"
			if idx := strings.Index(link, marker); idx >= 0 {
				tzName = link[idx+len(marker):]
			}
		}
	}
	if h, ok := tzHomes[tzName]; ok {
		return h
	}
	_, offsetSec := time.Now().Zone()
	offsetHr := float64(offsetSec) / 3600.0
	switch {
	case offsetHr >= -9.0 && offsetHr <= -7.0:
		return fallbackSF
	case offsetHr >= 7.0 && offsetHr <= 8.5:
		return tzHomes["Asia/Shanghai"]
	case offsetHr > 8.5 && offsetHr <= 10.0:
		return tzHomes["Asia/Tokyo"]
	case offsetHr >= -1.0 && offsetHr <= 2.5:
		return tzHomes["Europe/London"]
	default:
		return fallbackSF
	}
}

func configPath() string {
	return pluginDataPath("net-atlas.json")
}

func geocachePath() string {
	dir := strings.TrimSpace(os.Getenv("IHUB_CACHE_DIR"))
	if dir == "" {
		dir = filepath.Join(kit.ConfigRoot(), "cache", "net-atlas")
	}
	target := filepath.Join(dir, "net-atlas-geocache.json")
	if _, err := os.Stat(target); os.IsNotExist(err) {
		legacy := filepath.Join(kit.ConfigRoot(), "net-atlas-geocache.json")
		if fi, lerr := os.Stat(legacy); lerr == nil && !fi.IsDir() {
			if os.MkdirAll(dir, 0o755) == nil {
				_ = os.Rename(legacy, target)
			}
		}
	}
	return target
}

func defaultOptions() map[string]any {
	home := detectLocalHome()
	return map[string]any{
		"offline_mode":      false,
		"include_local":     false,
		"auto_rotate":       true,
		"refresh_sec":       3,
		"home_label":        home.label,
		"home_lat":          home.lat,
		"home_lon":          home.lon,
		"ignored_processes": []any{},
	}
}

func loadOptions() map[string]any {
	opts := defaultOptions()
	raw, err := os.ReadFile(configPath())
	if err != nil {
		return opts
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return opts
	}
	for k := range opts {
		if v, ok := m[k]; ok && v != nil {
			opts[k] = v
		}
	}
	return opts
}

func pyBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return len(x) > 0
	case float64:
		return x != 0
	case nil:
		return false
	default:
		return true
	}
}

func toInt(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case int:
		return x, true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		return n, err == nil
	default:
		return 0, false
	}
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func pyStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "True"
		}
		return "False"
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

func saveOptions(updates map[string]any) map[string]any {
	opts := loadOptions()
	allowed := defaultOptions()
	for k, val := range updates {
		if _, ok := allowed[k]; !ok {
			continue
		}
		switch k {
		case "offline_mode", "include_local", "auto_rotate":
			opts[k] = pyBool(val)
		case "refresh_sec":
			if n, ok := toInt(val); ok {
				if n < 1 {
					n = 1
				}
				if n > 30 {
					n = 30
				}
				opts[k] = n
			}
		case "home_lat", "home_lon":
			if f, ok := toFloat(val); ok {
				opts[k] = f
			}
		case "home_label":
			s := strings.TrimSpace(pyStr(val))
			r := []rune(s)
			if len(r) > 48 {
				s = string(r[:48])
			}
			if s != "" {
				opts[k] = s
			}
		case "ignored_processes":
			if list, ok := val.([]any); ok {
				out := make([]any, 0, len(list))
				for _, item := range list {
					s := strings.TrimSpace(pyStr(item))
					if s != "" {
						out = append(out, s)
					}
					if len(out) >= 50 {
						break
					}
				}
				opts[k] = out
			}
		}
	}
	if raw, err := json.MarshalIndent(opts, "", "  "); err == nil {
		_ = kit.WriteFileAtomic(configPath(), raw, 0o644)
	}
	return opts
}

func homeFromOpts(opts map[string]any) map[string]any {
	label := pyStr(opts["home_label"])
	if label == "" || label == "None" {
		label = "Local"
	}
	lat, ok := toFloat(opts["home_lat"])
	if !ok || lat == 0 {
		lat = 37.7749
	}
	lon, ok := toFloat(opts["home_lon"])
	if !ok || lon == 0 {
		lon = -122.4194
	}
	return map[string]any{"label": label, "lat": lat, "lon": lon}
}

func hostTheme() string {
	raw, err := os.ReadFile(filepath.Join(kit.ConfigRoot(), "ihub.yaml"))
	if err != nil {
		return "dark"
	}
	for _, line := range strings.Split(string(raw), "\n") {
		text := strings.TrimSpace(strings.SplitN(line, "#", 2)[0])
		if !strings.HasPrefix(text, "theme:") {
			continue
		}
		v := strings.ToLower(strings.Trim(strings.TrimSpace(strings.SplitN(text, ":", 2)[1]), "'\""))
		if v == "light" || v == "dark" {
			return v
		}
	}
	return "dark"
}

func stringListFromOpt(v any) []string {
	out := []string{}
	if list, ok := v.([]any); ok {
		for _, item := range list {
			out = append(out, pyStr(item))
		}
	}
	return out
}

func pluginDataPath(fileName string) string {
	dir := strings.TrimSpace(os.Getenv("IHUB_DATA_DIR"))
	if dir == "" {
		dir = filepath.Join(kit.ConfigRoot(), "data", "net-atlas")
	}
	target := filepath.Join(dir, fileName)
	if _, err := os.Stat(target); os.IsNotExist(err) {
		legacy := filepath.Join(kit.ConfigRoot(), fileName)
		if fi, lerr := os.Stat(legacy); lerr == nil && !fi.IsDir() {
			if os.MkdirAll(filepath.Dir(target), 0o755) == nil {
				_ = os.Rename(legacy, target)
			}
		}
	}
	return target
}
