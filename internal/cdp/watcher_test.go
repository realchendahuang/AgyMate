package cdp

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/instances"
)

func TestFormatResetCountdown(t *testing.T) {
	if got := FormatResetCountdown(0); got != "" {
		t.Fatalf("FormatResetCountdown(0) = %q, want empty", got)
	}
	if got := FormatResetCountdown(-10); got != "" {
		t.Fatalf("FormatResetCountdown(-10) = %q, want empty", got)
	}
	if got := FormatResetCountdown(time.Now().Unix() - 5); got != "即将重置" {
		t.Fatalf("expired reset = %q, want 即将重置", got)
	}

	cases := []struct {
		diff int64
		want string
	}{
		{diff: 0, want: "即将重置"},
		{diff: -60, want: "即将重置"},
		{diff: 35, want: "不足1分钟"},
		{diff: 15 * 60, want: "15分钟"},
		{diff: 3 * 3600, want: "3小时"},
		{diff: 3600 + 17*60, want: "1小时17分"},
		{diff: 2 * 86400, want: "2天"},
		{diff: 6*86400 + 20*3600 + 12*60, want: "6天20小时"},
	}
	for _, tc := range cases {
		if got := formatResetDiff(tc.diff); got != tc.want {
			t.Errorf("formatResetDiff(%d) = %q, want %q", tc.diff, got, tc.want)
		}
	}
}

func TestEmbeddedHUDScriptContract(t *testing.T) {
	mustContain := []string{
		"agymate-hud-host",
		"agymate-overlay-host",
		"data-agymate-composer-host",
		"agymate_hud_pos_v1",
		"data-dock",
		"data-theme",
		"data-layout",
		">上下文<",
		">轮次<",
		">配额<",
		">用量<",
		"dot-grid",
		"curve-svg",
		"ring-row",
		"q-ring-arc",
		"kpi-strip",
		"hm-wrap",
		"turn-item",
		"控制台",
	}
	for _, token := range mustContain {
		if !strings.Contains(hudScript, token) {
			t.Errorf("embedded hud.js missing expected token %q", token)
		}
	}

	mustNotContain := []string{
		"Ctx --",
		"`Ctx ",
		"data.position || 'bottom-right'",
		">×<",
	}
	for _, bad := range mustNotContain {
		if strings.Contains(hudScript, bad) {
			t.Errorf("embedded hud.js still contains legacy token %q", bad)
		}
	}
}

func TestHUDOverlayDoesNotBlockWindowDrag(t *testing.T) {
	extractBlock := func(startMarker, endMarker string) string {
		t.Helper()
		start := strings.Index(hudScript, startMarker)
		if start < 0 {
			t.Fatalf("missing marker %q in hud.js", startMarker)
		}
		rest := hudScript[start+len(startMarker):]
		end := strings.Index(rest, endMarker)
		if end < 0 {
			t.Fatalf("missing end marker %q after %q in hud.js", endMarker, startMarker)
		}
		return rest[:end]
	}

	themeVars := extractBlock("const THEME_VARS_CSS = `", "`;")
	if strings.Contains(themeVars, "-webkit-app-region: no-drag") {
		t.Errorf("THEME_VARS_CSS must not set -webkit-app-region: no-drag on shared :host")
	}

	topbarHost := extractBlock("const TOPBAR_CSS = `", "}")
	if !strings.Contains(topbarHost, "-webkit-app-region: no-drag") {
		t.Errorf("TOPBAR_CSS :host must keep -webkit-app-region: no-drag")
	}

	composerHost := extractBlock("const COMPOSER_CSS = `", "}")
	if !strings.Contains(composerHost, "-webkit-app-region: no-drag") {
		t.Errorf("COMPOSER_CSS :host must keep -webkit-app-region: no-drag")
	}

	overlayHost := extractBlock("const OVERLAY_CSS = `", "}")
	if strings.Contains(overlayHost, "inset: 0") {
		t.Errorf("OVERLAY_CSS :host must not span the full viewport with inset: 0")
	}
	if strings.Contains(overlayHost, "-webkit-app-region: no-drag") {
		t.Errorf("OVERLAY_CSS :host must not set -webkit-app-region: no-drag")
	}

	popOpen := extractBlock(".pop.open {", "}")
	if !strings.Contains(popOpen, "-webkit-app-region: no-drag") {
		t.Errorf(".pop.open must set -webkit-app-region: no-drag so open popovers stay clickable")
	}
}

func TestHUDScriptDOMBehaviorWithNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping JS DOM harness")
	}

	harness := `
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');

const code = fs.readFileSync('hud.js', 'utf8');

const storage = new Map([
  ['agymate_hud_pos_v1', JSON.stringify({ left: 920, top: 760 })],
]);
const localStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
};

function makeEl(tag, ownerShadow) {
  const listeners = {};
  const classSet = new Set();
  const attrs = new Map();
  let _rect = { left: 1000, top: 6, right: 1200, bottom: 34, width: 200, height: 28 };
  const el = {
    tagName: String(tag || 'DIV').toUpperCase(),
    id: '',
    title: '',
    href: '',
    dataset: {},
    style: { cssText: '' },
    children: [],
    parentElement: null,
    parentNode: null,
    isConnected: true,
    shadowRoot: null,
    _html: '',
    _text: '',
    offsetWidth: 240,
    offsetHeight: 70,
    get firstElementChild() { return this.children[0] || null; },
    get lastElementChild() { return this.children[this.children.length - 1] || null; },
    get firstChild() { return this.children[0] || null; },
    get nextElementSibling() {
      if (!this.parentElement) return null;
      const arr = this.parentElement.children;
      const i = arr.indexOf(this);
      return i >= 0 && i + 1 < arr.length ? arr[i + 1] : null;
    },
    get className() { return Array.from(classSet).join(' '); },
    set className(v) {
      classSet.clear();
      String(v || '').split(/\s+/).filter(Boolean).forEach((c) => classSet.add(c));
    },
    classList: {
      add: (...cs) => cs.forEach((c) => c && classSet.add(c)),
      remove: (...cs) => cs.forEach((c) => classSet.delete(c)),
      toggle: (c, force) => {
        if (force === undefined) {
          if (classSet.has(c)) { classSet.delete(c); return false; }
          classSet.add(c); return true;
        }
        if (force) classSet.add(c); else classSet.delete(c);
        return Boolean(force);
      },
      contains: (c) => classSet.has(c),
    },
    setAttribute(k, v) {
      attrs.set(k, String(v));
      if (ownerShadow && ownerShadow._byAttr) {
        if (!ownerShadow._byAttr.has(k)) ownerShadow._byAttr.set(k, new Set());
        ownerShadow._byAttr.get(k).add(this);
      }
      if (!ownerShadow) {
        if (!document._byAttr.has(k)) document._byAttr.set(k, new Set());
        document._byAttr.get(k).add(this);
      }
    },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    hasAttribute(k) { return attrs.has(k); },
    get innerHTML() { return this._html; },
    set innerHTML(v) {
      this._html = String(v || '');
      if (ownerShadow) {
        const re = /<([a-zA-Z0-9-]+)([^>]*)>/g;
        let m;
        while ((m = re.exec(this._html)) !== null) {
          const rawAttrs = m[2];
          const idM = rawAttrs.match(/\bid="([^"]+)"/);
          const tabM = rawAttrs.match(/\bdata-tab="([^"]+)"/);
          const clsM = rawAttrs.match(/\bclass="([^"]+)"/);
          if (!idM && !tabM) continue;
          const id = idM ? idM[1] : '';
          let child = id && ownerShadow._byId.get(id);
          if (!child) {
            child = makeEl(m[1], ownerShadow);
            if (id) {
              child.id = id;
              ownerShadow._byId.set(id, child);
            }
            if (clsM) child.className = clsM[1];
            if (tabM) child.setAttribute('data-tab', tabM[1]);
            if (clsM && clsM[1].includes('tab')) ownerShadow._tabs.push(child);
            if (clsM && clsM[1].includes('unit')) ownerShadow._units.push(child);
          }
        }
      }
    },
    get textContent() { return this._text; },
    set textContent(v) { this._text = String(v ?? ''); },
    appendChild(ch) {
      if (ch.parentElement && ch.parentElement.children) {
        const idx = ch.parentElement.children.indexOf(ch);
        if (idx >= 0) ch.parentElement.children.splice(idx, 1);
      }
      ch.parentElement = this;
      ch.parentNode = this;
      ch.isConnected = true;
      this.children.push(ch);
      if (ch.id && !ownerShadow) document._byId.set(ch.id, ch);
      return ch;
    },
    insertBefore(ch, ref) {
      if (ch.parentElement && ch.parentElement.children) {
        const idx = ch.parentElement.children.indexOf(ch);
        if (idx >= 0) ch.parentElement.children.splice(idx, 1);
      }
      const ridx = this.children.indexOf(ref);
      if (ridx >= 0) this.children.splice(ridx, 0, ch);
      else this.children.push(ch);
      ch.parentElement = this;
      ch.parentNode = this;
      ch.isConnected = true;
      if (ch.id && !ownerShadow) document._byId.set(ch.id, ch);
      return ch;
    },
    contains(target) {
      let cur = target;
      while (cur) {
        if (cur === this) return true;
        cur = cur.parentElement;
      }
      return false;
    },
    remove() {
      this.isConnected = false;
      if (this.parentElement && this.parentElement.children) {
        const i = this.parentElement.children.indexOf(this);
        if (i >= 0) this.parentElement.children.splice(i, 1);
      }
      this.parentElement = null;
      if (document._byId.get(this.id) === this) document._byId.delete(this.id);
    },
    attachShadow() {
      const sr = {
        _byId: new Map(),
        _byAttr: new Map(),
        _tabs: [],
        _units: [],
        adoptedStyleSheets: null,
        appendChild: (ch) => { sr.root = ch; },
        getElementById: (id) => sr._byId.get(id) || null,
        querySelectorAll: (sel) => {
          if (sel === '.tab[data-tab]') return sr._tabs;
          if (sel === '.unit') return sr._units;
          return [];
        },
      };
      this.shadowRoot = sr;
      return sr;
    },
    setRect(r) { _rect = Object.assign({}, _rect, r); },
    getBoundingClientRect() { return _rect; },
    querySelector(sel) {
      if (sel === '[data-testid="pane-titlebar-toolbar"]') return this.children.find((c) => c.getAttribute('data-testid') === 'pane-titlebar-toolbar') || null;
      if (sel === ':scope > div.flex.min-w-0.flex-1') return this.children[0] || null;
      return null;
    },
    querySelectorAll() { return []; },
    closest(sel) {
      if (sel === '.tab[data-tab]' && this.getAttribute('data-tab')) return this;
      if (sel === '#pop-refresh' && this.id === 'pop-refresh') return this;
      if (sel === '#pop-sidecar' && this.id === 'pop-sidecar') return this;
      return null;
    },
    addEventListener(type, fn) { (listeners[type] = listeners[type] || []).push(fn); },
    dispatch(type, extra = {}) {
      const ev = Object.assign({
        type, button: 0, target: this, stopPropagation() {}, composedPath: () => [this],
      }, extra);
      for (const fn of (listeners[type] || [])) fn(ev);
    },
  };
  return el;
}

const winListeners = {};
const docListeners = {};
let currentShadow = null;
let fakeTitlebar = null;
let fakeToolbar = null;
let fakeFooter = null;
let mockBg = 'rgb(255, 255, 255)';
let mockColorScheme = 'light';

const document = {
  _byId: new Map(),
  _byAttr: new Map(),
  documentElement: {
    getAttribute: () => '',
    appendChild(el) {
      el.isConnected = true;
      if (el.id) document._byId.set(el.id, el);
      return el;
    },
  },
  body: null,
  getElementById: (id) => document._byId.get(id) || null,
  querySelector(sel) {
    if (sel === '[class*="@container/titlebar"]') return fakeTitlebar;
    return null;
  },
  querySelectorAll(sel) {
    const walk = (node, out = []) => {
      if (!node || !Array.isArray(node.children)) return out;
      for (const ch of node.children) {
        out.push(ch);
        walk(ch, out);
      }
      return out;
    };
    const roots = [document.documentElement, document.body, fakeTitlebar, fakeFooter].filter(Boolean);
    const all = [];
    for (const r of roots) walk(r, all);
    if (sel === '[data-agymate-composer-host]') {
      return all.filter((n) => n.hasAttribute && n.hasAttribute('data-agymate-composer-host'));
    }
    if (sel.includes('agy-composer-footer')) return fakeFooter ? [fakeFooter] : [];
    return [];
  },
  createElement(tag) {
    const el = makeEl(tag, currentShadow);
    const origAttach = el.attachShadow.bind(el);
    el.attachShadow = (opts) => {
      const sr = origAttach(opts);
      currentShadow = sr;
      return sr;
    };
    return el;
  },
  addEventListener(type, fn, opts) {
    if (opts && opts.signal) {
      opts.signal.addEventListener('abort', () => {
        docListeners[type] = (docListeners[type] || []).filter((f) => f !== fn);
      });
    }
    (docListeners[type] = docListeners[type] || []).push(fn);
  },
  dispatch(type, ev = {}) { for (const fn of (docListeners[type] || [])) fn(ev); },
};
document.body = makeEl('body', null);

// Build realistic Antigravity titlebar + composer footer
fakeTitlebar = makeEl('div', null);
fakeTitlebar.setRect({ left: 260, top: 0, right: 1352, bottom: 40, width: 1092, height: 40 });
const crumb = makeEl('div', null);
crumb.setRect({ left: 265, top: 6, right: 480, bottom: 34, width: 215, height: 28 });
fakeToolbar = makeEl('div', null);
fakeToolbar.setAttribute('data-testid', 'pane-titlebar-toolbar');
const nativeBtnCluster = makeEl('div', null);
nativeBtnCluster.setRect({ left: 1176, top: 6, right: 1352, bottom: 34, width: 176, height: 28 });
fakeToolbar.appendChild(nativeBtnCluster);
fakeTitlebar.appendChild(crumb);
fakeTitlebar.appendChild(fakeToolbar);

fakeFooter = makeEl('div', null);
fakeFooter.className = 'agy-composer-footer';
const footerLeft = makeEl('div', null);
footerLeft.className = 'flex min-w-0 flex-1 items-center';
const modelBtn = makeEl('button', null);
footerLeft.appendChild(modelBtn);
fakeFooter.appendChild(footerLeft);

const window = {
  innerWidth: 1352,
  innerHeight: 798,
  localStorage,
  document,
  AbortController,
  setTimeout,
  clearTimeout,
  requestAnimationFrame: (fn) => setTimeout(fn, 0),
  cancelAnimationFrame: clearTimeout,
  getComputedStyle: (el) => {
    if (el === document.documentElement) return { colorScheme: mockColorScheme, backgroundColor: mockBg };
    return { backgroundColor: mockBg };
  },
  location: { pathname: '/c/11111111-2222-3333-4444-555555555555' },
  addEventListener(type, fn, opts) {
    if (opts && opts.signal) {
      opts.signal.addEventListener('abort', () => {
        winListeners[type] = (winListeners[type] || []).filter((f) => f !== fn);
      });
    }
    (winListeners[type] = winListeners[type] || []).push(fn);
  },
  dispatch(type, ev = {}) { for (const fn of (winListeners[type] || [])) fn(ev); },
};

const ctx = vm.createContext({
  window, document, localStorage, AbortController,
  getComputedStyle: window.getComputedStyle,
  location: window.location,
  setTimeout, clearTimeout,
  requestAnimationFrame: window.requestAnimationFrame,
  cancelAnimationFrame: window.cancelAnimationFrame,
  Math, Date, Number, String, Boolean, Array, JSON, RegExp, Set, Map,
});

vm.runInContext(code, ctx);

// 1. Legacy v1 bottom-right cache purged
assert.strictEqual(storage.has('agymate_hud_pos_v1'), false, 'v1 pos cache should be purged');

// 2. Push rich HUDData -> mounts in titlebar (data-dock="flow"), light theme, wide layout, composer inline capsule
const sampleData = {
  instanceId: 'p4',
  badge: 'P4',
  account: 'user@example.com',
  planName: 'Google AI Ultra',
  state: 'running',
  stateLabel: '运行中',
  position: 'top-right',
  hubUrl: 'http://127.0.0.1:3778',
  activeCascadeId: '11111111-2222-3333-4444-555555555555',
  activeTitle: 'UI 集大成改造',
  activeModel: 'Gemini 4 Carbon (High)',
  burnHint: 'Claude 5小时限额预计 2小时耗尽',
  contextUsed: 180000,
  contextMax: 512000,
  contextPct: 35.15,
  contextWarnPct: 80,
  compacted: false,
  checkpointIndex: -1,
  quotaLabel: '5小时',
  quotaPct: 74.0,
  todayCostLabel: '¥12.80',
  todayTokens: 425000,
  cacheHitRate: 86.4,
  cacheSavedLabel: '¥36.20',
  lastTps: 64.5,
  lastTtftMs: 1200,
  lastPrefillTps: 28000,
  colabLabel: '2台实例 · 1.96/小时 · 1800 CCU',
  colabBurning: true,
  buckets: [
    { id: 'gemini-5h', group: 'Gemini', name: 'Gemini · 5小时限额', window: '5h', pct: 74.0, resetLeft: '1小时17分', trend: [100, 92, 85, 74] },
    { id: 'gemini-weekly', group: 'Gemini', name: 'Gemini · 周配额', window: 'weekly', pct: 93.4, resetLeft: '6天20小时', trend: [98, 95, 93.4] },
    { id: 'claude-5h', group: 'Claude / GPT', name: 'Claude / GPT · 5小时限额', window: '5h', pct: 100.0, disabled: true, resetLeft: '4小时59分', burnHint: '受上级窗口限制，暂不适用' },
    { id: 'claude-weekly', group: 'Claude / GPT', name: 'Claude / GPT · 周配额', window: 'weekly', pct: 22.0, resetLeft: '1天1小时', trend: [40, 30, 22] },
  ],
  accounts: [
    { email: 'user@example.com', planName: 'Google AI Ultra', tightestPct: 0, active: true, runningSlots: 1 },
    { email: 'alt@example.com', planName: 'Google AI Pro', tightestPct: 88, active: false, runningSlots: 0 },
  ],
  breakdown: [
    { key: 'system', name: '系统提示词', tokens: 17500 },
    { key: 'tools', name: '工具定义', tokens: 7600 },
    { key: 'user', name: '用户输入', tokens: 50000 },
    { key: 'agent', name: '模型回复', tokens: 80000 },
    { key: 'tool_output', name: '工具结果', tokens: 24900 },
  ],
  cascadeContexts: {
    '11111111-2222-3333-4444-555555555555': {
      cascadeId: '11111111-2222-3333-4444-555555555555',
      title: 'UI 集大成改造',
      model: 'Gemini 4 Carbon (High)',
      used: 180000,
      max: 512000,
      pct: 35.15,
      lastTps: 64.5,
      lastTtftMs: 1200,
      cacheHitRate: 86.4,
    },
  },
  recentTurns: [
    { turn: 1, promptTokens: 90000, contextDelta: 90000, outputTokens: 200, tps: 50.0, ttftMs: 1100, userSnippet: '分析架构' },
    { turn: 2, promptTokens: 180000, contextDelta: 90000, outputTokens: 320, tps: 64.5, ttftMs: 1200, userSnippet: '升级 HUD' },
  ],
  heatmap: Array.from({ length: 84 }, (_, idx) => ({ date: '2026-11-01', tokens: idx * 1000, calls: 2, usd: 0.5, level: idx % 5 })),
};

window.__agymateHudUpdate(sampleData);

const host = document.getElementById('agymate-hud-host');
assert(host, 'topbar host mounted');
assert.strictEqual(host.getAttribute('data-dock'), 'flow', 'docks inside native titlebar toolbar');
assert.strictEqual(host.getAttribute('data-theme'), 'light', 'matches Antigravity light mode');
assert.strictEqual(host.getAttribute('data-layout'), 'wide', 'wide layout on desktop viewport');
assert.strictEqual(host.parentElement, fakeToolbar, 'inserted into pane-titlebar-toolbar');

const sr = host.shadowRoot;
assert.strictEqual(sr.getElementById('tb-badge').textContent, 'P4');
assert.strictEqual(sr.getElementById('tb-c-val').textContent, '35%');
assert.strictEqual(sr.getElementById('tb-q-val').textContent, '74%');
assert.strictEqual(sr.getElementById('tb-tps').textContent, '64.5 t/s');

// Composer ring mounted inside footerLeft beside Turbo
const composerHosts = document.querySelectorAll('[data-agymate-composer-host]');
assert.strictEqual(composerHosts.length, 1, 'composer inline ring mounted');
assert.strictEqual(composerHosts[0].getAttribute('data-theme'), 'light');
assert.strictEqual(composerHosts[0].shadowRoot.getElementById('c-pct').textContent, '35%');
assert.strictEqual(composerHosts[0].shadowRoot.getElementById('c-tps').textContent, '64.5 t/s');

// 3. Click Topbar Context unit -> opens overlay portal Popover directly on /context tab with 100-dot grid
sr.getElementById('u-ctx').dispatch('click');
const overlay = document.getElementById('agymate-overlay-host');
assert(overlay, 'overlay portal created');
const ovSr = overlay.shadowRoot;
const pop = ovSr.getElementById('pop');
assert(pop.classList.contains('open'), 'popover opens on click');
assert(ovSr.getElementById('pop-body').innerHTML.includes('dot-grid'), 'renders /context 100-dot grid');

// Switch to 每轮遥测 tab -> renders SVG growth curve & turn items
const turnsTab = ovSr.querySelectorAll('.tab[data-tab]').find((t) => t.getAttribute('data-tab') === 'turns');
pop.dispatch('click', { target: turnsTab });
assert(ovSr.getElementById('pop-body').innerHTML.includes('curve-svg'), 'renders growth curve SVG');
assert(ovSr.getElementById('pop-body').innerHTML.includes('turn-item'), 'renders per-turn accordion');

// Switch to 配额 tab -> renders clean circular quota rings, other accounts & Colab without clutter
const quotaTab = ovSr.querySelectorAll('.tab[data-tab]').find((t) => t.getAttribute('data-tab') === 'quota');
pop.dispatch('click', { target: quotaTab });
const quotaHTML = ovSr.getElementById('pop-body').innerHTML;
assert(quotaHTML.includes('ring-row'), 'renders circular quota ring row');
assert(quotaHTML.includes('q-ring-arc'), 'renders SVG circular quota arcs');
assert(quotaHTML.includes('Gemini 5h') && quotaHTML.includes('Claude 周'), 'renders concise Tatami ring labels');
assert(!quotaHTML.includes('spark-svg'), 'omits noisy mini sparklines to match Web Console and MCP App');
assert(quotaHTML.includes('其他账号') && quotaHTML.includes('mini-ring') && !quotaHTML.includes('>user<'), 'lists only other accounts without repeating current account');
assert(quotaHTML.includes('>Colab<'), 'renders concise Colab banner');

// Exhausted 0% bucket renders empty danger ring & topbar urgent 0% alert
sampleData.buckets[3].pct = 0;
window.__agymateHudUpdate(sampleData);
assert.strictEqual(sr.getElementById('tb-q-val').textContent, '0%', 'topbar surfaces exhausted 0% quota');
assert(ovSr.getElementById('pop-body').innerHTML.includes('q-ring-arc danger empty'), '0% ring uses clean empty danger arc');

// Switch to 用量与热力 tab -> renders 12-week heatmap
const hmTab = ovSr.querySelectorAll('.tab[data-tab]').find((t) => t.getAttribute('data-tab') === 'heatmap');
pop.dispatch('click', { target: hmTab });
assert(ovSr.getElementById('pop-body').innerHTML.includes('hm-wrap'), 'renders 12-week heatmap grid');

// Escape closes popover
window.dispatch('keydown', { key: 'Escape' });
assert(!pop.classList.contains('open'), 'Escape closes popover');

// 3b. Hot-reload fingerprint persistence: reinstalling over an existing HUD must preserve __agymateHudFp
// so subsequent 3s SyncAll ticks take fast-path and never tear down an open popover.
const fp = 'agy-hud-test-fp-v2';
ctx.sampleData = sampleData;
vm.runInContext(
  '(() => {\n' +
  '  if (typeof window.__agymateHudRemove === "function") { window.__agymateHudRemove(); }\n' +
  '  delete window.__agymateHudRemove;\n' +
  code + '\n' +
  '  window.__agymateHudFp = ' + JSON.stringify(fp) + ';\n' +
  '  window.__agymateHudUpdate(sampleData);\n' +
  '})()',
  ctx
);
assert.strictEqual(window.__agymateHudFp, fp, 'hot-reload preserves __agymateHudFp');

// Also verify legacy ordering (fp set before hud.js executes while previous __agymateHudRemove exists) preserves fp
const fp2 = 'agy-hud-test-fp-v3';
vm.runInContext(
  '(() => {\n' +
  '  window.__agymateHudFp = ' + JSON.stringify(fp2) + ';\n' +
  code + '\n' +
  '  window.__agymateHudUpdate(sampleData);\n' +
  '})()',
  ctx
);
assert.strictEqual(window.__agymateHudFp, fp2, 'hud.js self-teardown does not clobber freshly assigned __agymateHudFp');

const reloadedHost = document.getElementById('agymate-hud-host');
reloadedHost.shadowRoot.getElementById('u-quota').dispatch('click');
const reloadedPop = document.getElementById('agymate-overlay-host').shadowRoot.getElementById('pop');
assert(reloadedPop.classList.contains('open'), 'popover opens after hot-reload');
for (let tick = 0; tick < 3; tick++) {
  const fastRes = vm.runInContext(
    '(() => {\n' +
    '  if (window.__agymateHudFp === ' + JSON.stringify(fp2) + ' && typeof window.__agymateHudUpdate === "function") {\n' +
    '    window.__agymateHudUpdate(sampleData);\n' +
    '    return "ok";\n' +
    '  }\n' +
    '  return "install";\n' +
    '})()',
    ctx
  );
  assert.strictEqual(fastRes, 'ok', 'subsequent sync ticks stay on fast-path');
  assert(reloadedPop.classList.contains('open'), 'popover stays open across periodic HUD updates');
}
window.dispatch('keydown', { key: 'Escape' });
assert(!reloadedPop.classList.contains('open'), 'Escape closes reloaded popover');

// 4. Narrow titlebar collapses layout to ring-only
fakeTitlebar.setRect({ left: 0, top: 0, right: 420, bottom: 40, width: 420, height: 40 });
window.dispatch('resize', {});

// 5. Fallback fixed mode when titlebar absent, dark theme adaptation, and clean removal
fakeTitlebar = null;
mockColorScheme = 'dark';
mockBg = 'rgb(24, 24, 27)';
window.__agymateHudUpdate(sampleData);
const activeHost = document.getElementById('agymate-hud-host');
assert.strictEqual(activeHost.getAttribute('data-dock'), 'fixed', 'falls back to fixed dock when no titlebar');
assert.strictEqual(activeHost.getAttribute('data-theme'), 'dark', 'adapts to dark theme dynamically');

window.__agymateHudRemove();
assert.strictEqual(document.getElementById('agymate-hud-host'), null, 'topbar host removed');
assert.strictEqual(document.getElementById('agymate-overlay-host'), null, 'overlay host removed');
assert.strictEqual(document.querySelectorAll('[data-agymate-composer-host]').length, 0, 'composer hosts removed');
`

	cmd := exec.Command(nodeBin, "-e", harness)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node HUD harness failed: %v\n%s", err, string(out))
	}
}

