package main

import (
	"context"
	"errors"
	"math"
	"net"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var commonPorts = map[int]bool{
	22: true, 53: true, 80: true, 123: true, 143: true, 443: true, 465: true, 587: true, 853: true,
	993: true, 995: true, 1194: true, 3478: true, 3479: true, 5222: true, 5223: true, 5228: true,
	7844: true, 8080: true, 8443: true, 9418: true,
}

var connRE = regexp.MustCompile(`^(\[[^\]]+\]|[^:\s]+):(\d+|\*)->(\[[^\]]+\]|[^:\s]+):(\d+|\*)(?:\s+\(([^)]+)\))?$`)

func formatBPS(bps float64) string {
	val := math.Max(0, bps)
	switch {
	case val < 1024:
		return strconv.Itoa(int(val)) + " B/s"
	case val < 1024*1024:
		return strconv.FormatFloat(val/1024, 'f', 1, 64) + " KB/s"
	case val < 1024*1024*1024:
		return strconv.FormatFloat(val/(1024*1024), 'f', 1, 64) + " MB/s"
	default:
		return strconv.FormatFloat(val/(1024*1024*1024), 'f', 2, 64) + " GB/s"
	}
}

func stripBrackets(host string) string {
	h := strings.TrimSpace(host)
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	if idx := strings.Index(h, "%"); idx >= 0 {
		h = h[:idx]
	}
	return h
}

func splitNFields(line string, n int) []string {
	out := make([]string, 0, n)
	i := 0
	for i < len(line) && len(out) < n {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i >= len(line) {
			break
		}
		if len(out) == n-1 {
			// Last field: Python split(None, n) strips trailing whitespace.
			rest := strings.TrimRight(line[i:], " \t\r\n")
			out = append(out, rest)
			return out
		}
		start := i
		for i < len(line) && line[i] != ' ' && line[i] != '\t' {
			i++
		}
		out = append(out, line[start:i])
	}
	return out
}

type throughputTracker struct {
	mu          sync.Mutex
	prevTS      float64
	prevRX      int64
	prevTX      int64
	rxBPS       float64
	txBPS       float64
	history     []map[string]any
	readCounter func() (int64, int64)
	now         func() time.Time
}

func newThroughputTracker() *throughputTracker {
	t := &throughputTracker{
		history:     make([]map[string]any, 0, 48),
		readCounter: readInterfaceCounters,
		now:         time.Now,
	}
	return t
}

func readInterfaceCounters() (int64, int64) {
	if runtime.GOOS == "darwin" {
		bin := os.Getenv("IHUB_NET_ATLAS_NETSTAT")
		if bin == "" {
			bin = "netstat"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		// -n disables reverse DNS lookups so sampling never blocks on network DNS.
		out, err := exec.CommandContext(ctx, bin, "-n", "-ib").Output()
		if err != nil {
			return 0, 0
		}
		lines := strings.Split(string(out), "\n")
		seen := map[string]bool{}
		var rxTotal, txTotal int64
		for _, line := range lines[1:] {
			parts := strings.Fields(line)
			if len(parts) < 10 {
				continue
			}
			name := strings.TrimRight(parts[0], "*")
			if strings.HasPrefix(name, "lo") || seen[name] {
				continue
			}
			if !strings.Contains(parts[2], "<Link#") {
				continue
			}
			seen[name] = true
			ibIdx, obIdx := 5, 8
			if len(parts) >= 11 {
				ibIdx, obIdx = 6, 9
			}
			ib, err1 := strconv.ParseInt(parts[ibIdx], 10, 64)
			ob, err2 := strconv.ParseInt(parts[obIdx], 10, 64)
			if err1 != nil || err2 != nil {
				continue
			}
			rxTotal += ib
			txTotal += ob
		}
		return rxTotal, txTotal
	}

	raw, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return 0, 0
	}
	var rxTotal, txTotal int64
	lines := strings.Split(string(raw), "\n")
	for i := 2; i < len(lines); i++ {
		idx := strings.Index(lines[i], ":")
		if idx < 0 {
			continue
		}
		iface := strings.TrimSpace(lines[i][:idx])
		if strings.HasPrefix(iface, "lo") {
			continue
		}
		cols := strings.Fields(lines[i][idx+1:])
		if len(cols) >= 9 {
			rx, e1 := strconv.ParseInt(cols[0], 10, 64)
			tx, e2 := strconv.ParseInt(cols[8], 10, 64)
			if e1 == nil && e2 == nil {
				rxTotal += rx
				txTotal += tx
			}
		}
	}
	return rxTotal, txTotal
}

func (t *throughputTracker) sample() map[string]any {
	now := float64(t.now().UnixNano()) / 1e9
	rx, tx := t.readCounter()

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.prevTS > 0 && now > t.prevTS && rx >= t.prevRX && tx >= t.prevTX {
		dt := now - t.prevTS
		t.rxBPS = float64(rx-t.prevRX) / dt
		t.txBPS = float64(tx-t.prevTX) / dt
	}
	t.prevTS = now
	t.prevRX = rx
	t.prevTX = tx
	t.history = append(t.history, map[string]any{
		"ts": int64(now * 1000),
		"rx": math.RoundToEven(t.rxBPS*10) / 10,
		"tx": math.RoundToEven(t.txBPS*10) / 10,
	})
	if len(t.history) > 48 {
		t.history = t.history[len(t.history)-48:]
	}
	histCopy := make([]map[string]any, len(t.history))
	copy(histCopy, t.history)
	return map[string]any{
		"rx_bps":   math.RoundToEven(t.rxBPS*10) / 10,
		"tx_bps":   math.RoundToEven(t.txBPS*10) / 10,
		"rx_human": formatBPS(t.rxBPS),
		"tx_human": formatBPS(t.txBPS),
		"history":  histCopy,
	}
}

type rdnsCache struct {
	mu       sync.Mutex
	cache    map[string]rdnsEntry
	inflight map[string]bool
	lookup   func(ctx context.Context, ip string) (string, error)
}

type rdnsEntry struct {
	host string
	ts   time.Time
}

func newRdnsCache() *rdnsCache {
	return &rdnsCache{
		cache:    map[string]rdnsEntry{},
		inflight: map[string]bool{},
		lookup: func(ctx context.Context, ip string) (string, error) {
			names, err := net.DefaultResolver.LookupAddr(ctx, ip)
			if err != nil || len(names) == 0 {
				return "", err
			}
			return names[0], nil
		},
	}
}

func (r *rdnsCache) get(ip string, resolve bool) string {
	now := time.Now()
	r.mu.Lock()
	hit, ok := r.cache[ip]
	if ok && now.Sub(hit.ts) < 1800*time.Second {
		r.mu.Unlock()
		return hit.host
	}
	if !resolve || r.inflight[ip] || len(r.inflight) >= 16 {
		if ok {
			r.mu.Unlock()
			return hit.host
		}
		r.mu.Unlock()
		return ""
	}
	r.inflight[ip] = true
	lookupFn := r.lookup
	r.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
		defer cancel()
		host := ""
		if h, err := lookupFn(ctx, ip); err == nil {
			host = strings.TrimSuffix(h, ".")
		}
		r.mu.Lock()
		r.cache[ip] = rdnsEntry{host: host, ts: time.Now()}
		delete(r.inflight, ip)
		r.mu.Unlock()
	}()
	return ""
}

