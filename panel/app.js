/* Net Atlas Panel Controller */
(function () {
  const I18N = {
    en: {
      brand: 'Net Atlas',
      conns: 'Conns',
      regions: 'Regions',
      notable: 'Notable',
      orbit: 'Orbit',
      offline: 'Offline',
      home: 'This Mac',
      cloud: 'Cloud',
      ai: 'AI',
      dev: 'Dev',
      search: 'Filter process, IP, org...',
      all: 'All',
      aiDev: 'AI / Dev',
      tabProcs: 'Processes',
      tabConns: 'Connections',
      tabAudit: 'Audit',
      empty: 'No matching outbound connections.',
      cleanAudit: 'All active outbound connections resolve to recognized networks.',
      focusProc: 'Process: ',
      focusArc: 'Region: ',
      connsUnit: 'conns',
    },
    'zh-CN': {
      brand: '网络地球仪',
      conns: '外连',
      regions: '地区',
      notable: '需关注',
      orbit: '自转',
      offline: '纯离线',
      home: '本机',
      cloud: '云服务',
      ai: 'AI',
      dev: '开发',
      search: '过滤进程、IP、归属机构...',
      all: '全部',
      aiDev: 'AI / 开发',
      tabProcs: '按进程',
      tabConns: '连接明细',
      tabAudit: '安全审计',
      empty: '当前没有匹配的外连。',
      cleanAudit: '当前所有活跃外连均归属于已识别网络。',
      focusProc: '进程：',
      focusArc: '节点：',
      connsUnit: '条连接',
    },
  };

  const state = {
    lang: 'en',
    hostTheme: '',
    tab: 'processes',
    cat: 'all',
    query: '',
    offline: false,
    selectedProcess: '',
    selectedArcId: null,
    snapshot: null,
    timer: null,
  };

  const $ = (id) => document.getElementById(id);
  const L = (k) => (I18N[state.lang] || I18N.en)[k] || I18N.en[k] || k;

  function applyLang() {
    document.documentElement.lang = state.lang;
    $('brandTitle').textContent = L('brand');
    $('lConns').textContent = L('conns');
    $('lRegions').textContent = L('regions');
    $('lNotable').textContent = L('notable');
    $('btnRotate').textContent = L('orbit');
    $('btnOffline').textContent = L('offline');
    $('legHome').textContent = L('home');
    $('legCloud').textContent = L('cloud');
    $('legAi').textContent = L('ai');
    $('legDev').textContent = L('dev');
    $('legNotable').textContent = L('notable');
    $('searchInput').placeholder = L('search');
    $('chipAll').textContent = L('all');
    $('chipCloud').textContent = L('cloud');
    $('chipAi').textContent = L('aiDev');
    $('chipNotable').textContent = L('notable');
    $('tabProcs').textContent = L('tabProcs');
    $('tabConns').textContent = L('tabConns');
    $('tabAudit').textContent = L('tabAudit');
  }

  async function detectHostLanguage() {
    try {
      const res = await fetch('/api/settings');
      if (res.ok) {
        const data = await res.json();
        const lang = String(data.ui_language || (data.settings && data.settings.ui_language) || '').toLowerCase();
        if (lang.startsWith('zh')) state.lang = 'zh-CN';
        else if (lang.startsWith('en')) state.lang = 'en';
      }
    } catch (_) {}
    applyLang();
  }

  const globe = new window.NetAtlasGlobe($('stageWrap'), {
    onSelectArc(arc) {
      state.selectedArcId = arc ? arc.id : null;
      if (arc) state.selectedProcess = '';
      renderSidebar();
    },
    onHoverArc(arc, x, y) {
      const tt = $('tooltip');
      if (!arc) {
        tt.classList.remove('show');
        return;
      }
      $('ttTitle').textContent = `${arc.city}, ${arc.country_code} (${arc.count})`;
      $('ttSub').textContent = `${arc.orgs.slice(0, 2).join(', ') || 'External'} · ${arc.processes.slice(0, 3).join(', ')}`;
      tt.style.left = `${Math.min(window.innerWidth - 260, x + 14)}px`;
      tt.style.top = `${Math.min(window.innerHeight - 80, y + 14)}px`;
      tt.classList.add('show');
    },
  });

  function sparkPoints(vals, maxV) {
    if (!vals.length) return '';
    const step = vals.length > 1 ? 90 / (vals.length - 1) : 90;
    return vals.map((v, i) => `${(i * step).toFixed(1)},${(20 - (v / maxV) * 18).toFixed(1)}`).join(' ');
  }

  function matchCat(cat) {
    if (state.cat === 'all') return true;
    if (state.cat === 'ai') return cat === 'ai' || cat === 'dev';
    return cat === state.cat;
  }

  function filteredConnections() {
    const snap = state.snapshot;
    if (!snap) return [];
    const q = state.query.trim().toLowerCase();
    return (snap.connections || []).filter((c) => {
      if (!matchCat(c.category)) return false;
      if (state.selectedProcess && c.process !== state.selectedProcess) return false;
      if (state.selectedArcId) {
        const key = `${Number(c.lat).toFixed(2).replace(/\.?0+$/, '')}`;
        const arc = (snap.arcs || []).find((a) => a.id === state.selectedArcId);
        if (arc && (Math.abs(c.lat - arc.lat) > 0.05 || Math.abs(c.lon - arc.lon) > 0.05)) return false;
      }
      if (!q) return true;
      return (
        c.process.toLowerCase().includes(q) ||
        c.remote_ip.toLowerCase().includes(q) ||
        (c.org || '').toLowerCase().includes(q) ||
        (c.rdns || '').toLowerCase().includes(q) ||
        (c.city || '').toLowerCase().includes(q) ||
        (c.country || '').toLowerCase().includes(q)
      );
    });
  }

  function filteredArcs() {
    const snap = state.snapshot;
    if (!snap) return [];
    const q = state.query.trim().toLowerCase();
    return (snap.arcs || []).filter((a) => {
      if (!matchCat(a.category)) return false;
      if (state.selectedProcess && !a.processes.includes(state.selectedProcess)) return false;
      if (!q) return true;
      return (
        a.city.toLowerCase().includes(q) ||
        a.country.toLowerCase().includes(q) ||
        a.processes.some((p) => p.toLowerCase().includes(q)) ||
        a.orgs.some((o) => o.toLowerCase().includes(q))
      );
    });
  }

  function renderHud() {
    const snap = state.snapshot;
    if (!snap) return;
    const theme = state.hostTheme || snap.theme || 'dark';
    document.body.classList.toggle('light', theme === 'light');
    globe.setTheme(theme);

    const s = snap.summary || {};
    $('mConns').textContent = String(s.total ?? 0);
    $('mRegions').textContent = String(s.countries ?? 0);
    $('mNotable').textContent = String(s.notable ?? 0);

    const tp = snap.throughput || {};
    $('rxRate').textContent = tp.rx_human || '0 B/s';
    $('txRate').textContent = tp.tx_human || '0 B/s';
    const hist = tp.history || [];
    const rx = hist.map((h) => Number(h.rx || 0));
    const tx = hist.map((h) => Number(h.tx || 0));
    const maxV = Math.max(1024, ...rx, ...tx);
    $('rxPoly').setAttribute('points', sparkPoints(rx, maxV));
    $('txPoly').setAttribute('points', sparkPoints(tx, maxV));

    globe.setData(snap.home, filteredArcs());
  }

  function renderSidebar() {
    const body = $('sideBody');
    body.innerHTML = '';
    const snap = state.snapshot;
    if (!snap) return;

    // Focus banner
    const banner = $('focusBanner');
    if (state.selectedProcess) {
      banner.style.display = 'flex';
      $('focusText').textContent = L('focusProc') + state.selectedProcess;
    } else if (state.selectedArcId) {
      const arc = (snap.arcs || []).find((a) => a.id === state.selectedArcId);
      banner.style.display = arc ? 'flex' : 'none';
      if (arc) $('focusText').textContent = `${L('focusArc')}${arc.city}, ${arc.country_code}`;
    } else {
      banner.style.display = 'none';
    }

    if (state.tab === 'processes') {
      const q = state.query.trim().toLowerCase();
      const procs = (snap.processes || []).filter((p) => {
        if (state.cat === 'notable' && !p.notable) return false;
        if (!q) return true;
        return p.process.toLowerCase().includes(q) || p.orgs.some((o) => o.toLowerCase().includes(q));
      });
      if (!procs.length) {
        body.innerHTML = `<div class="empty">${L('empty')}</div>`;
        return;
      }
      for (const p of procs) {
        const card = document.createElement('div');
        card.className = 'card' + (p.notable ? ' notable' : '') + (state.selectedProcess === p.process ? ' selected' : '');
        card.innerHTML = `
          <div class="card-top">
            <span class="card-title">${escapeHtml(p.process)}</span>
            <span class="badge ${p.notable ? 'warn' : ''}">${p.count} ${L('connsUnit')}</span>
          </div>
          <div class="card-sub">
            <span class="trunc">${escapeHtml(p.orgs.slice(0, 2).join(' · ') || 'External')}</span>
            <span>${escapeHtml(p.countries.slice(0, 3).join(', '))}</span>
          </div>
        `;
        card.onclick = () => {
          state.selectedArcId = null;
          state.selectedProcess = state.selectedProcess === p.process ? '' : p.process;
          globe.selectArc(null, false);
          renderHud();
          renderSidebar();
        };
        body.appendChild(card);
      }
      return;
    }

    if (state.tab === 'audit') {
      const notable = (snap.connections || []).filter((c) => c.notable);
      if (!notable.length) {
        body.innerHTML = `<div class="empty">${L('cleanAudit')}</div>`;
        return;
      }
      for (const c of notable) {
        body.appendChild(buildConnCard(c));
      }
      return;
    }

    // Connections tab
    const conns = filteredConnections();
    if (!conns.length) {
      body.innerHTML = `<div class="empty">${L('empty')}</div>`;
      return;
    }
    for (const c of conns.slice(0, 120)) {
      body.appendChild(buildConnCard(c));
    }
  }

  function buildConnCard(c) {
    const card = document.createElement('div');
    card.className = 'card' + (c.notable ? ' notable' : '');
    const badgeCls = c.category === 'notable' ? 'warn' : (c.category === 'ai' ? 'ai' : (c.category === 'dev' ? 'dev' : ''));
    card.innerHTML = `
      <div class="card-top">
        <span class="card-title">${escapeHtml(c.process)} <span class="mono" style="font-weight:400;opacity:.75">:${c.remote_port}</span></span>
        <span class="badge ${badgeCls}">${escapeHtml(c.country_code)} ${escapeHtml(c.proto)}</span>
      </div>
      <div class="card-sub">
        <span class="mono trunc">${escapeHtml(c.rdns || c.remote_ip)}</span>
        <span class="trunc">${escapeHtml(c.org || c.city)}</span>
      </div>
    `;
    card.onclick = () => {
      if (c.lat || c.lon) {
        globe.focusLatLon(c.lat, c.lon);
      }
    };
    return card;
  }

  function escapeHtml(s) {
    return String(s || '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  async function poll() {
    try {
      const qs = state.offline ? '?offline=true' : '';
      const res = await fetch('/api/net-atlas/snapshot' + qs);
      if (!res.ok) return;
      state.snapshot = await res.json();
      renderHud();
      renderSidebar();
    } catch (err) {
      console.warn('net-atlas poll failed:', err);
    }
  }

  // Bind UI controls
  $('btnMode').onclick = () => {
    const next = globe.mode === '3d' ? '2d' : '3d';
    const actual = globe.setMode(next);
    $('btnMode').textContent = actual.toUpperCase();
    $('btnMode').classList.toggle('active', actual === '3d');
  };

  $('btnRotate').onclick = () => {
    const next = !globe.autoRotate;
    globe.setAutoRotate(next);
    $('btnRotate').classList.toggle('active', next);
  };

  $('btnOffline').onclick = async () => {
    state.offline = !state.offline;
    $('btnOffline').classList.toggle('active', state.offline);
    try {
      await fetch('/api/net-atlas/options', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ offline_mode: state.offline }),
      });
    } catch (_) {}
    poll();
  };

  $('btnRefresh').onclick = () => poll();

  $('btnClearFocus').onclick = () => {
    state.selectedProcess = '';
    state.selectedArcId = null;
    globe.selectArc(null, false);
    renderHud();
    renderSidebar();
  };

  $('searchInput').oninput = (e) => {
    state.query = e.target.value || '';
    renderHud();
    renderSidebar();
  };

  document.querySelectorAll('#catChips .chip').forEach((btn) => {
    btn.onclick = () => {
      document.querySelectorAll('#catChips .chip').forEach((b) => b.classList.remove('active'));
      btn.classList.add('active');
      state.cat = btn.dataset.cat;
      renderHud();
      renderSidebar();
    };
  });

  document.querySelectorAll('.tabs .tab').forEach((btn) => {
    btn.onclick = () => {
      document.querySelectorAll('.tabs .tab').forEach((b) => b.classList.remove('active'));
      btn.classList.add('active');
      state.tab = btn.dataset.tab;
      renderSidebar();
    };
  });

  // Host theme: the workbench posts { type: 'ihub:theme', theme } on load and on every switch.
  window.addEventListener('message', (e) => {
    if (e.source !== window.parent) return;
    const m = e.data;
    if (!m || m.type !== 'ihub:theme') return;
    if (m.theme !== 'light' && m.theme !== 'dark') return;
    state.hostTheme = m.theme;
    if (state.snapshot) renderHud();
  });

  detectHostLanguage().then(() => {
    poll();
    state.timer = setInterval(poll, 3500);
  });
})();