func TestWatcherScanSyncAndProbe(t *testing.T) {
	var mu sync.Mutex
	evalLog := make([]string, 0, 8)
	zhActive := false
	hudActive := false

	mux := http.NewServeMux()
	var srvPort int

	mux.HandleFunc("/json/list", func(w http.ResponseWriter, _ *http.Request) {
		wsURL := "ws://127.0.0.1:" + strconv.Itoa(srvPort) + "/devtools/page/tgt-1"
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"id":                   "tgt-1",
				"type":                 "page",
				"title":                "Antigravity",
				"url":                  "https://127.0.0.1:59000/",
				"webSocketDebuggerUrl": wsURL,
			},
			{
				"id":                   "tgt-worker",
				"type":                 "service_worker",
				"title":                "sw",
				"url":                  "https://127.0.0.1:59000/sw.js",
				"webSocketDebuggerUrl": wsURL,
			},
		})
	})

	mux.HandleFunc("/devtools/page/tgt-1", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		conn.SetReadLimit(16 * 1024 * 1024)

		_, msg, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		var req struct {
			ID     int `json:"id"`
			Params struct {
				Expression string `json:"expression"`
			} `json:"params"`
		}
		_ = json.Unmarshal(msg, &req)

		mu.Lock()
		expr := req.Params.Expression
		evalLog = append(evalLog, expr)
		var val any = true
		switch {
		case strings.Contains(expr, "__agyZhFp ="):
			zhActive = true
			val = "ok"
		case strings.Contains(expr, "return 'install';"):
			if hudActive {
				val = "ok"
			} else {
				val = "install"
			}
		case strings.Contains(expr, "__agymateHudFp ="):
			hudActive = true
			val = true
		case strings.Contains(expr, "__agymateHudRemove()"):
			hudActive = false
			val = nil
		case strings.Contains(expr, "Boolean(window.__agyZhFp)"):
			val = map[string]any{"zh": zhActive, "hud": hudActive}
		}
		mu.Unlock()

		resp, _ := json.Marshal(map[string]any{
			"id": req.ID,
			"result": map[string]any{
				"result": map[string]any{
					"value": val,
				},
			},
		})
		_ = conn.Write(r.Context(), websocket.MessageText, resp)
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen error: %v", err)
	}
	srvPort = ln.Addr().(*net.TCPAddr).Port
	srv := httptest.NewUnstartedServer(mux)
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	defer srv.Close()

	tmpDir := t.TempDir()
	zhScriptFile := filepath.Join(tmpDir, "inject.js")
	if err := os.WriteFile(zhScriptFile, []byte("window.__zhLoaded = 1;"), 0o644); err != nil {
		t.Fatalf("write zh script: %v", err)
	}

	cfg := config.DefaultConfig()
	cfg.CDP.Enabled = true
	cfg.CDP.ZhInject = true
	cfg.CDP.ZhScriptPath = zhScriptFile
	cfg.CDP.WindowHUD = true
	cfg.CDP.HUDPosition = "top-right"

	instList := []instances.Instance{
		{ID: "main", Label: "Antigravity", CDPPort: srvPort, Running: true},
	}

	w := NewWatcher()
	ctx := context.Background()

	targets := w.ScanTargets(ctx, instList)
	if len(targets) != 1 || targets[0].TargetID != "tgt-1" {
		t.Fatalf("ScanTargets = %+v, want single page target tgt-1", targets)
	}

	synced := w.SyncAll(ctx, instList, cfg, func(instID string) *HUDData {
		return &HUDData{
			Badge:       "主窗口",
			Account:     "dev@example.com",
			PlanName:    "Google AI Ultra",
			State:       "running",
			StateLabel:  "运行中",
			Position:    "top-right",
			ActiveTitle: "测试任务",
			BurnHint:    "速率平稳",
			Buckets: []HUDBucket{
				{Name: "5小时限额", Group: "Gemini", Window: "5h", Pct: 82.5, ResetLeft: "2小时10分"},
			},
		}
	}, false)

	if len(synced) != 1 || !synced[0].ZhInjected || !synced[0].HUDActive {
		t.Fatalf("SyncAll result = %+v, want ZhInjected=true and HUDActive=true", synced)
	}
	if len(w.LastStatus()) != 1 {
		t.Fatalf("LastStatus len = %d, want 1", len(w.LastStatus()))
	}

	probed := w.ProbeTargetStatus(ctx, instList)
	if len(probed) != 1 || !probed[0].ZhInjected || !probed[0].HUDActive {
		t.Fatalf("ProbeTargetStatus = %+v, want both active", probed)
	}

	// Second SyncAll should take lightweight HUD fast-path (no full ~60KB hud.js resend).
	mu.Lock()
	beforeFast := len(evalLog)
	mu.Unlock()
	syncedFast := w.SyncAll(ctx, instList, cfg, func(instID string) *HUDData {
		return &HUDData{Badge: "主窗口", Account: "dev@example.com", Position: "top-right"}
	}, false)
	if len(syncedFast) != 1 || !syncedFast[0].HUDActive {
		t.Fatalf("fast-path SyncAll result = %+v, want HUDActive=true", syncedFast)
	}
	mu.Lock()
	fastExprs := append([]string(nil), evalLog[beforeFast:]...)
	mu.Unlock()
	if len(fastExprs) != 1 || len(fastExprs[0]) > 4096 {
		t.Fatalf("expected single lightweight fast-path eval (<4KB), got count=%d firstLen=%d", len(fastExprs), func() int {
			if len(fastExprs) == 0 {
				return 0
			}
			return len(fastExprs[0])
		}())
	}

	// Excluding an instance via HUDInstances while WindowHUD remains true should still remove its HUD.
	cfg.CDP.HUDInstances = []string{"other-instance"}
	w.SyncAll(ctx, instList, cfg, func(instID string) *HUDData {
		return &HUDData{Badge: "主窗口", Account: "dev@example.com", Position: "top-right"}
	}, false)
	probedExcluded := w.ProbeTargetStatus(ctx, instList)
	if len(probedExcluded) != 1 || probedExcluded[0].HUDActive {
		t.Fatalf("after excluding via HUDInstances, ProbeTargetStatus = %+v, want HUDActive=false", probedExcluded)
	}

	// Re-enabling and then turning WindowHUD off should invoke __agymateHudRemove.
	cfg.CDP.HUDInstances = nil
	w.SyncAll(ctx, instList, cfg, func(instID string) *HUDData {
		return &HUDData{Badge: "主窗口", Account: "dev@example.com", Position: "top-right"}
	}, false)
	cfg.CDP.WindowHUD = false
	w.SyncAll(ctx, instList, cfg, nil, false)
	probedOff := w.ProbeTargetStatus(ctx, instList)
	if len(probedOff) != 1 || probedOff[0].HUDActive {
		t.Fatalf("after WindowHUD=false, ProbeTargetStatus = %+v, want HUDActive=false", probedOff)
	}

	// Syncing with no active instances should prune stale lastSeen entries.
	w.SyncAll(ctx, nil, cfg, nil, false)
	w.mu.Lock()
	staleCount := len(w.lastSeen)
	w.mu.Unlock()
	if staleCount != 0 {
		t.Fatalf("expected stale lastSeen entries pruned, got %d remaining", staleCount)
	}
}