type rawConn struct {
	process    string
	pid        int
	user       string
	proto      string
	ipVersion  string
	localIP    string
	localPort  int
	remoteIP   string
	remotePort int
	state      string
}

func readLSOFConnections() ([]rawConn, error) {
	bin := os.Getenv("IHUB_NET_ATLAS_LSOF")
	if bin == "" {
		bin = "lsof"
	}
	if _, err := exec.LookPath(bin); err != nil {
		return nil, errors.New("lsof binary not found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-nP", "-iTCP", "-iUDP")
	out, err := cmd.Output()
	if err != nil {
		// Non-zero exit (e.g. lsof exits 1 when no sockets match) -> empty list.
		return []rawConn{}, nil
	}
	return parseLSOFOutput(string(out)), nil
}

func parseLSOFOutput(out string) []rawConn {
	rows := make([]rawConn, 0)
	seen := map[string]bool{}
	lines := strings.Split(out, "\n")
	for i := 1; i < len(lines); i++ {
		line := lines[i]
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := splitNFields(line, 9)
		if len(parts) < 9 {
			continue
		}
		cmd, pidStr, user, ipVer, proto, name := parts[0], parts[1], parts[2], parts[4], parts[7], parts[8]
		if !strings.Contains(name, "->") {
			continue
		}
		m := connRE.FindStringSubmatch(strings.TrimSpace(name))
		if m == nil {
			continue
		}
		remoteIP := stripBrackets(m[3])
		localIP := stripBrackets(m[1])
		pid, err1 := strconv.Atoi(pidStr)
		rport, err2 := strconv.Atoi(m[4])
		if m[4] == "*" {
			rport, err2 = 0, nil
		}
		lport, err3 := strconv.Atoi(m[2])
		if m[2] == "*" {
			lport, err3 = 0, nil
		}
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		state := strings.ToUpper(m[5])
		if state == "" {
			if proto == "UDP" {
				state = "UDP"
			} else {
				state = "ACTIVE"
			}
		}
		proc := strings.ReplaceAll(cmd, `\x20`, " ")
		key := proc + "\x00" + pidStr + "\x00" + proto + "\x00" + remoteIP + "\x00" + strconv.Itoa(rport) + "\x00" + state
		if seen[key] {
			continue
		}
		seen[key] = true
		rows = append(rows, rawConn{
			process: proc, pid: pid, user: user, proto: proto, ipVersion: ipVer,
			localIP: localIP, localPort: lport, remoteIP: remoteIP, remotePort: rport, state: state,
		})
	}
	return rows
}

type netProbe struct {
	geo      *geoResolver
	rdns     *rdnsCache
	through  *throughputTracker
	readLSOF func() ([]rawConn, error)
}

func newNetProbe(geo *geoResolver) *netProbe {
	return &netProbe{
		geo:      geo,
		rdns:     newRdnsCache(),
		through:  newThroughputTracker(),
		readLSOF: readLSOFConnections,
	}
}

type procAgg struct {
	process   string
	count     int
	notable   int
	countries map[string]bool
	orgs      map[string]bool
}

type arcAgg struct {
	id        string
	city      string
	country   string
	cc        string
	lat       float64
	lon       float64
	count     int
	notable   int
	category  string
	processes map[string]bool
	orgs      map[string]bool
	ips       []string
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func firstN[T any](list []T, n int) []T {
	if len(list) > n {
		return list[:n]
	}
	return list
}

func pyRound2Str(v float64) string {
	r := math.RoundToEven(v*100) / 100
	if r == 0 {
		r = 0 // normalize -0
	}
	s := strconv.FormatFloat(r, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

func (p *netProbe) snapshot(home map[string]any, includeLocal bool, processFilter string, offline bool, ignoredProcesses []string) (map[string]any, error) {
	rawConns, err := p.readLSOF()
	if err != nil {
		return nil, err
	}
	throughput := p.through.sample()
	procQ := strings.ToLower(strings.TrimSpace(processFilter))
	ignored := map[string]bool{}
	for _, proc := range ignoredProcesses {
		ignored[strings.ToLower(proc)] = true
	}

	connections := make([]map[string]any, 0, len(rawConns))
	procCounts := map[string]*procAgg{}
	procOrder := []string{}
	arcGroups := map[string]*arcAgg{}
	arcOrder := []string{}
	countries := map[string]int{}
	countryOrder := []string{}
	notableCount := 0

	for _, c := range rawConns {
		procLow := strings.ToLower(c.process)
		if ignored[procLow] {
			continue
		}
		if procQ != "" && !strings.Contains(procLow, procQ) {
			continue
		}

		geo := p.geo.lookup(c.remoteIP, home, !offline)
		cat, _ := geo["category"].(string)
		isLocal := cat == "local"
		if isLocal && !includeLocal {
			continue
		}

		rdns := ""
		if !isLocal {
			rdns = p.rdns.get(c.remoteIP, !offline)
		}

		notableReasons := make([]string, 0, 2)
		rport, _ := toInt(c.remotePort)
		if !isLocal {
			if rport != 0 && !commonPorts[rport] && geo["category"] == "external" {
				notableReasons = append(notableReasons, "non_standard_port")
			}
			org, _ := geo["org"].(string)
			if (org == "Unresolved" || org == "Unknown" || org == "APNIC" || org == "ARIN" || org == "RIPE NCC") && rdns == "" {
				notableReasons = append(notableReasons, "unidentified_host")
			}
		}

		category := cat
		if len(notableReasons) > 0 {
			category = "notable"
			notableCount++
		}
		isNotable := len(notableReasons) > 0

		lat, _ := toFloat(geo["lat"])
		lon, _ := toFloat(geo["lon"])
		enriched := map[string]any{
			"process":         c.process,
			"pid":             c.pid,
			"user":            c.user,
			"proto":           c.proto,
			"ip_version":      c.ipVersion,
			"local_ip":        c.localIP,
			"local_port":      c.localPort,
			"remote_ip":       c.remoteIP,
			"remote_port":     c.remotePort,
			"state":           c.state,
			"rdns":            rdns,
			"country_code":    geo["country_code"],
			"country":         geo["country"],
			"city":            geo["city"],
			"lat":             lat,
			"lon":             lon,
			"org":             geo["org"],
			"asn":             geo["asn"],
			"category":        category,
			"notable":         isNotable,
			"notable_reasons": notableReasons,
		}
		connections = append(connections, enriched)

		pe := procCounts[c.process]
		if pe == nil {
			pe = &procAgg{process: c.process, countries: map[string]bool{}, orgs: map[string]bool{}}
			procCounts[c.process] = pe
			procOrder = append(procOrder, c.process)
		}
		pe.count++
		if isNotable {
			pe.notable++
		}
		cc, _ := geo["country_code"].(string)
		pe.countries[cc] = true
		org, _ := geo["org"].(string)
		if org != "" {
			pe.orgs[org] = true
		}

		if !isLocal {
			if cc == "" {
				cc = "??"
			}
			if _, ok := countries[cc]; !ok {
				countryOrder = append(countryOrder, cc)
			}
			countries[cc]++
		}

		if !isLocal && (lat != 0.0 || lon != 0.0) {
			arcKey := pyRound2Str(lat) + "," + pyRound2Str(lon)
			arc := arcGroups[arcKey]
			if arc == nil {
				arc = &arcAgg{
					id: arcKey, city: pyStr(geo["city"]), country: pyStr(geo["country"]), cc: pyStr(geo["country_code"]),
					lat: lat, lon: lon, category: category,
					processes: map[string]bool{}, orgs: map[string]bool{}, ips: []string{},
				}
				arcGroups[arcKey] = arc
				arcOrder = append(arcOrder, arcKey)
			}
			arc.count++
			if isNotable {
				arc.notable++
				arc.category = "notable"
			}
			arc.processes[c.process] = true
			if org != "" {
				arc.orgs[org] = true
			}
			if len(arc.ips) < 6 {
				found := false
				for _, ip := range arc.ips {
					if ip == c.remoteIP {
						found = true
						break
					}
				}
				if !found {
					arc.ips = append(arc.ips, c.remoteIP)
				}
			}
		}
	}

	processesList := make([]map[string]any, 0, len(procCounts))
	for _, name := range procOrder {
		v := procCounts[name]
		processesList = append(processesList, map[string]any{
			"process":   v.process,
			"count":     v.count,
			"notable":   v.notable,
			"countries": sortedKeys(v.countries),
			"orgs":      firstN(sortedKeys(v.orgs), 4),
		})
	}
	sort.SliceStable(processesList, func(i, j int) bool {
		a, b := processesList[i], processesList[j]
		if mapInt(a, "notable") != mapInt(b, "notable") {
			return mapInt(a, "notable") > mapInt(b, "notable")
		}
		if mapInt(a, "count") != mapInt(b, "count") {
			return mapInt(a, "count") > mapInt(b, "count")
		}
		return strings.ToLower(mapStr(a, "process")) < strings.ToLower(mapStr(b, "process"))
	})

	arcsList := make([]map[string]any, 0, len(arcGroups))
	for _, key := range arcOrder {
		v := arcGroups[key]
		arcsList = append(arcsList, map[string]any{
			"id":           v.id,
			"city":         v.city,
			"country":      v.country,
			"country_code": v.cc,
			"lat":          v.lat,
			"lon":          v.lon,
			"count":        v.count,
			"notable":      v.notable,
			"category":     v.category,
			"processes":    sortedKeys(v.processes),
			"orgs":         firstN(sortedKeys(v.orgs), 4),
			"ips":          v.ips,
		})
	}
	sort.SliceStable(arcsList, func(i, j int) bool {
		a, b := arcsList[i], arcsList[j]
		if mapInt(a, "notable") != mapInt(b, "notable") {
			return mapInt(a, "notable") > mapInt(b, "notable")
		}
		return mapInt(a, "count") > mapInt(b, "count")
	})

	sort.SliceStable(connections, func(i, j int) bool {
		a, b := connections[i], connections[j]
		an, _ := a["notable"].(bool)
		bn, _ := b["notable"].(bool)
		if an != bn {
			return !an
		}
		al, bl := strings.ToLower(mapStr(a, "process")), strings.ToLower(mapStr(b, "process"))
		if al != bl {
			return al < bl
		}
		return mapStr(a, "remote_ip") < mapStr(b, "remote_ip")
	})

	countriesList := make([]map[string]any, 0, len(countries))
	for _, code := range countryOrder {
		countriesList = append(countriesList, map[string]any{"code": code, "count": countries[code]})
	}
	sort.SliceStable(countriesList, func(i, j int) bool {
		return mapInt(countriesList[i], "count") > mapInt(countriesList[j], "count")
	})

	return map[string]any{
		"ok":         true,
		"ts":         time.Now().UnixMilli(),
		"home":       home,
		"offline":    offline,
		"throughput": throughput,
		"summary": map[string]any{
			"total":     len(connections),
			"processes": len(processesList),
			"countries": len(countriesList),
			"notable":   notableCount,
			"arcs":      len(arcsList),
		},
		"countries":   countriesList,
		"processes":   processesList,
		"arcs":        arcsList,
		"connections": connections,
	}, nil
}

func mapStr(m map[string]any, k string) string { s, _ := m[k].(string); return s }
func mapInt(m map[string]any, k string) int    { v, _ := m[k].(int); return v }

func (p *netProbe) audit(home map[string]any, offline bool) (map[string]any, error) {
	snap, err := p.snapshot(home, false, "", offline, nil)
	if err != nil {
		return nil, err
	}
	conns := snap["connections"].([]map[string]any)
	procs := snap["processes"].([]map[string]any)
	regions := snap["countries"].([]map[string]any)

	notable := make([]map[string]any, 0)
	nonStd := make([]map[string]any, 0)
	for _, c := range conns {
		if n, _ := c["notable"].(bool); n {
			notable = append(notable, c)
		}
		rp := mapInt(c, "remote_port")
		if rp != 0 && !commonPorts[rp] {
			nonStd = append(nonStd, c)
		}
	}
	tp := snap["throughput"].(map[string]any)
	return map[string]any{
		"ok":      true,
		"ts":      snap["ts"],
		"summary": snap["summary"],
		"throughput": map[string]any{
			"rx_human": tp["rx_human"],
			"tx_human": tp["tx_human"],
		},
		"top_talkers":         firstN(procs, 10),
		"notable_connections": firstN(notable, 25),
		"non_standard_ports":  firstN(nonStd, 25),
		"regions":             firstN(regions, 15),
	}, nil
}
