/* Net Atlas High-Precision 3D WebGL Globe (Three.js + Natural Earth 110m) + 2D Canvas Fallback */
(function () {
  const CAT_COLORS = {
    cloud: '#38bdf8',
    ai: '#c084fc',
    dev: '#34d399',
    external: '#60a5fa',
    notable: '#f59e0b',
    local: '#94a3b8',
  };

  function catColor(cat) {
    return CAT_COLORS[cat] || CAT_COLORS.external;
  }

  function latLonToVec3(lat, lon, radius) {
    const phi = (90 - lat) * (Math.PI / 180);
    const theta = (lon + 180) * (Math.PI / 180);
    const x = -radius * Math.sin(phi) * Math.cos(theta);
    const z = radius * Math.sin(phi) * Math.sin(theta);
    const y = radius * Math.cos(phi);
    return new THREE.Vector3(x, y, z);
  }

  function tracePolyClosed(ctx, poly, W, H) {
    if (!poly || poly.length < 3) return;
    const px = (lon) => ((lon + 180) / 360) * W;
    const py = (lat) => ((90 - lat) / 180) * H;
    ctx.moveTo(px(poly[0][0]), py(poly[0][1]));
    for (let i = 1; i < poly.length; i++) {
      ctx.lineTo(px(poly[i][0]), py(poly[i][1]));
    }
    ctx.closePath();
  }

  function traceLine(ctx, poly, W, H) {
    if (!poly || poly.length < 2) return;
    const px = (lon) => ((lon + 180) / 360) * W;
    const py = (lat) => ((90 - lat) / 180) * H;
    ctx.moveTo(px(poly[0][0]), py(poly[0][1]));
    for (let i = 1; i < poly.length; i++) {
      ctx.lineTo(px(poly[i][0]), py(poly[i][1]));
    }
  }

  function buildEarthTextures(theme) {
    const W = 4096;
    const H = 2048;
    const isLight = theme === 'light';

    // 1. Albedo / diffuse texture
    const canvas = document.createElement('canvas');
    canvas.width = W;
    canvas.height = H;
    const ctx = canvas.getContext('2d');

    // Deep bathymetric ocean gradient
    const oceanGrad = ctx.createLinearGradient(0, 0, 0, H);
    if (isLight) {
      oceanGrad.addColorStop(0, '#c8daf0');
      oceanGrad.addColorStop(0.25, '#dce8f8');
      oceanGrad.addColorStop(0.5, '#e7f0fb');
      oceanGrad.addColorStop(0.75, '#dce8f8');
      oceanGrad.addColorStop(1, '#c8daf0');
    } else {
      oceanGrad.addColorStop(0, '#040a16');
      oceanGrad.addColorStop(0.25, '#071428');
      oceanGrad.addColorStop(0.5, '#091b34');
      oceanGrad.addColorStop(0.75, '#071428');
      oceanGrad.addColorStop(1, '#040a16');
    }
    ctx.fillStyle = oceanGrad;
    ctx.fillRect(0, 0, W, H);

    // Subtle 15-degree graticule
    ctx.lineWidth = 1;
    ctx.strokeStyle = isLight ? 'rgba(30, 64, 115, 0.08)' : 'rgba(56, 189, 248, 0.075)';
    for (let lon = -180; lon <= 180; lon += 15) {
      const x = ((lon + 180) / 360) * W;
      ctx.beginPath();
      ctx.moveTo(x, 0);
      ctx.lineTo(x, H);
      ctx.stroke();
    }
    for (let lat = -75; lat <= 75; lat += 15) {
      const y = ((90 - lat) / 180) * H;
      ctx.beginPath();
      ctx.moveTo(0, y);
      ctx.lineTo(W, y);
      ctx.stroke();
    }

    // Equator + Tropics accent lines
    ctx.strokeStyle = isLight ? 'rgba(2, 132, 199, 0.22)' : 'rgba(56, 189, 248, 0.19)';
    ctx.lineWidth = 1.5;
    ctx.beginPath();
    ctx.moveTo(0, H / 2);
    ctx.lineTo(W, H / 2);
    ctx.stroke();

    ctx.setLineDash([8, 10]);
    ctx.strokeStyle = isLight ? 'rgba(2, 132, 199, 0.14)' : 'rgba(56, 189, 248, 0.11)';
    for (const tropic of [23.44, -23.44]) {
      const y = ((90 - tropic) / 180) * H;
      ctx.beginPath();
      ctx.moveTo(0, y);
      ctx.lineTo(W, y);
      ctx.stroke();
    }
    ctx.setLineDash([]);

    const landPolys = window.NET_ATLAS_CONTINENTS || [];
    const borders = window.NET_ATLAS_BORDERS || [];
    const hubs = window.NET_ATLAS_HUBS || [];

    // 2. Specular map (ocean shiny, land matte)
    const specCanvas = document.createElement('canvas');
    specCanvas.width = 2048;
    specCanvas.height = 1024;
    const sctx = specCanvas.getContext('2d');
    sctx.fillStyle = isLight ? '#404040' : '#3a4a62';
    sctx.fillRect(0, 0, 2048, 1024);

    // Draw landmass base fill + soft coastal halo
    ctx.save();
    ctx.beginPath();
    for (const poly of landPolys) {
      tracePolyClosed(ctx, poly, W, H);
    }
    const landGrad = ctx.createLinearGradient(0, 0, 0, H);
    if (isLight) {
      landGrad.addColorStop(0, '#c6d6ea');
      landGrad.addColorStop(0.5, '#b6cae3');
      landGrad.addColorStop(1, '#c6d6ea');
    } else {
      landGrad.addColorStop(0, '#132a47');
      landGrad.addColorStop(0.5, '#10243e');
      landGrad.addColorStop(1, '#142c4a');
    }
    ctx.shadowColor = isLight ? 'rgba(2, 132, 199, 0.28)' : 'rgba(56, 189, 248, 0.55)';
    ctx.shadowBlur = isLight ? 8 : 16;
    ctx.fillStyle = landGrad;
    ctx.fill();
    ctx.restore();

    // Matte land on specular map
    sctx.save();
    sctx.beginPath();
    for (const poly of landPolys) {
      tracePolyClosed(sctx, poly, 2048, 1024);
    }
    sctx.fillStyle = '#080808';
    sctx.fill();
    sctx.restore();

    // High-density hexagonal dot-matrix stippling clipped inside landmasses
    ctx.save();
    ctx.beginPath();
    for (const poly of landPolys) {
      tracePolyClosed(ctx, poly, W, H);
    }
    ctx.clip();

    ctx.fillStyle = isLight ? 'rgba(2, 132, 199, 0.22)' : 'rgba(103, 232, 249, 0.24)';
    const dx = 12;
    const dy = 10.5;
    for (let row = 0; row * dy < H; row++) {
      const y = row * dy;
      const offset = (row % 2) * (dx * 0.5);
      for (let x = offset; x < W; x += dx) {
        ctx.fillRect(x, y, 2.6, 2.6);
      }
    }

    // Subtle internal country borders
    ctx.beginPath();
    for (const arc of borders) {
      traceLine(ctx, arc, W, H);
    }
    ctx.strokeStyle = isLight ? 'rgba(15, 23, 42, 0.18)' : 'rgba(125, 211, 252, 0.18)';
    ctx.lineWidth = 1.1;
    ctx.stroke();
    ctx.restore();

    // Crisp outer coastline stroke
    ctx.save();
    ctx.beginPath();
    for (const poly of landPolys) {
      tracePolyClosed(ctx, poly, W, H);
    }
    ctx.strokeStyle = isLight ? 'rgba(2, 132, 199, 0.72)' : 'rgba(56, 189, 248, 0.78)';
    ctx.lineWidth = 2.0;
    ctx.stroke();
    ctx.restore();

    // Ambient global internet hub city lights (subtle warm/cyan glow in dark mode)
    if (!isLight) {
      for (const [lon, lat, weight] of hubs) {
        const cx = ((lon + 180) / 360) * W;
        const cy = ((90 - lat) / 180) * H;
        const r = 10 + weight * 14;
        const g = ctx.createRadialGradient(cx, cy, 0, cx, cy, r);
        g.addColorStop(0, `rgba(254, 240, 138, ${0.55 * weight})`);
        g.addColorStop(0.35, `rgba(56, 189, 248, ${0.28 * weight})`);
        g.addColorStop(1, 'rgba(56, 189, 248, 0)');
        ctx.fillStyle = g;
        ctx.beginPath();
        ctx.arc(cx, cy, r, 0, Math.PI * 2);
        ctx.fill();
      }
    }

    return { mapCanvas: canvas, specCanvas };
  }

  class GlobeView {
    constructor(container, callbacks) {
      this.container = container;
      this.cb = callbacks || {};
      this.mode = '3d';
      this.theme = 'dark';
      this.autoRotate = true;
      this.arcs = [];
      this.home = { label: 'Local', lat: 37.7749, lon: -122.4194 };
      this.selectedArcId = null;

      // Floating 3D-projected label layer
      this.labelLayer = document.createElement('div');
      this.labelLayer.className = 'globe-labels';
      this.container.appendChild(this.labelLayer);
      this.labelNodes = [];

      this.webglOk = this._init3D();
      if (!this.webglOk) this.mode = '2d';
      this._init2D();
      this._applyModeVisibility();
      this._bindResize();
      this._startLoop();
    }

    _init3D() {
      if (typeof THREE === 'undefined') return false;
      try {
        this.canvas3d = document.createElement('canvas');
        this.canvas3d.className = 'stage-canvas';
        this.container.insertBefore(this.canvas3d, this.labelLayer);

        this.renderer = new THREE.WebGLRenderer({
          canvas: this.canvas3d,
          antialias: true,
          alpha: true,
          powerPreference: 'high-performance',
        });
        this.renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));

        this.scene = new THREE.Scene();
        this.camera = new THREE.PerspectiveCamera(40, 1, 0.1, 100);
        this.camera.position.set(0, 0, 3.15);

        this.root = new THREE.Group();
        this.scene.add(this.root);

        // Balanced three-point lighting
        this.scene.add(new THREE.AmbientLight(0xdbeafe, 1.05));
        const keyLight = new THREE.DirectionalLight(0xe0f2fe, 0.85);
        keyLight.position.set(4.5, 3.0, 5.0);
        this.scene.add(keyLight);
        const rimLight = new THREE.DirectionalLight(0x38bdf8, 0.45);
        rimLight.position.set(-5.0, -2.0, -3.5);
        this.scene.add(rimLight);

        // High-res 4K Earth sphere + specular map
        const { mapCanvas, specCanvas } = buildEarthTextures(this.theme);
        this.earthTex = new THREE.CanvasTexture(mapCanvas);
        this.earthTex.anisotropy = Math.min(8, this.renderer.capabilities.getMaxAnisotropy());
        this.specTex = new THREE.CanvasTexture(specCanvas);

        const earthGeo = new THREE.SphereGeometry(1, 96, 64);
        this.earthMat = new THREE.MeshPhongMaterial({
          map: this.earthTex,
          specularMap: this.specTex,
          specular: new THREE.Color(0x38bdf8),
          shininess: 22,
        });
        this.earthMesh = new THREE.Mesh(earthGeo, this.earthMat);
        this.root.add(this.earthMesh);

        // Inner Fresnel horizon rim glow
        const innerAtmoGeo = new THREE.SphereGeometry(1.008, 72, 48);
        this.innerAtmoMat = new THREE.ShaderMaterial({
          vertexShader: `
            varying vec3 vNormal;
            varying vec3 vViewDir;
            void main() {
              vec4 mvPos = modelViewMatrix * vec4(position, 1.0);
              vNormal = normalize(normalMatrix * normal);
              vViewDir = normalize(-mvPos.xyz);
              gl_Position = projectionMatrix * mvPos;
            }
          `,
          fragmentShader: `
            uniform vec3 uColor;
            varying vec3 vNormal;
            varying vec3 vViewDir;
            void main() {
              float fresnel = pow(1.0 - max(0.0, dot(vNormal, vViewDir)), 3.2);
              gl_FragColor = vec4(uColor, fresnel * 0.55);
            }
          `,
          uniforms: { uColor: { value: new THREE.Color(0x38bdf8) } },
          blending: THREE.AdditiveBlending,
          transparent: true,
          depthWrite: false,
        });
        this.root.add(new THREE.Mesh(innerAtmoGeo, this.innerAtmoMat));

        // Outer soft atmospheric scatter halo
        const outerAtmoGeo = new THREE.SphereGeometry(1.13, 72, 48);
        this.outerAtmoMat = new THREE.ShaderMaterial({
          vertexShader: `
            varying vec3 vNormal;
            void main() {
              vNormal = normalize(normalMatrix * normal);
              gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
            }
          `,
          fragmentShader: `
            uniform vec3 uColor;
            varying vec3 vNormal;
            void main() {
              float intensity = pow(0.62 - dot(vNormal, vec3(0.0, 0.0, 1.0)), 3.6);
              gl_FragColor = vec4(uColor, clamp(intensity * 0.85, 0.0, 0.65));
            }
          `,
          uniforms: { uColor: { value: new THREE.Color(0x0ea5e9) } },
          blending: THREE.AdditiveBlending,
          side: THREE.BackSide,
          transparent: true,
          depthWrite: false,
        });
        this.root.add(new THREE.Mesh(outerAtmoGeo, this.outerAtmoMat));

        // Subtle sci-fi equatorial orbital ring with degree ticks
        this.orbitRing = this._buildOrbitRing();
        this.root.add(this.orbitRing);

        // Two-depth starfield
        this.stars = this._buildStarfield();
        this.scene.add(this.stars);

        // Dynamic overlay groups
        this.arcGroup = new THREE.Group();
        this.beaconGroup = new THREE.Group();
        this.packetGroup = new THREE.Group();
        this.root.add(this.arcGroup);
        this.root.add(this.beaconGroup);
        this.root.add(this.packetGroup);

        this.arcPackets = [];
        this.pickTargets = [];
        this.pulseMeshes = [];

        // Camera orbit state + inertial damping
        this.rotY = -0.7;
        this.rotX = 0.35;
        this.velY = 0;
        this.velX = 0;
        this.targetRotY = null;
        this.targetRotX = null;
        this.zoom = 3.05;
        this.targetZoom = 3.05;
        this.dragging = false;
        this.dragMoved = false;
        this.lastX = 0;
        this.lastY = 0;

        this.raycaster = new THREE.Raycaster();
        this.pointer = new THREE.Vector2(-99, -99);

        this._bind3DEvents();
        return true;
      } catch (err) {
        console.warn('WebGL init failed, falling back to 2D canvas:', err);
        if (this.canvas3d && this.canvas3d.parentNode) {
          this.canvas3d.parentNode.removeChild(this.canvas3d);
        }
        return false;
      }
    }

    _buildOrbitRing() {
      const group = new THREE.Group();
      const ringGeo = new THREE.RingGeometry(1.22, 1.224, 128);
      this.orbitRingMat = new THREE.MeshBasicMaterial({
        color: 0x38bdf8,
        side: THREE.DoubleSide,
        transparent: true,
        opacity: 0.14,
      });
      const ring = new THREE.Mesh(ringGeo, this.orbitRingMat);
      ring.rotation.x = Math.PI / 2;
      group.add(ring);

      // 36 fine radial degree ticks
      const tickPts = [];
      for (let i = 0; i < 36; i++) {
        const a = (i / 36) * Math.PI * 2;
        const r1 = 1.224;
        const r2 = i % 3 === 0 ? 1.255 : 1.238;
        tickPts.push(new THREE.Vector3(Math.cos(a) * r1, 0, Math.sin(a) * r1));
        tickPts.push(new THREE.Vector3(Math.cos(a) * r2, 0, Math.sin(a) * r2));
      }
      const tickGeo = new THREE.BufferGeometry().setFromPoints(tickPts);
      this.orbitTickMat = new THREE.LineBasicMaterial({
        color: 0x38bdf8,
        transparent: true,
        opacity: 0.22,
      });
      group.add(new THREE.LineSegments(tickGeo, this.orbitTickMat));
      group.rotation.z = 0.08;
      return group;
    }

    _buildStarfield() {
      const group = new THREE.Group();
      const makeLayer = (count, minR, maxR, size, color, opacity) => {
        const geo = new THREE.BufferGeometry();
        const pos = new Float32Array(count * 3);
        for (let i = 0; i < count; i++) {
          const r = minR + Math.random() * (maxR - minR);
          const th = Math.random() * Math.PI * 2;
          const ph = Math.acos(2 * Math.random() - 1);
          pos[i * 3] = r * Math.sin(ph) * Math.cos(th);
          pos[i * 3 + 1] = r * Math.sin(ph) * Math.sin(th);
          pos[i * 3 + 2] = r * Math.cos(ph);
        }
        geo.setAttribute('position', new THREE.BufferAttribute(pos, 3));
        const mat = new THREE.PointsMaterial({ color, size, transparent: true, opacity });
        return new THREE.Points(geo, mat);
      };
      group.add(makeLayer(480, 9, 22, 0.045, 0xcbd5e1, 0.45));
      group.add(makeLayer(180, 10, 20, 0.065, 0x7dd3fc, 0.35));
      return group;
    }

    _bind3DEvents() {
      const el = this.canvas3d;
      el.addEventListener('pointerdown', (e) => {
        this.dragging = true;
        this.dragMoved = false;
        this.lastX = e.clientX;
        this.lastY = e.clientY;
        this.velX = 0;
        this.velY = 0;
        this.targetRotY = null;
        this.targetRotX = null;
        el.setPointerCapture(e.pointerId);
      });
      el.addEventListener('pointermove', (e) => {
        const rect = el.getBoundingClientRect();
        this.pointer.x = ((e.clientX - rect.left) / rect.width) * 2 - 1;
        this.pointer.y = -((e.clientY - rect.top) / rect.height) * 2 + 1;
        if (this.dragging) {
          const dx = e.clientX - this.lastX;
          const dy = e.clientY - this.lastY;
          if (Math.abs(dx) + Math.abs(dy) > 2) this.dragMoved = true;
          const dyRot = dx * 0.0052;
          const dxRot = dy * 0.0052;
          this.rotY += dyRot;
          this.rotX = Math.max(-1.25, Math.min(1.25, this.rotX + dxRot));
          this.velY = dyRot;
          this.velX = dxRot;
          this.lastX = e.clientX;
          this.lastY = e.clientY;
        } else if (this.mode === '3d') {
          this._raycastHover(e.clientX, e.clientY);
        }
      });
      el.addEventListener('pointerup', (e) => {
        if (!this.dragMoved && this.mode === '3d') {
          const hit = this._pickArc();
          if (hit) {
            this.selectArc(hit.id, true);
            if (this.cb.onSelectArc) this.cb.onSelectArc(hit);
          } else if (this.selectedArcId) {
            this.selectArc(null, false);
            if (this.cb.onSelectArc) this.cb.onSelectArc(null);
          }
        }
        this.dragging = false;
        try { el.releasePointerCapture(e.pointerId); } catch (_) {}
      });
      el.addEventListener('wheel', (e) => {
        e.preventDefault();
        this.targetZoom = Math.max(1.55, Math.min(5.0, this.targetZoom + e.deltaY * 0.0018));
      }, { passive: false });
      el.addEventListener('pointerleave', () => {
        if (this.cb.onHoverArc) this.cb.onHoverArc(null, 0, 0);
      });
    }

    _pickArc() {
      if (!this.pickTargets.length) return null;
      this.raycaster.setFromCamera(this.pointer, this.camera);
      const hits = this.raycaster.intersectObjects(this.pickTargets, false);
      if (hits.length > 0 && hits[0].object.userData && hits[0].object.userData.arc) {
        return hits[0].object.userData.arc;
      }
      return null;
    }

    _raycastHover(clientX, clientY) {
      const hit = this._pickArc();
      this.canvas3d.style.cursor = hit ? 'pointer' : (this.dragging ? 'grabbing' : 'grab');
      if (this.cb.onHoverArc) this.cb.onHoverArc(hit, clientX, clientY);
    }

    _init2D() {
      this.canvas2d = document.createElement('canvas');
      this.canvas2d.className = 'stage-canvas';
      this.container.insertBefore(this.canvas2d, this.labelLayer);
      this.ctx2d = this.canvas2d.getContext('2d');
      this.canvas2d.addEventListener('click', (e) => {
        if (this.mode !== '2d') return;
        const rect = this.canvas2d.getBoundingClientRect();
        const x = e.clientX - rect.left;
        const y = e.clientY - rect.top;
        let best = null;
        let bestD = 18;
        for (const arc of this.arcs) {
          const px = ((arc.lon + 180) / 360) * rect.width;
          const py = ((90 - arc.lat) / 180) * rect.height;
          const d = Math.hypot(px - x, py - y);
          if (d < bestD) { bestD = d; best = arc; }
        }
        this.selectArc(best ? best.id : null, false);
        if (this.cb.onSelectArc) this.cb.onSelectArc(best);
      });
    }

    _applyModeVisibility() {
      if (this.canvas3d) this.canvas3d.style.display = this.mode === '3d' ? 'block' : 'none';
      if (this.canvas2d) this.canvas2d.style.display = this.mode === '2d' ? 'block' : 'none';
      this.labelLayer.style.display = this.mode === '3d' ? 'block' : 'none';
    }

    setMode(mode) {
      if (mode === '3d' && !this.webglOk) return '2d';
      this.mode = mode === '2d' ? '2d' : '3d';
      this._applyModeVisibility();
      this._resize();
      return this.mode;
    }

    setAutoRotate(on) {
      this.autoRotate = Boolean(on);
    }

    setTheme(theme) {
      const next = theme === 'light' ? 'light' : 'dark';
      if (this.theme === next) return;
      this.theme = next;
      if (this.webglOk) {
        const { mapCanvas, specCanvas } = buildEarthTextures(this.theme);
        if (this.earthTex) this.earthTex.dispose();
        if (this.specTex) this.specTex.dispose();
        this.earthTex = new THREE.CanvasTexture(mapCanvas);
        this.earthTex.anisotropy = Math.min(8, this.renderer.capabilities.getMaxAnisotropy());
        this.specTex = new THREE.CanvasTexture(specCanvas);
        this.earthMat.map = this.earthTex;
        this.earthMat.specularMap = this.specTex;
        this.earthMat.needsUpdate = true;
        const c = new THREE.Color(next === 'light' ? 0x0284c7 : 0x38bdf8);
        this.innerAtmoMat.uniforms.uColor.value = c;
        this.outerAtmoMat.uniforms.uColor.value = new THREE.Color(next === 'light' ? 0x38bdf8 : 0x0ea5e9);
        this.orbitRingMat.color = c;
        this.orbitTickMat.color = c;
        this.stars.visible = next !== 'light';
      }
    }

    focusLatLon(lat, lon) {
      const lonRad = lon * (Math.PI / 180);
      const latRad = lat * (Math.PI / 180);
      this.velX = 0;
      this.velY = 0;
      this.targetRotY = -lonRad - Math.PI / 2;
      this.targetRotX = Math.max(-1.1, Math.min(1.1, latRad));
    }

    selectArc(arcId, fly) {
      this.selectedArcId = arcId;
      if (fly && arcId) {
        const found = this.arcs.find((a) => a.id === arcId);
        if (found) this.focusLatLon(found.lat, found.lon);
      }
      this._rebuild3DOverlays();
    }

    setData(home, arcs) {
      const firstLoad = !this._focusedHomeOnce;
      this.home = home || this.home;
      this.arcs = Array.isArray(arcs) ? arcs : [];
      if (firstLoad && this.home) {
        this._focusedHomeOnce = true;
        this.focusLatLon(this.home.lat, this.home.lon);
      }
      if (this.webglOk) {
        this._rebuild3DOverlays();
      }
    }

    _clearGroup(g) {
      while (g.children.length > 0) {
        const ch = g.children.pop();
        if (ch.geometry) ch.geometry.dispose();
        if (ch.material) {
          if (Array.isArray(ch.material)) ch.material.forEach((m) => m.dispose());
          else ch.material.dispose();
        }
      }
    }

    _addSurfacePillar(vec, height, radius, color, opacity) {
      const normal = vec.clone().normalize();
      const geo = new THREE.CylinderGeometry(radius * 0.35, radius, height, 8, 1, false);
      const mat = new THREE.MeshBasicMaterial({
        color,
        transparent: true,
        opacity,
        blending: THREE.AdditiveBlending,
      });
      const mesh = new THREE.Mesh(geo, mat);
      const mid = normal.clone().multiplyScalar(1.004 + height * 0.5);
      mesh.position.copy(mid);
      mesh.quaternion.setFromUnitVectors(new THREE.Vector3(0, 1, 0), normal);
      this.beaconGroup.add(mesh);
    }

    _rebuild3DOverlays() {
      if (!this.webglOk) return;
      this._clearGroup(this.arcGroup);
      this._clearGroup(this.beaconGroup);
      this._clearGroup(this.packetGroup);
      this.labelLayer.innerHTML = '';
      this.arcPackets = [];
      this.pickTargets = [];
      this.pulseMeshes = [];
      this.labelNodes = [];

      const homeVec = latLonToVec3(this.home.lat, this.home.lon, 1.005);

      // Home gold beacon + vertical needle + dual pulsing radar ring
      const homeDot = new THREE.Mesh(
        new THREE.SphereGeometry(0.02, 16, 16),
        new THREE.MeshBasicMaterial({ color: 0xfef08a })
      );
      homeDot.position.copy(homeVec);
      this.beaconGroup.add(homeDot);
      this._addSurfacePillar(homeVec, 0.085, 0.008, new THREE.Color(0xfde047), 0.9);

      for (let k = 0; k < 2; k++) {
        const homeRing = new THREE.Mesh(
          new THREE.RingGeometry(0.024, 0.036, 32),
          new THREE.MeshBasicMaterial({
            color: 0xfde047,
            side: THREE.DoubleSide,
            transparent: true,
            opacity: 0.75,
            blending: THREE.AdditiveBlending,
          })
        );
        homeRing.position.copy(homeVec.clone().multiplyScalar(1.003));
        homeRing.lookAt(homeVec.clone().multiplyScalar(2));
        this.beaconGroup.add(homeRing);
        this.pulseMeshes.push({ mesh: homeRing, phase: k * Math.PI, maxScale: 2.3 });
      }

      // Floating Home Label
      const homeEl = document.createElement('div');
      homeEl.className = 'globe-label home';
      homeEl.textContent = this.home.label || 'Local';
      this.labelLayer.appendChild(homeEl);
      this.labelNodes.push({ el: homeEl, localPos: homeVec.clone().multiplyScalar(1.06) });

      for (let i = 0; i < this.arcs.length; i++) {
        const arc = this.arcs[i];
        const destVec = latLonToVec3(arc.lat, arc.lon, 1.005);
        const colorHex = catColor(arc.category);
        const color = new THREE.Color(colorHex);
        const isSel = this.selectedArcId && this.selectedArcId === arc.id;
        const dimmed = this.selectedArcId && !isSel;

        // Elevated Cubic/Quadratic Bezier curve
        const dist = homeVec.distanceTo(destVec);
        const mid = homeVec.clone().add(destVec).multiplyScalar(0.5);
        const lift = 1.0 + Math.min(0.55, 0.14 + dist * 0.28);
        mid.normalize().multiplyScalar(lift);

        const curve = new THREE.QuadraticBezierCurve3(homeVec, mid, destVec);

        // Volumetric 3D TubeGeometry ribbon (far crisper than 1px WebGL lines!)
        const tubeRadius = (isSel ? 0.0065 : Math.min(0.0052, 0.0026 + Math.log2(1 + arc.count) * 0.0007));
        const tubeGeo = new THREE.TubeGeometry(curve, 48, tubeRadius, 6, false);
        const tubeMat = new THREE.MeshBasicMaterial({
          color,
          transparent: true,
          opacity: dimmed ? 0.14 : (isSel ? 0.92 : 0.62),
          blending: THREE.AdditiveBlending,
        });
        const tube = new THREE.Mesh(tubeGeo, tubeMat);
        tube.userData = { arc };
        this.arcGroup.add(tube);
        this.pickTargets.push(tube);

        // 3D Vertical light pillar rising from destination
        const pillarH = Math.min(0.18, 0.045 + Math.log2(1 + arc.count) * 0.032) * (isSel ? 1.3 : 1);
        this._addSurfacePillar(destVec, pillarH, 0.0085, color, dimmed ? 0.2 : 0.85);

        // Destination core beacon
        const dotSize = Math.min(0.026, 0.013 + Math.log2(1 + arc.count) * 0.004) * (isSel ? 1.3 : 1);
        const dot = new THREE.Mesh(
          new THREE.SphereGeometry(dotSize, 14, 14),
          new THREE.MeshBasicMaterial({ color, transparent: true, opacity: dimmed ? 0.3 : 0.98 })
        );
        dot.position.copy(destVec);
        dot.userData = { arc };
        this.beaconGroup.add(dot);
        this.pickTargets.push(dot);

        // Generous invisible pick sphere
        const hitSphere = new THREE.Mesh(
          new THREE.SphereGeometry(0.058, 8, 8),
          new THREE.MeshBasicMaterial({ visible: false })
        );
        hitSphere.position.copy(destVec);
        hitSphere.userData = { arc };
        this.beaconGroup.add(hitSphere);
        this.pickTargets.push(hitSphere);

        // Pulsing radar ring tangent to sphere
        const ring = new THREE.Mesh(
          new THREE.RingGeometry(dotSize * 1.15, dotSize * 1.75, 24),
          new THREE.MeshBasicMaterial({
            color,
            side: THREE.DoubleSide,
            transparent: true,
            opacity: dimmed ? 0.1 : 0.65,
            blending: THREE.AdditiveBlending,
          })
        );
        ring.position.copy(destVec.clone().multiplyScalar(1.003));
        ring.lookAt(destVec.clone().multiplyScalar(2));
        this.beaconGroup.add(ring);
        this.pulseMeshes.push({ mesh: ring, phase: (i * 0.85) % (Math.PI * 2), maxScale: 2.1 });

        // Comet-tail glowing data pulses flying along the arc
        const pCount = Math.min(3, 1 + Math.floor(arc.count / 5));
        for (let k = 0; k < pCount; k++) {
          const trail = [];
          for (let seg = 0; seg < 4; seg++) {
            const r = (isSel ? 0.015 : 0.0115) * (1 - seg * 0.2);
            const segMesh = new THREE.Mesh(
              new THREE.SphereGeometry(r, 8, 8),
              new THREE.MeshBasicMaterial({
                color: seg === 0 ? 0xffffff : color,
                transparent: true,
                opacity: dimmed ? 0.1 : (0.95 - seg * 0.22),
                blending: THREE.AdditiveBlending,
              })
            );
            this.packetGroup.add(segMesh);
            trail.push(segMesh);
          }
          this.arcPackets.push({
            trail,
            curve,
            t: (i * 0.19 + k / pCount) % 1,
            speed: 0.17 + Math.min(0.24, arc.count * 0.012),
          });
        }

        // Floating 3D-projected city callout label (top 8 arcs or selected; skip if overlapping home node)
        const nearHome = Math.abs(arc.lat - this.home.lat) < 0.8 && Math.abs(arc.lon - this.home.lon) < 0.8;
        if ((i < 8 || isSel) && (!nearHome || isSel)) {
          const el = document.createElement('div');
          el.className = 'globe-label' + (arc.category === 'notable' ? ' warn' : '') + (isSel ? ' sel' : '');
          el.textContent = `${arc.city} · ${arc.count}`;
          this.labelLayer.appendChild(el);
          this.labelNodes.push({
            el,
            localPos: destVec.clone().normalize().multiplyScalar(1.02 + pillarH),
          });
        }
      }
    }

    _updateFloatingLabels() {
      if (!this.labelNodes.length) return;
      const w = this.container.clientWidth;
      const h = this.container.clientHeight;
      const worldPos = new THREE.Vector3();
      const normalWorld = new THREE.Vector3();
      const camDir = new THREE.Vector3();

      for (const item of this.labelNodes) {
        worldPos.copy(item.localPos).applyMatrix4(this.root.matrixWorld);
        normalWorld.copy(item.localPos).normalize().transformDirection(this.root.matrixWorld);
        camDir.copy(this.camera.position).sub(worldPos).normalize();
        const facing = normalWorld.dot(camDir);

        if (facing <= 0.08) {
          item.el.style.opacity = '0';
          continue;
        }
        worldPos.project(this.camera);
        const sx = (worldPos.x * 0.5 + 0.5) * w;
        const sy = (-worldPos.y * 0.5 + 0.5) * h;
        item.el.style.transform = `translate(-50%, -100%) translate(${sx.toFixed(1)}px, ${(sy - 6).toFixed(1)}px)`;
        item.el.style.opacity = String(Math.min(1, (facing - 0.08) * 2.4).toFixed(2));
      }
    }

    _bindResize() {
      const ro = new ResizeObserver(() => this._resize());
      ro.observe(this.container);
      this._resize();
    }

    _resize() {
      const w = Math.max(200, this.container.clientWidth);
      const h = Math.max(200, this.container.clientHeight);
      if (this.webglOk && this.renderer) {
        this.renderer.setSize(w, h, false);
        this.camera.aspect = w / h;
        this.camera.updateProjectionMatrix();
      }
      if (this.canvas2d) {
        const dpr = Math.min(window.devicePixelRatio || 1, 2);
        this.canvas2d.width = Math.floor(w * dpr);
        this.canvas2d.height = Math.floor(h * dpr);
        this.ctx2d.setTransform(dpr, 0, 0, dpr, 0, 0);
      }
    }

    _render2D(nowSec) {
      const ctx = this.ctx2d;
      const w = this.container.clientWidth;
      const h = this.container.clientHeight;
      if (!w || !h) return;
      const isLight = this.theme === 'light';

      ctx.clearRect(0, 0, w, h);
      ctx.fillStyle = isLight ? '#e6effa' : '#060e1f';
      ctx.fillRect(0, 0, w, h);

      // Graticule
      ctx.strokeStyle = isLight ? 'rgba(30,64,115,0.08)' : 'rgba(56,189,248,0.08)';
      ctx.lineWidth = 1;
      for (let i = 1; i < 12; i++) {
        ctx.beginPath();
        ctx.moveTo((w * i) / 12, 0);
        ctx.lineTo((w * i) / 12, h);
        ctx.stroke();
      }
      for (let j = 1; j < 6; j++) {
        ctx.beginPath();
        ctx.moveTo(0, (h * j) / 6);
        ctx.lineTo(w, (h * j) / 6);
        ctx.stroke();
      }

      // Natural Earth land polygons
      ctx.beginPath();
      for (const poly of window.NET_ATLAS_CONTINENTS || []) {
        tracePolyClosed(ctx, poly, w, h);
      }
      ctx.fillStyle = isLight ? '#c2d4ec' : '#112642';
      ctx.fill();
      ctx.strokeStyle = isLight ? 'rgba(2,132,199,0.55)' : 'rgba(56,189,248,0.5)';
      ctx.lineWidth = 1;
      ctx.stroke();

      const px = (lon) => ((lon + 180) / 360) * w;
      const py = (lat) => ((90 - lat) / 180) * h;
      const hx = px(this.home.lon);
      const hy = py(this.home.lat);

      for (let i = 0; i < this.arcs.length; i++) {
        const arc = this.arcs[i];
        const dx = px(arc.lon);
        const dy = py(arc.lat);
        const mx = (hx + dx) / 2;
        const my = Math.min(hy, dy) - Math.min(110, Math.hypot(dx - hx, dy - hy) * 0.25);
        const col = catColor(arc.category);
        const isSel = this.selectedArcId === arc.id;

        ctx.beginPath();
        ctx.moveTo(hx, hy);
        ctx.quadraticCurveTo(mx, my, dx, dy);
        ctx.strokeStyle = col;
        ctx.globalAlpha = this.selectedArcId && !isSel ? 0.18 : 0.78;
        ctx.lineWidth = isSel ? 2.5 : 1.5;
        ctx.stroke();

        const t = (nowSec * 0.26 + i * 0.17) % 1;
        const omt = 1 - t;
        const bx = omt * omt * hx + 2 * omt * t * mx + t * t * dx;
        const by = omt * omt * hy + 2 * omt * t * my + t * t * dy;
        ctx.globalAlpha = 0.95;
        ctx.fillStyle = '#ffffff';
        ctx.beginPath();
        ctx.arc(bx, by, 2.6, 0, Math.PI * 2);
        ctx.fill();

        ctx.fillStyle = col;
        ctx.beginPath();
        ctx.arc(dx, dy, Math.min(7, 3.2 + Math.log2(1 + arc.count)), 0, Math.PI * 2);
        ctx.fill();
      }

      ctx.globalAlpha = 1;
      ctx.fillStyle = '#fde047';
      ctx.beginPath();
      ctx.arc(hx, hy, 5, 0, Math.PI * 2);
      ctx.fill();
    }

    _startLoop() {
      let lastTs = performance.now();
      const tick = (ts) => {
        requestAnimationFrame(tick);
        const dt = Math.min(0.05, (ts - lastTs) / 1000);
        lastTs = ts;
        const nowSec = ts / 1000;

        if (this.mode === '2d' || !this.webglOk) {
          this._render2D(nowSec);
          return;
        }

        // Smooth fly-to, physics inertia, or gentle auto-rotate
        if (this.targetRotY !== null && this.targetRotX !== null) {
          this.rotY += (this.targetRotY - this.rotY) * Math.min(1, dt * 4.5);
          this.rotX += (this.targetRotX - this.rotX) * Math.min(1, dt * 4.5);
          if (Math.abs(this.targetRotY - this.rotY) < 0.004 && Math.abs(this.targetRotX - this.rotX) < 0.004) {
            this.targetRotY = null;
            this.targetRotX = null;
          }
        } else if (!this.dragging) {
          if (Math.abs(this.velY) > 0.0001 || Math.abs(this.velX) > 0.0001) {
            this.rotY += this.velY;
            this.rotX = Math.max(-1.25, Math.min(1.25, this.rotX + this.velX));
            this.velY *= 0.92;
            this.velX *= 0.92;
          } else if (this.autoRotate && !this.selectedArcId) {
            this.rotY += dt * 0.095;
          }
        }

        this.zoom += (this.targetZoom - this.zoom) * Math.min(1, dt * 8);
        this.camera.position.z = this.zoom;

        this.root.rotation.y = this.rotY;
        this.root.rotation.x = this.rotX;
        if (this.orbitRing) this.orbitRing.rotation.y = nowSec * 0.06;

        // Animate comet-tail packets
        for (const p of this.arcPackets) {
          p.t = (p.t + dt * p.speed) % 1;
          for (let seg = 0; seg < p.trail.length; seg++) {
            const st = Math.max(0, p.t - seg * 0.022);
            const pos = p.curve.getPoint(st);
            p.trail[seg].position.copy(pos);
            p.trail[seg].visible = p.t - seg * 0.022 >= 0;
          }
        }

        // Animate expanding radar rings
        for (const pm of this.pulseMeshes) {
          const cycle = (nowSec * 0.55 + pm.phase / (Math.PI * 2)) % 1;
          const s = 1 + cycle * (pm.maxScale - 1);
          pm.mesh.scale.set(s, s, 1);
          pm.mesh.material.opacity = (1 - cycle) * 0.72;
        }

        this.root.updateMatrixWorld();
        this._updateFloatingLabels();
        this.renderer.render(this.scene, this.camera);
      };
      requestAnimationFrame(tick);
    }
  }

  window.NetAtlasGlobe = GlobeView;
})();