func TestIsAntigravityPageTargetFiltersEmbeddedBrowser(t *testing.T) {
	ws := "ws://127.0.0.1:53139/devtools/page/abc"
	instWithHub := instances.Instance{
		ID:      "main",
		CDPPort: 53139,
		Running: true,
		Hub:     &instances.HubInfo{PID: 123, HTTPPort: 53150, HTTPSPort: 53149},
	}
	instNoHub := instances.Instance{
		ID:      "main",
		CDPPort: 53139,
		Running: true,
	}

	cases := []struct {
		name   string
		inst   instances.Instance
		target cdpTarget
		want   bool
	}{
		{
			name:   "hub http page",
			inst:   instWithHub,
			target: cdpTarget{Type: "page", Title: "Task - Project - Antigravity", URL: "http://127.0.0.1:53150/c/123", WebSocketDebuggerURL: ws},
			want:   true,
		},
		{
			name:   "hub https page with empty title during load",
			inst:   instWithHub,
			target: cdpTarget{Type: "page", Title: "", URL: "https://127.0.0.1:53149/", WebSocketDebuggerURL: ws},
			want:   true,
		},
		{
			name:   "embedded browser local dev server",
			inst:   instWithHub,
			target: cdpTarget{Type: "page", Title: "My Local App", URL: "http://localhost:3000/", WebSocketDebuggerURL: ws},
			want:   false,
		},
		{
			name:   "embedded browser dev server mentioning Antigravity",
			inst:   instWithHub,
			target: cdpTarget{Type: "page", Title: "Docs - Antigravity", URL: "http://127.0.0.1:5173/", WebSocketDebuggerURL: ws},
			want:   false,
		},
		{
			name:   "embedded browser agymate web console",
			inst:   instWithHub,
			target: cdpTarget{Type: "page", Title: "AgyMate", URL: "http://127.0.0.1:3778/", WebSocketDebuggerURL: ws},
			want:   false,
		},
		{
			name:   "embedded browser external url",
			inst:   instWithHub,
			target: cdpTarget{Type: "page", Title: "Example", URL: "https://example.com/", WebSocketDebuggerURL: ws},
			want:   false,
		},
		{
			name:   "non-page target on hub port",
			inst:   instWithHub,
			target: cdpTarget{Type: "service_worker", Title: "sw", URL: "http://127.0.0.1:53150/sw.js", WebSocketDebuggerURL: ws},
			want:   false,
		},
		{
			name:   "no hub fallback accepts Antigravity window",
			inst:   instNoHub,
			target: cdpTarget{Type: "page", Title: "Antigravity — New Workspace", URL: "https://127.0.0.1:59100/", WebSocketDebuggerURL: ws},
			want:   true,
		},
		{
			name:   "no hub fallback accepts suffix title",
			inst:   instNoHub,
			target: cdpTarget{Type: "page", Title: "Chat - Antigravity", URL: "http://127.0.0.1:59100/", WebSocketDebuggerURL: ws},
			want:   true,
		},
		{
			name:   "no hub fallback skips embedded browser dev server",
			inst:   instNoHub,
			target: cdpTarget{Type: "page", Title: "My Local App", URL: "http://localhost:3000/", WebSocketDebuggerURL: ws},
			want:   false,
		},
		{
			name:   "no hub fallback skips blank title",
			inst:   instNoHub,
			target: cdpTarget{Type: "page", Title: "", URL: "http://127.0.0.1:3000/", WebSocketDebuggerURL: ws},
			want:   false,
		},
	}

	for _, tc := range cases {
		if got := isAntigravityPageTarget(tc.inst, tc.target); got != tc.want {
			t.Errorf("%s: isAntigravityPageTarget = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestBuiltinZhScriptFallbackAndExternalOverride(t *testing.T) {
	if !HasBuiltinZhScript() {
		t.Fatal("expected built-in zh_inject.js to be embedded")
	}

	w := NewWatcher()
	// Empty or missing path falls back cleanly to built-in engine
	src, fp, err := w.loadZhScript("")
	if err != nil || src == "" || !strings.HasPrefix(fp, "agy-zh-builtin-") {
		t.Fatalf("expected built-in zh script fallback, got err=%v len=%d fp=%q", err, len(src), fp)
	}
	label, external := ResolveZhSource("/nonexistent/path/inject.js")
	if external || label != "builtin" {
		t.Fatalf("ResolveZhSource(missing) = (%q, %v), want (\"builtin\", false)", label, external)
	}

	// Existing custom override takes precedence
	customFile := filepath.Join(t.TempDir(), "custom-zh.js")
	if err := os.WriteFile(customFile, []byte("window.__customZh = true;"), 0o600); err != nil {
		t.Fatal(err)
	}
	cSrc, cFP, err := w.loadZhScript(customFile)
	if err != nil || cSrc != "window.__customZh = true;" || !strings.HasPrefix(cFP, "agy-zh-") || strings.HasPrefix(cFP, "agy-zh-builtin-") {
		t.Fatalf("expected external override script, got err=%v src=%q fp=%q", err, cSrc, cFP)
	}
	cLabel, cExt := ResolveZhSource(customFile)
	if !cExt || cLabel != customFile {
		t.Fatalf("ResolveZhSource(custom) = (%q, %v), want (%q, true)", cLabel, cExt, customFile)
	}
}

func TestWatcherDeduplicatesUnchangedHUDAndReusesWebSocket(t *testing.T) {
	var mu sync.Mutex
	dialCount := 0
	evalCount := 0
	zhActive := false
	hudActive := false
	pageTitle := "Antigravity"

	mux := http.NewServeMux()
	var srvPort int
	mux.HandleFunc("/json/list", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		title := pageTitle
		mu.Unlock()
		wsURL := "ws://127.0.0.1:" + strconv.Itoa(srvPort) + "/devtools/page/tgt-persist"
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"id":                   "tgt-persist",
				"type":                 "page",
				"title":                title,
				"url":                  "https://127.0.0.1:59100/",
				"webSocketDebuggerUrl": wsURL,
			},
		})
	})

	// Persistent WS handler: serves multiple Runtime.evaluate messages over one connection, matching real Chromium CDP.
	mux.HandleFunc("/devtools/page/tgt-persist", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		conn.SetReadLimit(16 * 1024 * 1024)

		mu.Lock()
		dialCount++
		mu.Unlock()

		for {
			_, msg, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var req struct {
				ID     int `json:"id"`
				Params struct {
					Expression string `json:"expression"`
				} `json:"params"`
			}
			if json.Unmarshal(msg, &req) != nil {
				return
			}
			mu.Lock()
			evalCount++
			expr := req.Params.Expression
			var val any = true
			switch {
			case strings.Contains(expr, "__agyZhFp = "):
				zhActive = true
				val = "ok"
			case strings.Contains(expr, "__agyZhFp ==="):
				val = zhActive
			case strings.Contains(expr, "return 'install';"):
				if hudActive {
					val = "ok"
				} else {
					val = "install"
				}
			case strings.Contains(expr, "__agymateHudFp = "):
				hudActive = true
				val = true
			case strings.Contains(expr, "__agymateHudFp ==="):
				val = hudActive
			}
			mu.Unlock()

			resp, _ := json.Marshal(map[string]any{
				"id": req.ID,
				"result": map[string]any{
					"result": map[string]any{"value": val},
				},
			})
			if err := conn.Write(r.Context(), websocket.MessageText, resp); err != nil {
				return
			}
		}
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srvPort = ln.Addr().(*net.TCPAddr).Port
	srv := httptest.NewUnstartedServer(mux)
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	defer srv.Close()

	zhFile := filepath.Join(t.TempDir(), "zh.js")
	if err := os.WriteFile(zhFile, []byte("window.__zhMock = 1;"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.CDP.Enabled = true
	cfg.CDP.ZhInject = true
	cfg.CDP.ZhScriptPath = zhFile
	cfg.CDP.WindowHUD = true
	instList := []instances.Instance{{ID: "main", CDPPort: srvPort, Running: true}}

	w := NewWatcher()
	ctx := context.Background()
	hudPayload := &HUDData{
		Badge:          "主窗口",
		Account:        "dev@example.com",
		State:          "idle",
		Position:       "top-right",
		ContextPct:     22.5,
		TodayCostLabel: "$1.20",
	}

	// Pass 1: installs zh + HUD over ONE reused WebSocket connection (3 evals, 1 dial).
	res1 := w.SyncAllDetailed(ctx, instList, cfg, func(string) *HUDData { return hudPayload }, false)
	if !res1.TargetsChanged || !res1.HUDPushed || res1.EvalCount != 3 {
		t.Fatalf("pass 1 = %+v, want TargetsChanged=true HUDPushed=true EvalCount=3", res1)
	}
	mu.Lock()
	dials1, evals1 := dialCount, evalCount
	mu.Unlock()
	if dials1 != 1 || evals1 != 3 {
		t.Fatalf("pass 1 expected 1 reused WS dial & 3 evals, got dials=%d evals=%d", dials1, evals1)
	}

	// Pass 2: identical HUDData -> 0 WS dials, 0 evals, TargetsChanged=false, HUDPushed=false.
	res2 := w.SyncAllDetailed(ctx, instList, cfg, func(string) *HUDData { return hudPayload }, false)
	if res2.TargetsChanged || res2.HUDPushed || res2.EvalCount != 0 {
		t.Fatalf("pass 2 (unchanged) = %+v, want TargetsChanged=false HUDPushed=false EvalCount=0", res2)
	}
	if len(res2.Targets) != 1 || !res2.Targets[0].ZhInjected || !res2.Targets[0].HUDActive {
		t.Fatalf("pass 2 targets lost active flags: %+v", res2.Targets)
	}
	mu.Lock()
	dials2, evals2 := dialCount, evalCount
	mu.Unlock()
	if dials2 != dials1 || evals2 != evals1 {
		t.Fatalf("pass 2 should perform 0 WS dials/evals, got delta dials=%d evals=%d", dials2-dials1, evals2-evals1)
	}

	// Pass 3: HUDData changes -> 1 fast-path eval, HUDPushed=true, but TargetStatus unchanged so TargetsChanged=false.
	changedPayload := *hudPayload
	changedPayload.ContextPct = 48.0
	res3 := w.SyncAllDetailed(ctx, instList, cfg, func(string) *HUDData { return &changedPayload }, false)
	if res3.TargetsChanged || !res3.HUDPushed || res3.EvalCount != 1 {
		t.Fatalf("pass 3 (HUD data changed) = %+v, want TargetsChanged=false HUDPushed=true EvalCount=1", res3)
	}

	// Pass 4: simulate periodic liveness verify after >30s when page manually reloaded (hudActive=false).
	mu.Lock()
	hudActive = false
	mu.Unlock()
	w.mu.Lock()
	for k, st := range w.hudState {
		st.lastVerifyAt = time.Now().Add(-hudVerifyInterval - time.Second)
		w.hudState[k] = st
	}
	w.mu.Unlock()
	res4 := w.SyncAllDetailed(ctx, instList, cfg, func(string) *HUDData { return &changedPayload }, false)
	if !res4.HUDPushed || len(res4.Targets) != 1 || !res4.Targets[0].HUDActive {
		t.Fatalf("pass 4 (reload self-heal) = %+v, want HUDPushed=true HUDActive=true", res4)
	}

	// Pass 5: target title changes -> TargetsChanged=true so Hub broadcasts "cdp".
	mu.Lock()
	pageTitle = "Antigravity — New Workspace"
	mu.Unlock()
	res5 := w.SyncAllDetailed(ctx, instList, cfg, func(string) *HUDData { return &changedPayload }, false)
	if !res5.TargetsChanged {
		t.Fatalf("pass 5 (target title changed) expected TargetsChanged=true, got %+v", res5)
	}
}

func TestHUDScriptMutationObserverThrottledBeforeFindTitlebar(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping JS DOM harness")
	}

	harness := `
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');

const code = fs.readFileSync('hud.js', 'utf8');
let titlebarQueryCount = 0;
let resizeObserveCount = 0;
let resizeDisconnectCount = 0;
const mutationCallbacks = [];
const rafQueue = [];

class MockMutationObserver {
  constructor(cb) { this.cb = cb; }
  observe(target, opts) { mutationCallbacks.push({ target, opts, cb: this.cb }); }
  disconnect() {}
}
class MockResizeObserver {
  constructor(cb) { this.cb = cb; }
  observe() { resizeObserveCount++; }
  disconnect() { resizeDisconnectCount++; }
}

function makeEl(tag) {
  const attrs = new Map();
  const el = {
    tagName: String(tag || 'DIV').toUpperCase(),
    id: '',
    dataset: {},
    style: { cssText: '' },
    children: [],
    parentElement: null,
    parentNode: null,
    isConnected: true,
    shadowRoot: null,
    classList: { add() {}, remove() {}, toggle() {}, contains: () => false },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    hasAttribute(k) { return attrs.has(k); },
    get firstElementChild() { return this.children[0] || null; },
    get lastElementChild() { return this.children[this.children.length - 1] || null; },
    get firstChild() { return this.children[0] || null; },
    set innerHTML(v) {
      if (this._sr) {
        const re = /\bid="([^"]+)"/g;
        let m;
        while ((m = re.exec(String(v || ''))) !== null) {
          if (!this._sr._byId.has(m[1])) {
            const c = makeEl('span');
            c.id = m[1];
            this._sr._byId.set(m[1], c);
          }
        }
      }
    },
    appendChild(ch) {
      ch.parentElement = this;
      ch.isConnected = true;
      this.children.push(ch);
      if (ch.id) document._byId.set(ch.id, ch);
      return ch;
    },
    insertBefore(ch, ref) { return this.appendChild(ch); },
    remove() {
      this.isConnected = false;
      if (document._byId.get(this.id) === this) document._byId.delete(this.id);
    },
    attachShadow() {
      const sr = {
        _byId: new Map(),
        adoptedStyleSheets: null,
        appendChild(ch) { ch._sr = sr; },
        getElementById: (id) => sr._byId.get(id) || makeEl('span'),
        querySelectorAll: () => [],
      };
      this.shadowRoot = sr;
      return sr;
    },
    getBoundingClientRect: () => ({ left: 0, top: 0, right: 1200, bottom: 40, width: 1200, height: 40 }),
    querySelector(sel) {
      if (sel === '[data-testid="pane-titlebar-toolbar"]') return fakeToolbar;
      return null;
    },
    querySelectorAll: () => [],
    addEventListener() {},
  };
  return el;
}

const fakeTitlebar = makeEl('div');
const fakeToolbar = makeEl('div');
fakeTitlebar.appendChild(makeEl('div'));
fakeTitlebar.appendChild(fakeToolbar);

const document = {
  _byId: new Map(),
  documentElement: { getAttribute: () => '', appendChild: (e) => e },
  body: makeEl('body'),
  getElementById: (id) => document._byId.get(id) || null,
  querySelector(sel) {
    if (sel === '[class*="@container/titlebar"]') {
      titlebarQueryCount++;
      return fakeTitlebar;
    }
    return null;
  },
  querySelectorAll: () => [],
  createElement: (tag) => makeEl(tag),
  addEventListener() {},
};

const window = {
  innerWidth: 1280,
  innerHeight: 800,
  document,
  localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  AbortController,
  MutationObserver: MockMutationObserver,
  ResizeObserver: MockResizeObserver,
  setTimeout,
  clearTimeout,
  requestAnimationFrame(fn) { rafQueue.push(fn); return rafQueue.length; },
  cancelAnimationFrame() {},
  getComputedStyle: () => ({ colorScheme: 'dark', backgroundColor: 'rgb(24, 24, 27)' }),
  location: { pathname: '/' },
  addEventListener() {},
};

const ctx = vm.createContext({
  window, document, localStorage: window.localStorage, AbortController,
  MutationObserver: MockMutationObserver, ResizeObserver: MockResizeObserver,
  getComputedStyle: window.getComputedStyle, location: window.location,
  setTimeout, clearTimeout,
  requestAnimationFrame: window.requestAnimationFrame,
  cancelAnimationFrame: window.cancelAnimationFrame,
  Math, Date, Number, String, Boolean, Array, JSON, RegExp, Set, Map,
});
vm.runInContext(code, ctx);
window.__agymateHudUpdate({ badge: '主窗口', account: 'a@b.com', state: 'running', position: 'top-right', todayCostLabel: '$0.00' });

// Second HUD update on the SAME titlebar must NOT call ResizeObserver disconnect/observe again.
const obsBeforeSecond = resizeObserveCount;
const discBeforeSecond = resizeDisconnectCount;
window.__agymateHudUpdate({ badge: '主窗口', account: 'a@b.com', state: 'idle', position: 'top-right', todayCostLabel: '$0.10' });
assert.strictEqual(resizeObserveCount, obsBeforeSecond, 'ResizeObserver must not re-observe unchanged titlebar');
assert.strictEqual(resizeDisconnectCount, discBeforeSecond, 'ResizeObserver must not disconnect unchanged titlebar');

// Fire 50 rapid streaming DOM mutations (unchanged URL/composers, host connected) -> 0 queries AND 0 rAFs!
const domEntry = mutationCallbacks.find((m) => m.target === document.body);
assert(domEntry, 'domObserver must observe document.body');
titlebarQueryCount = 0;
for (let i = 0; i < 50; i++) {
  domEntry.cb([{ type: 'childList', addedNodes: [] }]);
}
assert.strictEqual(titlebarQueryCount, 0, 'MutationObserver callback must NOT run findTitlebarAndToolbar synchronously before rAF/throttle');
assert.strictEqual(rafQueue.length, 0, 'Streaming mutations with stable HUD host must schedule 0 rAFs');

// Simulate route/cascade change + 50 burst mutations -> must coalesce into exactly 1 rAF and 1 lookup.
window.location.pathname = '/conversation/11111111-1111-4111-8111-111111111111';
for (let i = 0; i < 50; i++) {
  domEntry.cb([{ type: 'childList', addedNodes: [] }]);
}
assert.strictEqual(titlebarQueryCount, 0, 'Route-change mutations must remain async behind rAF');
assert.strictEqual(rafQueue.length, 1, '50 route-change mutations must coalesce into 1 scheduled rAF');
rafQueue.shift()();
assert.strictEqual(titlebarQueryCount, 1, 'rAF relayout performs 1 titlebar lookup');

window.__agymateHudRemove();
`
	cmd := exec.Command(nodeBin, "-e", harness)
	if out, cerr := cmd.CombinedOutput(); cerr != nil {
		t.Fatalf("node HUD throttle harness failed: %v\n%s", cerr, string(out))
	}
}

func TestZhInjectCleanupAndHUDExclusionWithNode(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping JS DOM harness")
	}

	harness := `
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');

const code = fs.readFileSync('zh_inject.js', 'utf8');
let activeObserverCount = 0;
const observedTargets = [];

class MockMutationObserver {
  constructor(cb) { this.cb = cb; this._active = false; }
  observe(target) {
    if (!this._active) { this._active = true; activeObserverCount++; }
    observedTargets.push(target);
  }
  disconnect() {
    if (this._active) { this._active = false; activeObserverCount--; }
  }
}

function makeNode(type, tag, id) {
  const attrs = new Map();
  const classes = new Set();
  return {
    nodeType: type,
    tagName: tag || 'DIV',
    id: id || '',
    isConnected: true,
    childNodes: [],
    parentElement: null,
    shadowRoot: null,
    textContent: '',
    nodeValue: '',
    classList: {
      add: (c) => classes.add(c),
      contains: (c) => classes.has(c),
    },
    getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : null),
    setAttribute: (k, v) => attrs.set(k, String(v)),
    hasAttribute: (k) => attrs.has(k),
    closest: () => null,
  };
}

function Element() {}
let rawAttachShadowCalls = 0;
Element.prototype.attachShadow = function() {
  rawAttachShadowCalls++;
  const sr = { host: this, nodeType: 11, childNodes: [] };
  this.shadowRoot = sr;
  return sr;
};

let rawPushCalls = 0;
const history = {
  pushState() { rawPushCalls++; },
  replaceState() {},
};

const body = makeNode(1, 'BODY', '');
const hudHost = Object.assign(Object.create(Element.prototype), makeNode(1, 'DIV', 'agymate-hud-host'));
const normalHost = Object.assign(Object.create(Element.prototype), makeNode(1, 'DIV', 'normal-widget'));

const document = {
  readyState: 'complete',
  visibilityState: 'visible',
  body,
  addEventListener() {},
};

const window = {
  document,
  history,
  Element,
  AbortController,
  MutationObserver: MockMutationObserver,
  Node: { ELEMENT_NODE: 1, TEXT_NODE: 3, DOCUMENT_FRAGMENT_NODE: 11 },
  addEventListener() {},
  setTimeout,
  clearTimeout,
};

const ctx = vm.createContext({
  window, document, history, Element, AbortController,
  MutationObserver: MockMutationObserver,
  Node: window.Node,
  WeakSet, WeakMap, WeakRef, Set, Map, RegExp, Date, Math, Array, Object, String, Number, Boolean,
  setTimeout, clearTimeout, queueMicrotask, console,
});

// First injection
vm.runInContext(code, ctx);
assert.strictEqual(typeof window.__agyZhCleanup, 'function', 'exposes __agyZhCleanup');
assert.strictEqual(activeObserverCount, 1, 'observes document.body once');

// Attaching shadowRoot on AgyMate HUD host must NOT be observed by zh_inject
hudHost.attachShadow({ mode: 'open' });
assert.strictEqual(activeObserverCount, 1, 'must NOT observe agymate-hud-host shadowRoot');

// Attaching shadowRoot on a normal host IS observed
normalHost.attachShadow({ mode: 'open' });
assert.strictEqual(activeObserverCount, 2, 'observes regular shadowRoot');

// Re-injecting must clean up previous observers and not stack wrappers
vm.runInContext(code, ctx);
assert.strictEqual(activeObserverCount, 1, 're-injection disconnects previous observers cleanly');

// Explicit cleanup disconnects all observers & restores pristine APIs
window.__agyZhCleanup();
assert.strictEqual(activeObserverCount, 0, 'cleanup disconnects all observers');
assert.strictEqual(rawAttachShadowCalls, 2);
history.pushState({}, '', '/next');
assert.strictEqual(rawPushCalls, 1, 'history.pushState restored cleanly');
`
	cmd := exec.Command(nodeBin, "-e", harness)
	if out, cerr := cmd.CombinedOutput(); cerr != nil {
		t.Fatalf("node zh_inject harness failed: %v\n%s", cerr, string(out))
	}
}

func TestWatcherLoopbackIgnoresHTTPProxy(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("ALL_PROXY", "http://127.0.0.1:1")
	t.Setenv("NO_PROXY", "")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/list" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":"page-1","type":"page","title":"Antigravity","url":"http://127.0.0.1:43210/workbench","webSocketDebuggerUrl":"ws://127.0.0.1:9222/devtools/page/1"}]`))
	}))
	defer srv.Close()

	_, portStr, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}

	w := NewWatcher()
	targets := w.ScanTargets(context.Background(), []instances.Instance{
		{ID: "main", Running: true, CDPPort: port},
	})
	if len(targets) != 1 || targets[0].TargetID != "page-1" {
		t.Fatalf("ScanTargets should bypass HTTP_PROXY on loopback, got %+v", targets)
	}
}
