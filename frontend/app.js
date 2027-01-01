'use strict';

(function () {
  const qs = new URLSearchParams(location.search);

  const state = {
    view: 'overview',
    overview: null,
    telemetry: null,
    heatmap: null,
    sessions: null,
    dock: null,
    fleet: null,
    doctor: null,
    cache: null,
    config: null,
    currency: 'USD',
    curOverridden: false,
    usdToCny: 7.20,
    preset: 'today',
    mode: 'std',
    telInst: 'all',
    telWs: 'all',
    telSource: 'all',
    searchInst: 'all',
    searchWs: 'all',
    sessionSelected: new Set(),
    sessionPage: null,
    cacheInst: 'all',
    recapTheme: 'light',
    recapRedact: true,
    knownWorkspaces: [],
    cdpPos: 'top-right',
    cfgPriceMode: 'std',
    cfgPriceCur: 'USD',
    cpLinks: 'minimal',
    cpInherit: 'host',
    toneAccent: 'obsidian',
    toneDensity: 'default',
    toneMotion: 'normal',
    defaultChartMeta: '',
    syncMeta: '',
    recommend: null,
    updater: null,
    updaterError: '',
    dockCpTab: 'guardian',
    dockGuardian: null,
    dockGuardianErr: '',
    dockGcResult: null,
    dockConversations: null,
    dockConversationsErr: '',
    dockConvFilter: 'all',
    dockConvExpanded: {},
    dockSkills: null,
    dockSkillsErr: '',
    dockSkillsQuery: '',
    dockSkillsFilter: 'all',
  };
  let lastRecommendFetchAt = 0;
  let recommendInFlight = false;
  const renderFp = {
    overviewKpis: '',
    instanceGrid: '',
    dockRadar: '',
    fleetOverview: '',
    recommendStrip: '',
  };

  const NS = (window.__agymate = window.__agymate || {});
  NS.state = state;
  NS.renderFp = renderFp;
  NS.telReqSeq = NS.telReqSeq || 0;
  const {
    activeLocale,
    isEnglishUI,
    $,
    esc,
    shellQuote,
    numOr,
    getLocalStorage,
    safeStorageGet,
    safeStorageSet,
    safeStorageRemove,
    getSwitch,
    setSwitch,
    fmtTokens,
    fmtBytes,
    fmtMsShort,
    fmtMoney,
    fmtResetShort,
    fmtExhaustShort,
    fmtExhaustTip,
    localizeQuotaGroupShort,
    RING_C,
    renderRingItem,
    fmtResetLeft,
    fmtDurationZh,
    humanizeError,
    CTX_GROUP_ZH,
    localizeContextGroup,
    localizeQuotaGroup,
    shortPlanName,
    localizeQuotaWindow,
    localizeQuotaName,
    sortQuotaBuckets,
    localizeGranularity,
    localizePresetLabel,
    renderEmptyState,
    localizeUpdaterIssue,
    fmtDockSec,
    fmtFleetDir,
    fleetModelBadge,
    fleetStatusBadge,
    fmtCpTime,
    isActiveConvStatus,
    fmtDeadlineCountdown,
    localizeBustReason,
    localizeCompactAdvice,
    positionTip,
    showTip,
    hideTip,
    syncActiveTipAfterRender,
    getActiveTipTarget,
    showStatus,
    flashEl,
    copyText,
    syncSegThumb,
    syncAllSegs,
    modalStack,
    getFocusableElements,
    openModal,
    closeModal,
    setBtnBusy,
    openConfirmModal,
    openDetailModal,
    isModalBusy,
    setModalBusy,
    runActiveConfirm,
    updatePopFocusVisual,
    closePop,
    openPopoverHost,
    handlePopKeydown,
    renderHeatmapCard,
    renderTrendSVG,
    renderFleetModelSplit,
    render100DotGridHTML,
    renderRestoredTranscriptHTML,
    renderForensicsHTML,
    renderExportToolbarHTML,
    renderTurnCurveAndListHTML,
    buildUpdaterCardHtml,
    renderDockRadar,
    renderDockFleet,
    buildRecapSVG,
    renderRecapPreview,
    svgToPngBlob,
    syncDockOffloadControls,
    syncDockNavBadge,
    renderOverviewFleet,
    loadGeminiDockFleet,
    loadDock,
    renderDock,
    openDockDispatchModal,
    openDockPrepareModal,
    openDockTaskResult,
    wireDockEvents,
    loadDoctor,
    renderDoctor,
    loadCache,
    renderCache,
    loadConfig,
    loadUpdaterStatus,
    maybeRefreshUpdater,
    showCDPTargetDetailModal,
    syncCDPNow,
    wireSettingsViewsEvents,
  } = NS;


  const SELECT_DEFS = {
    'tel-ws-filter': {
      get: () => state.telWs,
      set: (v) => { state.telWs = v; },
      options: [
        { value: 'all', label: '全部项目' },
      ],
      onChange: () => {
        syncHashRoute();
        loadTelemetry();
      },
    },
    'tel-inst-filter': {
      get: () => state.telInst,
      set: (v) => { state.telInst = v; },
      options: [
        { value: 'all', label: '全部账号' },
      ],
      onChange: () => loadTelemetry(),
    },
    'tel-mode-select': {
      get: () => state.mode,
      set: (v) => { state.mode = v; },
      options: [
        { value: 'std', label: '标准 + 缓存', desc: '官方标准单价，计入缓存读取折扣' },
        { value: 'promo', label: '优惠 + 缓存', desc: '活动优惠单价，计入缓存读取折扣' },
        { value: 'nc_std', label: '标准无缓存', desc: '按标准原价估算未命中缓存成本' },
        { value: 'nc_promo', label: '优惠无缓存', desc: '按优惠单价估算未命中缓存成本' },
      ],
      onChange: () => loadTelemetry(),
    },
    'session-search-ws': {
      get: () => state.searchWs,
      set: (v) => { state.searchWs = v; },
      options: [
        { value: 'all', label: '全部项目' },
      ],
      onChange: () => {
        syncHashRoute();
        loadSessions();
      },
    },
    'session-search-inst': {
      get: () => state.searchInst,
      set: (v) => { state.searchInst = v; },
      options: [
        { value: 'all', label: '全部账号' },
      ],
      onChange: () => loadSessions(),
    },
    'cache-inst-filter': {
      get: () => state.cacheInst,
      set: (v) => { state.cacheInst = v; },
      options: [
        { value: 'all', label: '全部账号' },
      ],
      onChange: () => renderCache(),
    },
    'cfg-lang': {
      get: () => state.cfgLang || 'zh',
      set: (v) => { state.cfgLang = v; },
      options: [
        { value: 'zh', label: '简体中文' },
        { value: 'auto', label: '跟随系统' },
        { value: 'en', label: 'English' },
      ],
    },
    'cfg-tone-accent': {
      get: () => state.toneAccent || 'obsidian',
      set: (v) => {
        state.toneAccent = v || 'obsidian';
        const root = document.documentElement;
        if (state.toneAccent === 'obsidian') {
          delete root.dataset.toneAccent;
          safeStorageRemove('agymate-tone-accent');
        } else {
          root.dataset.toneAccent = state.toneAccent;
          safeStorageSet('agymate-tone-accent', state.toneAccent);
        }
      },
      options: [
        { value: 'obsidian', label: '纯墨单色' },
        { value: 'terracotta', label: '陶土红' },
        { value: 'cobalt', label: '钴蓝' },
        { value: 'forest', label: '森林绿' },
        { value: 'indigo', label: '靛蓝' },
        { value: 'crimson', label: '绯红' },
      ],
    },
    'cfg-tone-density': {
      get: () => state.toneDensity || 'default',
      set: (v) => {
        state.toneDensity = v || 'default';
        const root = document.documentElement;
        if (state.toneDensity === 'default') {
          delete root.dataset.toneDensity;
          safeStorageRemove('agymate-tone-density');
        } else {
          root.dataset.toneDensity = state.toneDensity;
          safeStorageSet('agymate-tone-density', state.toneDensity);
        }
      },
      options: [
        { value: 'compact', label: '紧凑' },
        { value: 'default', label: '标准' },
        { value: 'spacious', label: '宽松' },
      ],
    },
    'cfg-tone-motion': {
      get: () => state.toneMotion || 'normal',
      set: (v) => {
        state.toneMotion = v || 'normal';
        const root = document.documentElement;
        if (state.toneMotion === 'instant') {
          root.dataset.toneMotion = 'instant';
          safeStorageSet('agymate-tone-motion', 'instant');
        } else {
          delete root.dataset.toneMotion;
          safeStorageRemove('agymate-tone-motion');
        }
      },
      options: [
        { value: 'normal', label: '标准' },
        { value: 'instant', label: '极速 (0ms)' },
      ],
    },
    'cfg-cdp-pos': {
      get: () => state.cdpPos,
      set: (v) => { state.cdpPos = v; },
      options: [
        { value: 'top-right', label: '右上角' },
        { value: 'bottom-right', label: '右下角' },
        { value: 'top-left', label: '左上角' },
        { value: 'bottom-left', label: '左下角' },
      ],
    },
    'cfg-wh-format': {
      get: () => state.cfgWhFormat || 'auto',
      set: (v) => { state.cfgWhFormat = v; },
      options: [
        { value: 'auto', label: '自动识别' },
        { value: 'generic', label: '标准 JSON' },
        { value: 'slack', label: 'Slack' },
        { value: 'discord', label: 'Discord' },
        { value: 'feishu', label: '飞书 / Lark' },
        { value: 'dingtalk', label: '钉钉' },
        { value: 'wecom', label: '企业微信' },
        { value: 'bark', label: 'Bark (iOS)' },
      ],
    },
    'cfg-price-mode': {
      get: () => state.cfgPriceMode,
      set: (v) => { state.cfgPriceMode = v; },
      options: [
        { value: 'std', label: '标准 + 缓存' },
        { value: 'promo', label: '优惠 + 缓存' },
        { value: 'nc_std', label: '标准无缓存' },
        { value: 'nc_promo', label: '优惠无缓存' },
      ],
    },
    'cfg-price-cur': {
      get: () => state.cfgPriceCur,
      set: (v) => { state.cfgPriceCur = v; },
      options: [
        { value: 'USD', label: '美元 ($)' },
        { value: 'CNY', label: '人民币 (¥)' },
      ],
    },
    'cp-links': {
      get: () => state.cpLinks,
      set: (v) => { state.cpLinks = v; },
      options: [
        { value: 'minimal', label: '精简隔离', desc: '独立认证与会话，隔离敏感目录' },
        { value: 'full', label: '完整继承', desc: '复用宿主机开发环境目录' },
        { value: 'none', label: '空白沙盒', desc: '完全独立，不共享宿主文件' },
      ],
    },
    'cp-inherit': {
      get: () => state.cpInherit,
      set: (v) => { state.cpInherit = v; },
      options: [
        { value: 'host', label: '宿主机脱敏继承', desc: '保留偏好设置并清除登录态' },
        { value: '', label: '空白初始化', desc: '使用默认配置' },
      ],
    },
    'cfg-dock-offload-mode': {
      get: () => state.cfgDockOffloadMode || 'auto',
      set: (v) => {
        state.cfgDockOffloadMode = v;
        setSwitch('cfg-dock-enabled', v !== 'off');
      },
      options: [
        { value: 'auto', label: '自动跟随 App' },
        { value: 'on', label: '强制开启' },
        { value: 'off', label: '关闭（原生优先）' },
      ],
    },
    'cfg-dock-overflow': {
      get: () => state.cfgDockOverflow || 'fallback',
      set: (v) => { state.cfgDockOverflow = v; },
      options: [
        { value: 'fallback', label: '吃满剩余槽位，超出立即转原生 Swarm' },
        { value: 'queue', label: '排队等待' },
      ],
    },
  };
  NS.SELECT_DEFS = SELECT_DEFS;



  const HUB_TOKEN = document.querySelector('meta[name="agymate-token"]')?.content || '';

  async function api(url, opts = {}) {
    let res;
    try {
      const headers = { ...(opts.headers || {}) };
      if (HUB_TOKEN && !headers['X-AgyMate-Token']) {
        headers['X-AgyMate-Token'] = HUB_TOKEN;
      }
      if (opts.body !== undefined && !headers['Content-Type']) {
        headers['Content-Type'] = 'application/json';
      }
      res = await fetch(url, { ...opts, headers });
    } catch (netErr) {
      if (url.startsWith('/api/updater/')) {
        throw new Error('更新请求中断，结果尚未确认，请重新检测版本');
      }
      throw new Error(humanizeError(netErr));
    }
    const ct = res.headers.get('content-type') || '';
    const data = ct.includes('application/json') ? await res.json() : await res.text();
    if (!res.ok) {
      const msg = (data && data.error) ? data.error : `HTTP ${res.status}`;
      throw new Error(humanizeError(msg));
    }
    return data;
  }

  const THEME_ICONS = {
    moon: '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20.5 14.5A8.5 8.5 0 0 1 9.5 3.5a8.5 8.5 0 1 0 11 11Z"/></svg>',
    sun: '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 2v2"/><path d="M12 20v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2 12h2"/><path d="M20 12h2"/><path d="m6.34 17.66-1.41 1.41"/><path d="m19.07 4.93-1.41 1.41"/></svg>',
  };

  function syncThemeButtonIcon(dark) {
    const btn = $('btn-theme');
    if (btn) btn.innerHTML = dark ? THEME_ICONS.sun : THEME_ICONS.moon;
  }

  function applyThemeName(dark, withTransition = true) {
    const root = document.documentElement;
    const target = dark ? 'dark' : 'light';
    if (withTransition) {
      root.classList.add('theming');
      setTimeout(() => root.classList.remove('theming'), 220);
    }
    root.dataset.theme = target;
    root.dataset.toneMode = target;
    root.classList.toggle('dark', dark);
    syncThemeButtonIcon(dark);
    const meta = document.querySelector('meta[name="color-scheme"]');
    if (meta) meta.content = target;
  }

  function initThemeAndBridge() {
    const meta = document.querySelector('meta[name="color-scheme"]');
    const mq = window.matchMedia('(prefers-color-scheme: dark)');

    const syncSystemTheme = () => {
      const root = document.documentElement;
      if (!root.dataset.theme) {
        root.classList.toggle('dark', mq.matches);
        root.dataset.toneMode = mq.matches ? 'dark' : 'light';
      }
      syncThemeButtonIcon(root.classList.contains('dark'));
    };
    syncSystemTheme();
    if (typeof mq.addEventListener === 'function') {
      mq.addEventListener('change', syncSystemTheme);
    }

    // ToneScrollHeader: flush & borderless at top, floats into Apple Liquid Glass on scroll
    const scrollEl = $('view-scroll');
    const pageTop = $('page-top');
    if (scrollEl && pageTop) {
      const syncScrollHeader = () => {
        pageTop.dataset.scrolled = scrollEl.scrollTop > 8 ? 'true' : 'false';
      };
      scrollEl.addEventListener('scroll', syncScrollHeader, { passive: true });
      syncScrollHeader();
    }

    // Desktop Menu Bar Quick Panel -> expand to full standalone window
    const expandBtn = $('btn-desktop-expand');
    if (expandBtn) {
      expandBtn.addEventListener('click', () => {
        fetch('/_desktop/open-main', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ view: state.view || 'overview' }),
        }).catch(() => {});
      });
    }

    const langBtn = $('btn-lang');
    if (langBtn && window.AgyI18n) {
      langBtn.addEventListener('click', () => {
        const next = window.AgyI18n.toggle();
        state.cfgLang = next;
        syncAllSelectLabels();
        api('/api/config', { method: 'PUT', body: JSON.stringify({ language: next }) }).catch(() => {});
      });
    }

    const themeBtn = $('btn-theme');
    const savedAccent = safeStorageGet('agymate-tone-accent');
    if (savedAccent && /^(terracotta|cobalt|forest|indigo|crimson)$/.test(savedAccent)) {
      state.toneAccent = savedAccent;
      document.documentElement.dataset.toneAccent = savedAccent;
    }
    const savedDensity = safeStorageGet('agymate-tone-density');
    if (savedDensity === 'compact' || savedDensity === 'default' || savedDensity === 'spacious') {
      state.toneDensity = savedDensity;
      if (savedDensity !== 'default') document.documentElement.dataset.toneDensity = savedDensity;
    }
    const savedMotion = safeStorageGet('agymate-tone-motion');
    if (savedMotion === 'instant') {
      state.toneMotion = 'instant';
      document.documentElement.dataset.toneMotion = 'instant';
    }
    if (themeBtn) {
      themeBtn.addEventListener('click', () => {
        const root = document.documentElement;
        const cur = root.dataset.theme;
        const renderedDark = cur ? cur === 'dark' : mq.matches;
        const target = renderedDark ? 'light' : 'dark';
        applyThemeName(target === 'dark', true);
        if ((target === 'dark') === mq.matches) {
          safeStorageRemove('agymate-color-scheme');
          delete root.dataset.theme;
          root.dataset.toneMode = mq.matches ? 'dark' : 'light';
          root.classList.toggle('dark', mq.matches);
          syncThemeButtonIcon(mq.matches);
          if (meta) meta.content = 'light dark';
        } else {
          safeStorageSet('agymate-color-scheme', target);
        }
      });
    }

  }

  // ---- 分段滑块动画同步 ----
  // ---- 自定义毛玻璃下拉菜单控制器（完整键盘可达性 + 边缘防裁剪） ----

  function syncFieldLabel(id) {
    const def = SELECT_DEFS[id];
    const btn = $(id);
    if (!def || !btn) return;
    const cur = def.get();
    const match = def.options.find((o) => o.value === cur) || def.options[0];
    const vEl = btn.querySelector('.v');
    if (vEl && match) vEl.textContent = match.shortLabel || match.label;
  }

  NS.syncFieldLabel = syncFieldLabel;

  function syncAllSelectLabels() {
    Object.keys(SELECT_DEFS).forEach(syncFieldLabel);
  }

  function syncAccountSelectOptions(accounts, instances) {
    const acctList = Array.isArray(accounts) ? accounts : [];
    const instList = Array.isArray(instances) ? instances : [];
    const base = [{ value: 'all', label: '全部账号' }];
    if (acctList.length > 0) {
      acctList.forEach((acct) => {
        base.push({
          value: acct.key,
          label: acct.displayName || acct.email || acct.key,
        });
        const slots = acct.instances || [];
        if (slots.length > 1) {
          slots.forEach((iv) => {
            base.push({
              value: iv.id,
              label: `  ↳ ${iv.label || iv.id}`,
            });
          });
        }
      });
    } else {
      instList.forEach((inst) => {
        base.push({
          value: inst.id,
          label: inst.label || inst.id,
        });
      });
    }
    const allowed = new Set(base.map((o) => o.value));
    const singleAccountOnly = acctList.length <= 1 && instList.length <= 1;
    ['tel-inst-filter', 'session-search-inst', 'cache-inst-filter'].forEach((id) => {
      const def = SELECT_DEFS[id];
      if (!def) return;
      def.options = base.slice();
      if (!allowed.has(def.get())) {
        def.set('all');
      }
      syncFieldLabel(id);
      const btn = $(id);
      if (btn) btn.hidden = singleAccountOnly;
    });
  }

  function syncWorkspaceSelectOptions(byWorkspace) {
    const list = Array.isArray(byWorkspace) ? byWorkspace : [];
    const seen = new Set();
    const merged = [];
    const pushWS = (ws, name) => {
      const val = ws || '__unassigned__';
      if (seen.has(val)) return;
      seen.add(val);
      merged.push({
        value: val,
        label: val === '__unassigned__' ? '未关联工作区' : (name || ws),
        desc: val === '__unassigned__' ? '' : ws,
      });
    };
    list.forEach((item) => pushWS(item.workspace, item.name));
    (state.knownWorkspaces || []).forEach((item) => pushWS(item.workspace, item.name));
    if (list.length > 0) {
      state.knownWorkspaces = list.map((w) => ({ workspace: w.workspace, name: w.name }));
    }
    const base = [{ value: 'all', label: '全部项目' }, ...merged];
    const allowed = new Set(base.map((o) => o.value));
    ['tel-ws-filter', 'session-search-ws'].forEach((id) => {
      const def = SELECT_DEFS[id];
      if (!def) return;
      def.options = base.slice();
      if (!allowed.has(def.get()) && def.get() !== 'all') {
        const cur = def.get();
        def.options.push({ value: cur, label: cur === '__unassigned__' ? '未关联工作区' : cur.split(/[\\/]/).pop() || cur });
      }
      syncFieldLabel(id);
      const btn = $(id);
      if (btn) btn.hidden = base.length <= 1 && def.get() === 'all';
    });
  }

  function openPop(fieldBtn) {
    const key = fieldBtn.dataset.select;
    const def = SELECT_DEFS[key];
    if (!def) return;
    openPopoverHost(fieldBtn, def.options, def.get(), (picked) => {
      def.set(picked.value);
      syncFieldLabel(key);
      if (def.onChange) def.onChange(picked.value);
    });
  }


  const VIEW_TITLES = {
    overview: '总览',
    telemetry: '账单',
    sessions: '会话',
    dock: '子代理',
    doctor: '体检',
    storage: '缓存',
    settings: '设置',
  };

  const VALID_VIEWS = new Set(['overview', 'telemetry', 'sessions', 'dock', 'doctor', 'storage', 'settings']);

  function parseHashRoute() {
    const raw = String(location.hash || '').replace(/^#\/?/, '').trim();
    if (!raw) return null;
    const qIdx = raw.indexOf('?');
    let viewPart = (qIdx >= 0 ? raw.slice(0, qIdx) : raw).toLowerCase();
    if (viewPart === 'profiles') viewPart = 'overview';
    if (!VALID_VIEWS.has(viewPart)) return null;
    const params = qIdx >= 0 ? new URLSearchParams(raw.slice(qIdx + 1)) : new URLSearchParams();
    return {
      view: viewPart,
      workspace: params.get('workspace') || '',
      action: params.get('action') || '',
    };
  }

  function syncHashRoute() {
    try {
      const view = VALID_VIEWS.has(state.view) ? state.view : 'overview';
      const params = new URLSearchParams();
      if (view === 'telemetry' && state.telWs && state.telWs !== 'all') {
        params.set('workspace', state.telWs);
      } else if (view === 'sessions' && state.searchWs && state.searchWs !== 'all') {
        params.set('workspace', state.searchWs);
      }
      const suffix = params.toString();
      const target = '#' + view + (suffix ? '?' + suffix : '');
      if (location.hash !== target) {
        history.replaceState(null, '', location.pathname + location.search + target);
      }
    } catch {}
  }

  // ---- 视图切换 ----
  function switchView(view, opts = {}) {
    if (!VALID_VIEWS.has(view)) view = 'overview';
    state.view = view;
    hideTip(true);
    closePop();
    document.querySelectorAll('#sidebar .opt[data-view], #mobile-nav .mnav-btn').forEach((btn) => {
      const on = btn.dataset.view === view;
      btn.classList.toggle('on', on);
      if (btn.getAttribute('role') === 'tab') {
        btn.setAttribute('aria-selected', on ? 'true' : 'false');
      }
    });
    if (view === 'doctor' || view === 'storage') {
      const navMore = $('nav-more');
      if (navMore && !navMore.open) navMore.open = true;
    }
    const crumb = $('crumb-current');
    if (crumb) crumb.textContent = VIEW_TITLES[view] || view;
    document.querySelectorAll('.view-panel').forEach((sec) => {
      sec.hidden = sec.id !== `view-${view}`;
    });
    if (!opts.fromHash) syncHashRoute();
    clearDelayedOverviewTimers();
    requestAnimationFrame(() => syncAllSegs(true));
    if (view === 'telemetry') loadTelemetry();
    if (view === 'sessions') loadSessions();
    if (view === 'dock') loadDock(false);
    if (view === 'doctor') loadDoctor();
    if (view === 'storage') {
      if (!state.cache) renderCache();
      loadCache();
    }
    if (view === 'settings') {
      loadConfig();
      loadUpdaterStatus(false);
    }
  }

  function syncSSEPillTooltip() {
    const pill = $('sse-pill');
    if (!pill) return;
    const chip = $('top-running-chip')?.textContent || '0/0';
    const syncPart = state.syncMeta ? ` · ${state.syncMeta}` : '';
    if (pill.classList.contains('ok')) {
      pill.dataset.tip = `在线 ${chip}${syncPart}`;
    } else if (pill.classList.contains('err')) {
      pill.dataset.tip = '连接中断，重连中…';
    } else {
      pill.dataset.tip = '连接中…';
    }
  }

  // ---- 视图 1：总览 ----
  function renderOverview() {
    const ov = state.overview;
    if (!ov) return;

    if (ov.pricing) {
      state.usdToCny = ov.pricing.usdToCny || 7.2;
      if (!state.curOverridden && ov.pricing.currency) {
        state.currency = ov.pricing.currency;
      }
      state.mode = ov.pricing.mode || state.mode;
      syncFieldLabel('tel-mode-select');
    }
    syncCurrencyButtons();

    const ts = ov.updatedAt ? new Date(ov.updatedAt * 1000).toLocaleTimeString(activeLocale(), { hour12: false }) : '--';
    state.syncMeta = ts;

    const accounts = ov.accounts || [];
    const instances = ov.instances || [];
    syncAccountSelectOptions(accounts, instances);
    const onlineAccounts = accounts.filter((a) => (a.onlineCount || 0) > 0).length;
    const onlineInstances = instances.filter((i) => i.running).length;
    $('top-running-chip').textContent = accounts.length > 0
      ? `${onlineAccounts}/${accounts.length}`
      : `${onlineInstances}/${instances.length}`;
    syncSSEPillTooltip();

    const waitCount = (ov.liveSessions || []).filter((s) => s.state === 'waiting_approval').length;
    const runCount = (ov.liveSessions || []).filter((s) => s.state === 'running').length;
    const sessBadge = $('badge-sessions');
    if (waitCount + runCount > 0) {
      sessBadge.textContent = String(waitCount + runCount);
      sessBadge.classList.toggle('warn', waitCount > 0);
      sessBadge.hidden = false;
    } else {
      sessBadge.hidden = true;
    }

    const warnDocs = (ov.doctorCounts?.warn || 0) + (ov.doctorCounts?.error || 0);
    const docBadge = $('badge-doctor');
    if (warnDocs > 0) {
      docBadge.textContent = String(warnDocs);
      docBadge.hidden = false;
      const navMore = $('nav-more');
      if (navMore && !navMore.open) navMore.open = true;
    } else {
      docBadge.hidden = true;
    }

    const sum = ov.todaySummary || {};
    const burn = ov.burnRate15m || {};
    const roi = ov.monthRoi || {};

    const subUsd = roi.subUsd || 0;
    const acctCount = accounts.length || instances.length;
    const burnRateLabel = Number(burn.usdPerHour || 0) >= 0.01 ? ` · ${fmtMoney(burn.usdPerHour)}/h` : '';
    const kpiFp = [
      state.currency, state.usdToCny,
      sum.totalUsd, sum.calls, sum.cacheHitRate, sum.savedByCacheUsd,
      burn.usdPerHour, burn.tokensPerMin,
      subUsd, roi.allMonthUsd, roi.roiMultiple,
      runCount, waitCount, onlineAccounts, acctCount, onlineInstances, instances.length,
    ].join('|');

    if (renderFp.overviewKpis !== kpiFp) {
      renderFp.overviewKpis = kpiFp;
      const roiKpiHtml = subUsd > 0
        ? `<div class="kpi" data-tip="订阅基准 ${fmtMoney(subUsd)} · ${acctCount} 个账号">
            <div class="kpi-head"><span class="kpi-label">本月回本</span></div>
            <div class="kpi-val"><b>${fmtMoney(roi.allMonthUsd)}</b><span class="kpi-pill">${(roi.roiMultiple || 0).toFixed(1)}×</span></div>
            <span class="kpi-sub">基准 ${fmtMoney(subUsd)}</span>
          </div>`
        : `<div class="kpi" data-tip="${acctCount} 个账号 · 在线 ${onlineInstances}/${instances.length}">
            <div class="kpi-head"><span class="kpi-label">本月累计</span></div>
            <div class="kpi-val"><b>${fmtMoney(roi.allMonthUsd)}</b></div>
            <span class="kpi-sub">${acctCount} 个账号</span>
          </div>`;

      $('overview-kpis').innerHTML = `
        <div class="kpi" data-tip="15m 速率 ${fmtMoney(burn.usdPerHour)}/h · ${fmtTokens(burn.tokensPerMin)}/m">
          <div class="kpi-head"><span class="kpi-label">今日消费</span></div>
          <div class="kpi-val"><b>${fmtMoney(sum.totalUsd)}</b></div>
          <span class="kpi-sub">${(sum.calls || 0).toLocaleString()} 次调用${burnRateLabel}</span>
        </div>
        ${roiKpiHtml}
        <div class="kpi" data-tip="运行中 ${runCount} · 待确认 ${waitCount}">
          <div class="kpi-head"><span class="kpi-label">活跃会话</span></div>
          <div class="kpi-val"><b>${runCount + waitCount}</b>${waitCount > 0 ? `<span class="kpi-pill warn">${waitCount} 待确认</span>` : ''}</div>
          <span class="kpi-sub">在线 ${onlineAccounts}/${acctCount}</span>
        </div>
        <div class="kpi" data-tip="已省 ${fmtMoney(sum.savedByCacheUsd)}">
          <div class="kpi-head"><span class="kpi-label">缓存命中</span></div>
          <div class="kpi-val"><b>${(sum.cacheHitRate || 0).toFixed(1)}%</b></div>
          <span class="kpi-sub">省 ${fmtMoney(sum.savedByCacheUsd)}</span>
        </div>
      `;
    }

    renderRecommendStrip(ov);
    refreshQuotaRecommend(false);
    syncDockOffloadControls(ov.dock);
    renderDockRadar(ov.dock, accounts, ov.geminiDockFleet);
    renderOverviewFleet(ov.geminiDockFleet);
    renderVersionSyncBanner(ov);

    const slotKindText = (inst) => {
      if (!inst) return '';
      if (inst.kind === 'main') return '系统默认';
      if (inst.kind === 'ide') return 'IDE';
      if (inst.kind === 'profile') return '独立空间';
      return '外部实例';
    };

    const renderSlotButtons = (inst) => {
      if (!inst) return '';
      const isRO = !!inst.readOnlyLifecycle;
      const isBuiltinSlot = inst.kind === 'main' || inst.kind === 'ide';
      const missingCDP = !!inst.running && !inst.cdpPort && !!state.overview && (isBuiltinSlot || !isRO);
      const enableHudBtn = missingCDP
        ? `<button type="button" class="text soft-blue" data-act="relaunch-cdp" data-id="${esc(inst.id)}" data-tip="优雅重启该窗口以启用窗口悬浮窗">开启浮窗</button>`
        : '';
      if (isRO) {
        if (inst.running) {
          return `<button type="button" class="text ghost" data-act="focus" data-id="${esc(inst.id)}">聚焦</button>${enableHudBtn}`;
        }
        return isBuiltinSlot
          ? `<button type="button" class="text soft-blue" data-act="launch" data-id="${esc(inst.id)}">启动</button>`
          : '';
      }
      const syncBtn = inst.versionStale
        ? `<button type="button" class="text soft-blue" data-act="heal" data-id="${esc(inst.id)}" data-tip="清理旧版本 Chromium 缓存、修复软链并记录客户端 ${esc(inst.appVersion || '')}">同步更新</button>`
        : '';
      const restartUpdateBtn = inst.runtimeStale
        ? `<button type="button" class="text soft-blue" data-act="restart-update" data-id="${esc(inst.id)}" data-tip="优雅重启该窗口以加载 Antigravity ${esc(inst.appVersion || '')}，并清理旧版本缓存">重启更新</button>`
        : '';
      return inst.running
        ? `<button type="button" class="text ghost" data-act="focus" data-id="${esc(inst.id)}">聚焦</button>${enableHudBtn}${restartUpdateBtn}
           <button type="button" class="text ghost" data-act="heal" data-id="${esc(inst.id)}">自愈</button>
           <button type="button" class="text danger" data-act="stop" data-id="${esc(inst.id)}">停止</button>`
        : `<button type="button" class="text soft-blue" data-act="launch" data-id="${esc(inst.id)}">启动</button>
           ${syncBtn}
           <button type="button" class="text ghost" data-act="heal" data-id="${esc(inst.id)}">自愈</button>
           <button type="button" class="text danger" data-act="delete" data-id="${esc(inst.id)}">删除</button>`;
    };

    const gridEl = $('instance-grid');

    // Compute lightweight fingerprint so identical SSE ticks skip all DOM & i18n work.
    const gridFp = JSON.stringify([
      state.currency,
      state.usdToCny,
      accounts.map((a) => [
        a.key, a.displayName, a.planName, a.onlineCount, a.liveState, a.activeSessions,
        Math.round((a.todayUsd || 0) * 100), Math.round(a.todayTokens || 0), Math.round(a.todayCacheHitRate || 0),
        a.cachedQuota ? 1 : 0,
        (a.buckets || []).filter((b) => !b.disabled).slice(0, 4).map((b) => [
          b.groupName, b.window, Math.round((b.remainingPct || 0) * 10),
          Math.floor((b.resetUnix || 0) / 60),
          b.exhaustsBeforeReset ? 1 : 0,
          Math.round((b.minutesUntilEmpty || (b.hoursUntilEmpty || 0) * 60)),
          Math.round((b.paceRatio || 0) * 10),
        ]),
        a.context ? [a.context.cascadeId, Math.round((a.context.usagePct || 0) * 10), Math.round((a.context.estimatedTokensUsed || 0) / 100)] : null,
        (a.instances || []).map((s) => [s.id, s.running ? 1 : 0, s.cdpPort || 0, s.liveState, s.accountMismatch || '', s.hostKeychainLinked ? 1 : 0, s.versionStale ? 1 : 0, s.runtimeStale ? 1 : 0]),
      ]),
    ]);
    if (renderFp.instanceGrid === gridFp) {
      return;
    }
    renderFp.instanceGrid = gridFp;

    const openFolds = new Set(
      Array.from(gridEl.querySelectorAll('details.acct-slots-fold[open][data-acct-fold]'))
        .map((d) => d.dataset.acctFold),
    );

    const prefixCounts = {};
    accounts.forEach((a) => {
      const p = String(a.displayName || '').split('@')[0].toLowerCase();
      prefixCounts[p] = (prefixCounts[p] || 0) + 1;
    });
    const shortAcctLabel = (full) => {
      const s = String(full || '');
      if (!s.includes('@')) return s;
      const p = s.split('@')[0];
      return prefixCounts[p.toLowerCase()] === 1 ? p : s;
    };

    const buildAccountRingsData = (acct) => {
      const activeBuckets = sortQuotaBuckets(acct.buckets || []).filter((b) => !b.disabled);
      const list = activeBuckets.slice(0, 4).map((b) => {
        const pct = Math.max(0, Math.min(100, b.remainingPct || 0));
        const minsEmpty = Number(b.minutesUntilEmpty || 0);
        const hrsEmpty = Number(b.hoursUntilEmpty || 0);
        const exhaustSoon = Boolean(b.exhaustsBeforeReset && (minsEmpty > 0 || hrsEmpty > 0) && (pct <= 50 || (minsEmpty > 0 ? minsEmpty <= 360 : hrsEmpty <= 6)));
        const tone = pct <= 15 ? 'danger' : (pct <= 35 || exhaustSoon) ? 'warn' : '';
        const reset = fmtResetLeft(b.resetUnix);
        const resetShort = fmtResetShort(b.resetUnix);
        const resetText = reset ? (reset === '即将重置' ? reset : `${reset}后重置`) : (acct.cachedQuota ? '离线快照' : '');
        const exhaustText = exhaustSoon ? fmtExhaustTip(b) : '';
        const grp = localizeQuotaGroupShort(b.groupName);
        const win = localizeQuotaWindow(b);
        const ringLbl = grp ? `${grp} ${win}` : win;
        const ringSub = exhaustSoon ? fmtExhaustShort(b) : resetShort;
        const qName = localizeQuotaName(b);
        const qTip = [resetText, exhaustText].filter(Boolean).join(' · ') || '配额正常';
        return {
          ringKey: `q:${b.groupName || ''}:${b.window || ''}`,
          pct,
          label: ringLbl,
          sub: ringSub,
          subWarn: exhaustSoon,
          tone,
          tipTitle: qName,
          tip: qTip,
        };
      });
      const ctx = acct.context;
      if (ctx) {
        const cpct = Math.max(0, Math.min(100, ctx.usagePct || 0));
        const cTone = cpct >= 80 ? 'danger' : cpct >= 60 ? 'warn' : 'ctx';
        const ctxTitle = ctx.title || ctx.cascadeId || '当前会话';
        list.push({
          ringKey: 'ctx',
          pct: cpct,
          label: '上下文',
          sub: fmtTokens(ctx.estimatedTokensUsed),
          subWarn: false,
          tone: cTone,
          tipTitle: ctxTitle,
          tip: `${ctx.model ? `${ctx.model} · ` : ''}${fmtTokens(ctx.estimatedTokensUsed)} / ${fmtTokens(ctx.maxContextTokens)}`,
        });
      }
      return list;
    };

    // Fast path: zero-flicker in-place SVG & metric patching when card/ring/slot topology is unchanged.
    const existingCards = Array.from(gridEl.children).filter((el) => el.matches && el.matches('article.subscription-card[data-acct-key]'));
    const canPatchInPlace = accounts.length > 0 && existingCards.length === accounts.length && accounts.every((acct, idx) => {
      const card = existingCards[idx];
      if (!card || card.dataset.acctKey !== String(acct.key || '')) return false;
      const slots = acct.instances || [];
      const structSig = [
        (acct.onlineCount || 0) > 0 ? 1 : 0,
        acct.liveState || '',
        acct.activeSessions || 0,
        acct.planName || '',
        slots.map((s) => `${s.id}:${s.running ? 1 : 0}:${s.cdpPort ? 1 : 0}:${s.accountMismatch || ''}:${s.hostKeychainLinked ? 1 : 0}:${s.versionStale ? 1 : 0}:${s.runtimeStale ? 1 : 0}`).join(','),
        buildAccountRingsData(acct).map((r) => r.ringKey).join(','),
        (Number(acct.todayUsd || 0) > 0 || Number(acct.todayTokens || 0) > 0) ? 1 : 0,
      ].join('|');
      return card.dataset.structSig === structSig;
    });

    if (canPatchInPlace) {
      accounts.forEach((acct, idx) => {
        const card = existingCards[idx];
        const ringsData = buildAccountRingsData(acct);
        ringsData.forEach((r) => {
          const itemEl = card.querySelector(`.ring-item[data-ring-key="${CSS.escape(r.ringKey)}"]`);
          if (!itemEl) return;
          const p = Math.max(0, Math.min(100, Number(r.pct || 0)));
          const offset = (RING_C * (1 - p / 100)).toFixed(2);
          const arcCls = ['ring-arc', r.tone, p <= 0.1 ? 'empty' : ''].filter(Boolean).join(' ');
          const pctCls = ['ring-pct', (r.tone === 'danger' || r.tone === 'warn') ? r.tone : ''].filter(Boolean).join(' ');
          const arcEl = itemEl.querySelector('.ring-arc');
          if (arcEl) {
            if (arcEl.getAttribute('stroke-dashoffset') !== offset) arcEl.setAttribute('stroke-dashoffset', offset);
            if (arcEl.getAttribute('class') !== arcCls) arcEl.setAttribute('class', arcCls);
          }
          const pctEl = itemEl.querySelector('.ring-pct');
          const pctTxt = `${p.toFixed(0)}%`;
          if (pctEl) {
            if (pctEl.textContent !== pctTxt) pctEl.textContent = pctTxt;
            if (pctEl.className !== pctCls) pctEl.className = pctCls;
          }
          const subEl = itemEl.querySelector('.ring-sub');
          if (subEl) {
            const subCls = r.subWarn ? 'ring-sub warn' : 'ring-sub';
            if (subEl.className !== subCls) subEl.className = subCls;
            subEl.hidden = !r.sub;
            if (r.sub && subEl.dataset.rawText !== r.sub) {
              subEl.dataset.rawText = r.sub;
              subEl.textContent = r.sub;
            }
          }
          if (r.tipTitle && itemEl.dataset.rawTipTitle !== r.tipTitle) {
            itemEl.dataset.rawTipTitle = r.tipTitle;
            itemEl.dataset.tipTitle = r.tipTitle;
          }
          if (r.tip && itemEl.dataset.rawTip !== r.tip) {
            itemEl.dataset.rawTip = r.tip;
            itemEl.dataset.tip = r.tip;
          }
        });
        const usageEl = card.querySelector('[data-acct-usage]');
        if (usageEl) {
          const nextUsage = `今日 ${fmtMoney(acct.todayUsd)}`;
          const nextTip = `吞吐 ${fmtTokens(acct.todayTokens)} · 命中 ${(acct.todayCacheHitRate || 0).toFixed(0)}%`;
          if (usageEl.dataset.rawText !== nextUsage) {
            usageEl.dataset.rawText = nextUsage;
            usageEl.textContent = nextUsage;
          }
          if (usageEl.dataset.rawTip !== nextTip) {
            usageEl.dataset.rawTip = nextTip;
            usageEl.dataset.tip = nextTip;
          }
        }
      });
      syncActiveTipAfterRender();
      return;
    }

    gridEl.innerHTML = accounts.length ? accounts.map((acct) => {
      const slots = acct.instances || [];
      const isOnline = (acct.onlineCount || 0) > 0;
      const isWait = acct.liveState === 'waiting_approval';
      const mismatchSlot = slots.find((s) => s.accountMismatch);
      const keychainSlot = slots.find((s) => s.hostKeychainLinked);
      const noCdpSlot = slots.find((s) => s.running && !s.cdpPort);
      const restartSlot = slots.find((s) => s.runtimeStale);
      const staleSlot = slots.find((s) => s.versionStale);
      const isoWarnBadge = mismatchSlot
        ? `<span class="badge pill err" data-tip="${esc(`账号串号：当前读到 ${mismatchSlot.accountMismatch}（期望 ${mismatchSlot.sandboxAccount || acct.displayName}），请勿在该窗口内退出登录，先执行安全修复并重启实例`)}"><i class="b-dot"></i>账号串号</span>`
        : keychainSlot
          ? `<span class="badge pill warn" data-tip="${esc('沙盒仍软链宿主钥匙串，Antigravity >= 2.36 启动后会串号，请点击自愈或安全修复')}">共享钥匙串</span>`
          : restartSlot
            ? `<span class="badge pill warn" data-tip="${esc(`客户端已更新到 ${restartSlot.appVersion}，窗口仍运行旧版本内核（${restartSlot.runtimeVersion || restartSlot.recordedAppVersion || '旧版'}），点击「重启更新」加载新版本`)}">待重启</span>`
            : staleSlot
              ? `<span class="badge pill warn" data-tip="${esc(`实例记录版本 ${staleSlot.recordedAppVersion || '未记录'}，当前客户端 ${staleSlot.appVersion}，点击「同步更新」清理旧版本缓存`)}">待同步</span>`
              : noCdpSlot
                ? `<span class="badge pill warn" data-tip="${esc('该窗口未开启 CDP 调试口，点击「开启浮窗」即可优雅重启并启用窗口悬浮窗')}">无浮窗</span>`
                : '';
      const stateLabel = !isOnline
        ? '<span class="badge pill">离线</span>'
        : isWait
          ? '<span class="badge pill warn"><i class="b-dot"></i>待确认</span>'
          : acct.liveState === 'running'
            ? `<span class="badge pill ok"><i class="b-dot"></i>运行 ${acct.activeSessions || 1}</span>`
            : '<span class="badge pill ok"><i class="b-dot"></i>空闲</span>';
      const shortPlan = shortPlanName(acct.planName);
      const plan = shortPlan ? `<span class="plan" data-tip="${esc(acct.planName)}">${esc(shortPlan)}</span>` : '';

      let subText = '';
      if (slots.length === 1) {
        const s0 = slots[0];
        const versionMeta = s0.versionStale
          ? `${s0.recordedAppVersion || '未记录'} → ${s0.appVersion}（待同步）`
          : s0.runtimeStale
            ? `${s0.runtimeVersion || s0.recordedAppVersion || '旧版'} → ${s0.appVersion}（待重启）`
            : '';
        const metaVer = [s0.hub?.lsVersion ? `内核 ${s0.hub.lsVersion}` : '', versionMeta, s0.cdpPort ? `端口 ${s0.cdpPort}` : ''].filter(Boolean).join(' · ');
        subText = [s0.label || s0.id, metaVer, slotKindText(s0)].filter(Boolean).join(' · ');
      } else {
        subText = `${slots.length} 个实例 · ${acct.onlineCount || 0} 在线`;
      }
      const todayDetail = `今日 ${fmtMoney(acct.todayUsd)} · ${fmtTokens(acct.todayTokens)} · 命中 ${(acct.todayCacheHitRate || 0).toFixed(0)}%`;
      const headTip = [acct.displayName, acct.planName || '', subText, todayDetail, acct.cachedQuota ? '离线快照' : ''].filter(Boolean).join(' · ');

      const ringsData = buildAccountRingsData(acct);
      const rings = ringsData.map(renderRingItem);

      const hasUsage = Number(acct.todayUsd || 0) > 0 || Number(acct.todayTokens || 0) > 0;
      const usageSpan = hasUsage
        ? `<span data-acct-usage="1" data-tip="吞吐 ${fmtTokens(acct.todayTokens)} · 命中 ${(acct.todayCacheHitRate || 0).toFixed(0)}%">今日 ${fmtMoney(acct.todayUsd)}</span>`
        : '';

      const slotsHTML = slots.length > 1
        ? `<details class="acct-slots-fold acct-foot" data-acct-fold="${esc(acct.key)}"${openFolds.has(acct.key) ? ' open' : ''}>
            <summary>
              <span>${usageSpan ? `${usageSpan} · ` : ''}${slots.length} 个实例 (${acct.onlineCount || 0} 在线)</span>
              <span class="fold-chev"><svg width="10" height="10" viewBox="0 0 10 10"><path d="M2.5 3.75 5 6.25 7.5 3.75" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/></svg></span>
            </summary>
            <div class="acct-slots">${slots.map((s) => {
              const sDot = !s.running ? '' : s.accountMismatch ? 'err' : s.liveState === 'waiting_approval' ? 'warn' : 'ok';
              const sMeta = [
                s.accountMismatch ? `串号：当前读到 ${s.accountMismatch}（请勿在该窗口内登出，先执行安全修复并重启）` : '',
                s.hostKeychainLinked ? '仍软链宿主钥匙串（请执行自愈或安全修复）' : '',
                s.hub?.lsVersion ? `内核 ${s.hub.lsVersion}` : '',
                s.versionStale ? `客户端 ${s.recordedAppVersion || '未记录'} → ${s.appVersion}（待同步）` : '',
                s.runtimeStale ? `内核 ${s.runtimeVersion || s.recordedAppVersion || '旧版'} → ${s.appVersion}（待重启）` : '',
                s.cdpPort ? `端口 ${s.cdpPort}` : (s.running ? '未开 CDP（点击「开启浮窗」重启启用）' : ''),
                slotKindText(s),
              ].filter(Boolean).join(' · ');
              const sWarnBadge = s.accountMismatch
                ? '<span class="badge pill err">账号串号</span>'
                : s.hostKeychainLinked
                  ? '<span class="badge pill warn">共享钥匙串</span>'
                  : s.runtimeStale
                    ? '<span class="badge pill warn">待重启</span>'
                    : s.versionStale
                      ? '<span class="badge pill warn">待同步</span>'
                      : (s.running && !s.cdpPort)
                        ? '<span class="badge pill warn">无浮窗</span>'
                        : '';
              return `
                <div class="acct-slot">
                  <span class="acct-slot-main"${sMeta ? ` data-tip="${esc(sMeta)}"` : ''}>
                    <span class="ci-dot ${sDot}"></span>
                    <b>${esc(s.label || s.id)}</b>${sWarnBadge}
                  </span>
                  <div class="acts">${renderSlotButtons(s)}</div>
                </div>`;
            }).join('')}</div>
          </details>`
        : '';

      const singleActs = slots.length === 1 ? renderSlotButtons(slots[0]) : '';
      const footHTML = slots.length <= 1 && (singleActs || hasUsage)
        ? `<div class="subscription-foot acct-foot">
            ${usageSpan || '<span></span>'}
            ${singleActs ? `<div class="acts">${singleActs}</div>` : ''}
          </div>`
        : '';

      const structSig = [
        isOnline ? 1 : 0,
        acct.liveState || '',
        acct.activeSessions || 0,
        acct.planName || '',
        slots.map((s) => `${s.id}:${s.running ? 1 : 0}:${s.cdpPort ? 1 : 0}:${s.accountMismatch || ''}:${s.hostKeychainLinked ? 1 : 0}:${s.versionStale ? 1 : 0}:${s.runtimeStale ? 1 : 0}`).join(','),
        ringsData.map((r) => r.ringKey).join(','),
        hasUsage ? 1 : 0,
      ].join('|');

      const cardCls = `subscription-card ${isOnline ? 'is-online' : 'is-offline'}${isWait ? ' waiting' : ''}`;
      return `
        <article class="${cardCls}" data-acct-key="${esc(acct.key || '')}" data-struct-sig="${esc(structSig)}">
          <div class="subscription-head" data-tip-title="${esc(acct.displayName)}" data-tip="${esc(headTip)}">
            <b data-no-i18n>${esc(shortAcctLabel(acct.displayName))}</b>
            <div class="subscription-head-right">
              ${isoWarnBadge}
              ${plan}
              ${stateLabel}
            </div>
          </div>
          ${rings.length ? `<div class="ring-row${rings.length <= 3 ? ' few' : ''}">${rings.join('')}</div>` : `<span class="badge">${isOnline ? '同步中…' : '未运行'}</span>`}
          ${slotsHTML}
          ${footHTML}
        </article>`;
    }).join('') : `<div class="list grid-span-full">${renderEmptyState(
      '暂无账号',
      '启动 Antigravity 或新建隔离实例',
      '<button type="button" class="text primary" data-open-create="1">+ 新建实例</button>',
    )}</div>`;
    syncActiveTipAfterRender();
  }

  function refreshQuotaRecommend(force = false) {
    const now = Date.now();
    if (!force && (recommendInFlight || now - lastRecommendFetchAt < 15000)) return;
    recommendInFlight = true;
    api('/api/quota/recommend?pool=auto')
      .then((rec) => {
        lastRecommendFetchAt = Date.now();
        state.recommend = rec;
        if (state.overview) renderRecommendStrip(state.overview);
      })
      .catch(() => {})
      .finally(() => {
        recommendInFlight = false;
      });
  }

  function pickLatestHandoffTarget(ov) {
    const live = (ov?.liveSessions || []).find((s) => s.conversationId);
    if (live) return { cascadeId: live.conversationId, instance: live.instanceId || 'all' };
    const ctx = (ov?.accounts || []).map((a) => a.context).find((c) => c && c.cascadeId);
    if (ctx) return { cascadeId: ctx.cascadeId, instance: 'all' };
    return null;
  }

  async function copyLatestHandoff(btn) {
    const target = pickLatestHandoffTarget(state.overview);
    if (!target) {
      showStatus('暂无可交接的活跃会话', 'warn');
      return;
    }
    if (btn) setBtnBusy(btn, true, '生成中…');
    try {
      const lang = isEnglishUI() ? 'en' : 'zh';
      const q = new URLSearchParams({
        cascadeId: target.cascadeId,
        instance: target.instance || 'all',
        mode: 'handoff',
        redact: '1',
        lang,
      }).toString();
      const res = await api('/api/conversation/export?' + q);
      const md = res?.export?.markdown || '';
      if (!md) throw new Error('导出内容为空');
      await copyText(md, '交接简报');
    } catch (e) {
      showStatus('生成交接简报失败：' + humanizeError(e), 'err');
    } finally {
      if (btn) setBtnBusy(btn, false);
    }
  }

  function renderRecommendStrip(ov) {
    const host = $('recommend-strip-host');
    if (!host) return;
    const accounts = ov?.accounts || [];
    const instances = ov?.instances || [];
    const rec = state.recommend;

    // Detect if any active account is running low or exhausting soon
    let hasPressure = false;
    for (const a of accounts) {
      if ((a.onlineCount || 0) <= 0) continue;
      for (const b of a.buckets || []) {
        if (b.disabled) continue;
        const pct = Number(b.remainingPct || 0);
        if (pct <= 35 || b.exhaustsBeforeReset) {
          hasPressure = true;
          break;
        }
      }
      if (hasPressure) break;
    }

    let best = null;
    let isStandby = false;
    if (rec && rec.ok && rec.instanceId) {
      best = {
        instanceId: rec.instanceId,
        email: rec.email || rec.instanceId,
        remainingPct: Number(rec.remainingPct || 0),
        windowName: rec.windowName || rec.pool || '',
        running: true,
      };
    } else if (rec && Array.isArray(rec.standbyCandidates) && rec.standbyCandidates.length > 0) {
      const sb = rec.standbyCandidates[0];
      best = {
        instanceId: sb.instanceId,
        email: sb.email || sb.instanceId,
        remainingPct: Number(sb.remainingPct || 100),
        windowName: sb.windowName || '',
        running: false,
      };
      isStandby = true;
    } else if (accounts.length >= 2) {
      // Pure client-side fallback before /api/quota/recommend returns
      let topScore = -1;
      for (const a of accounts) {
        const slot = (a.instances || []).find((s) => s.running && !s.accountMismatch) || (a.instances || []).find((s) => !s.accountMismatch);
        if (!slot) continue;
        const activeB = (a.buckets || []).filter((b) => !b.disabled);
        if (!activeB.length) continue;
        const minPct = Math.min(...activeB.map((b) => Number(b.remainingPct || 0)));
        const score = minPct + (slot.running ? 1 : 0);
        if (score > topScore) {
          topScore = score;
          best = {
            instanceId: slot.id,
            email: a.displayName || slot.id,
            remainingPct: minPct,
            windowName: '',
            running: !!slot.running,
          };
          isStandby = !slot.running;
        }
      }
    }

    const showStrip = Boolean(best && (accounts.length >= 2 || hasPressure || isStandby));
    const handoffTarget = pickLatestHandoffTarget(ov);
    const ovHandoffBtn = $('btn-overview-handoff');
    if (ovHandoffBtn) ovHandoffBtn.hidden = showStrip || !handoffTarget;
    const fp = showStrip
      ? JSON.stringify([best.instanceId, best.email, Math.round(best.remainingPct), best.windowName, best.running, isStandby, hasPressure, Boolean(handoffTarget)])
      : 'hidden';
    if (renderFp.recommendStrip === fp) return;
    renderFp.recommendStrip = fp;

    if (!showStrip) {
      host.innerHTML = '';
      return;
    }

    const shortLabel = String(best.email || best.instanceId).split('@')[0];
    const instObj = instances.find((i) => i.id === best.instanceId);
    const isRunning = instObj ? !!instObj.running : !!best.running;
    const actBtn = isRunning
      ? `<button type="button" class="text" data-act="focus" data-id="${esc(best.instanceId)}">聚焦</button>`
      : `<button type="button" class="text soft-blue" data-act="launch" data-id="${esc(best.instanceId)}">启动</button>`;
    const handoffBtn = handoffTarget
      ? `<button type="button" class="text ghost" data-rec-act="handoff" data-tip="导出最近会话脱敏交接简报到剪贴板">复制交接</button>`
      : '';
    const standbyTag = isStandby ? '<span class="badge ok">待命已满</span>' : '';
    const metaParts = [
      best.windowName || '',
      `${Math.round(best.remainingPct)}%`,
    ].filter(Boolean).join(' · ');

    host.innerHTML = `
      <div class="recommend-strip${hasPressure ? ' is-urgent' : ''}">
        <div class="recommend-strip-main">
          <span class="badge pill ${hasPressure ? 'warn' : 'ok'}"><i class="b-dot"></i>推荐切换</span>
          <strong data-no-i18n>${esc(shortLabel)}</strong>
          ${standbyTag}
          <span class="recommend-strip-meta">${esc(metaParts)}</span>
        </div>
        <div class="recommend-strip-acts">
          ${handoffBtn}
          ${actBtn}
        </div>
      </div>
    `;
  }

  // 客户端自动更新后的实例收敛横幅：提示版本变更、已自动同步的实例、以及一键恢复更新前窗口。
  function renderVersionSyncBanner(ov) {
    const el = $('version-sync-banner');
    if (!el) return;
    const vu = ov && ov.versionUpdate;
    const pending = Array.isArray(ov && ov.pendingRestart) ? ov.pendingRestart : [];
    const stale = ((ov && ov.instances) || [])
      .filter((it) => it.kind === 'profile' && it.versionStale)
      .map((it) => it.id);
    if (!vu && !pending.length && !stale.length) {
      el.hidden = true;
      el.innerHTML = '';
      return;
    }

    const appLabel = ov && ov.appVersion ? `Antigravity ${ov.appVersion}` : 'Antigravity';
    const parts = [];
    if (vu) {
      const arrow = vu.from ? `（${esc(vu.from)} → ${esc(vu.to || (ov && ov.appVersion) || '')}）` : '';
      parts.push(`<strong>${esc(appLabel)} 已更新</strong>${arrow}`);
      if (vu.autoSynced) {
        parts.push(`已自动同步 ${vu.autoSynced} 个已停止实例`);
      } else if (vu.autoSyncPending) {
        parts.push('正在自动同步已停止实例…');
      }
      if (vu.autoSyncFailed) {
        parts.push(`<span class="warn-text">${vu.autoSyncFailed} 个实例同步失败</span>`);
      }
    } else {
      parts.push(`<strong>${esc(appLabel)}</strong>`);
    }
    if (stale.length) {
      parts.push(`${stale.length} 个实例待同步`);
    }
    if (pending.length) {
      parts.push(`<span class="warn-text">${pending.length} 个窗口仍在运行旧版本，需重启加载新版本</span>`);
    }

    const resume = Array.isArray(vu && vu.resumeCandidates) ? vu.resumeCandidates : [];
    const actions = [
      stale.length
        ? `<button type="button" class="text soft-blue" data-version-act="sync">一键同步 (${stale.length})</button>`
        : '',
      pending.length
        ? `<button type="button" class="text soft-blue" data-version-act="sync-restart">同步并重启 (${pending.length})</button>`
        : '',
      resume.length
        ? `<button type="button" class="text primary" data-version-act="resume">恢复更新前窗口 (${resume.length})</button>`
        : '',
      '<button type="button" class="text ghost" data-version-act="ack">知道了</button>',
    ].filter(Boolean).join('');

    el.className = `forensics-banner${pending.length ? ' tone-watch' : ''}`;
    el.innerHTML = `
      <div class="forensics-banner-main">${parts.join('<span aria-hidden="true">·</span>')}</div>
      <div class="acts">${actions}</div>`;
    el.hidden = false;
  }

  async function loadTelemetry() {
    const seq = ++NS.telReqSeq;
    try {
      const qsParams = new URLSearchParams({
        preset: state.preset,
        mode: state.mode,
        instance: state.telInst,
        workspace: state.telWs || 'all',
      });
      if (state.telSource && state.telSource !== 'all') {
        qsParams.set('source', state.telSource);
      }
      const qsStr = qsParams.toString();
      const [res, hm] = await Promise.all([
        api('/api/telemetry?' + qsStr),
        api('/api/telemetry/heatmap?' + new URLSearchParams({ instance: state.telInst, mode: state.mode, weeks: '26' }).toString()).catch(() => null),
      ]);
      if (seq !== NS.telReqSeq) return;
      state.telemetry = res;
      if (hm && hm.ok) state.heatmap = hm;
      if (res.pricing) state.usdToCny = res.pricing.usdToCny || state.usdToCny;
      renderTelemetry();
      syncSegThumb($('telemetry-presets'), true);
    } catch (e) {
      if (seq === NS.telReqSeq) showStatus('加载账单失败：' + humanizeError(e), 'err');
    }
  }

  function renderTelemetryHealthStrip(sum) {
    const el = $('tel-health-strip');
    if (!el) return;
    if (!sum || !sum.calls) {
      el.hidden = true;
      return;
    }
    const busts = Number(sum.cacheBustCount || 0);
    const compacted = Number(sum.compactedTurns || 0);
    const wasted = Number(sum.estimatedWastedUsd || 0);
    const cacheRate = Number(sum.cacheHitRate || 0);
    let tone = 'tone-healthy';
    let lead = `缓存健康 · 命中率 ${cacheRate.toFixed(1)}%`;
    if (busts >= 3 || wasted >= 0.5) {
      tone = 'tone-critical';
      lead = `检测到 ${busts} 次缓存断崖 · 估算多花 ${fmtMoney(wasted)}`;
    } else if (busts > 0 || (sum.calls >= 8 && cacheRate < 55)) {
      tone = 'tone-watch';
      lead = busts > 0
        ? `检测到 ${busts} 次缓存断崖${wasted >= 0.01 ? ` · 估算多花 ${fmtMoney(wasted)}` : ''}`
        : `当前缓存命中率偏低（${cacheRate.toFixed(1)}%）`;
    }
    const meta = [
      compacted > 0 ? `上下文压缩 ${compacted} 次` : '',
      sum.savedByCacheUsd > 0 ? `缓存累计省下 ${fmtMoney(sum.savedByCacheUsd)}` : '',
    ].filter(Boolean).join(' · ');
    el.className = `forensics-banner ${tone}`;
    el.innerHTML = `
      <div class="forensics-banner-main">
        <strong>${esc(lead)}</strong>
        ${meta ? `<span>${esc(meta)}</span>` : ''}
      </div>
    `;
    el.hidden = false;
  }

  function renderTelemetry() {
    const data = state.telemetry;
    if (!data || !data.report) return;
    const rep = data.report;
    const sum = rep.summary || {};
    syncWorkspaceSelectOptions(rep.byWorkspace || []);

    const srcFilter = $('tel-source-filter');
    if (srcFilter) {
      const avail = Array.isArray(data.availableSources)
        ? data.availableSources
        : (Array.isArray(rep.availableSources) ? rep.availableSources : []);
      const showSrc = avail.includes('gemini-cli');
      srcFilter.hidden = !showSrc;
      if (!showSrc && state.telSource !== 'all') {
        state.telSource = 'all';
      }
      if (showSrc) {
        srcFilter.querySelectorAll('.opt').forEach((t) => t.classList.toggle('on', t.dataset.source === state.telSource));
        syncSegThumb(srcFilter, true);
      }
    }

    const pLabel = localizePresetLabel(rep.presetLabel, state.preset);
    const gLabel = localizeGranularity(rep.granularity);
    state.defaultChartMeta = [pLabel, gLabel].filter(Boolean).join(' · ');
    const chartTipEl = $('chart-tooltip');
    if (chartTipEl) {
      chartTipEl.textContent = state.defaultChartMeta;
      chartTipEl.dataset.tip = `扫描耗时 ${(rep.scanMs || 0).toFixed(1)}ms`;
    }

    $('tel-kpis').innerHTML = `
      <div class="kpi" data-tip="共 ${sum.calls || 0} 次调用${sum.imageCalls ? ` · ${sum.imageCalls} 次生图` : ''}">
        <div class="kpi-head"><span class="kpi-label">${esc(pLabel)}消费</span></div>
        <div class="kpi-val"><b>${fmtMoney(sum.totalUsd)}</b></div>
        <span class="kpi-sub">${(sum.calls || 0).toLocaleString()} 次调用</span>
      </div>
      <div class="kpi" data-tip="输入 ${fmtTokens(sum.inputTokens)} · 输出 ${fmtTokens(sum.outputTokens)}">
        <div class="kpi-head"><span class="kpi-label">总 Tokens</span></div>
        <div class="kpi-val"><b>${fmtTokens(sum.totalTokens)}</b></div>
        <span class="kpi-sub">入 ${fmtTokens(sum.inputTokens)} · 出 ${fmtTokens(sum.outputTokens)}</span>
      </div>
      <div class="kpi" data-tip="读取 ${fmtTokens(sum.cacheTokens)} · 已省 ${fmtMoney(sum.savedByCacheUsd)}">
        <div class="kpi-head"><span class="kpi-label">缓存命中</span></div>
        <div class="kpi-val"><b>${(sum.cacheHitRate || 0).toFixed(1)}%</b></div>
        <span class="kpi-sub">省 ${fmtMoney(sum.savedByCacheUsd)}</span>
      </div>
      <div class="kpi" data-tip="${fmtTokens(rep.burnRate15m?.tokensPerMin)}/m · ${rep.burnRate15m?.calls15m || 0} 次调用">
        <div class="kpi-head"><span class="kpi-label">15m 速率</span></div>
        <div class="kpi-val"><b>${fmtMoney(rep.burnRate15m?.usdPerHour)}/h</b></div>
        <span class="kpi-sub">${fmtTokens(rep.burnRate15m?.tokensPerMin)}/m</span>
      </div>
    `;

    renderTelemetryHealthStrip(sum);

    const insightsHost = $('tel-insights-host');
    if (insightsHost) {
      const insights = Array.isArray(rep.insights) ? rep.insights : [];
      insightsHost.innerHTML = insights.length
        ? `<div class="tel-insights-list">${insights.slice(0, 3).map((ins) => {
            const sev = String(ins.severity || 'info').toLowerCase();
            const savedBadge = Number(ins.savedUsd || 0) >= 0.01
              ? `<span class="badge ${sev === 'critical' || sev === 'error' ? 'err' : 'warn'}">${fmtMoney(ins.savedUsd)}</span>`
              : '';
            return `
              <div class="tel-insight-item ${esc(sev)}">
                <div class="tel-insight-main">
                  <strong>${esc(ins.title || '')}</strong>
                  ${ins.detail ? `<span class="tel-insight-detail">${esc(ins.detail)}</span>` : ''}
                </div>
                ${savedBadge}
              </div>`;
          }).join('')}</div>`
        : '';
    }

    renderTrendSVG(rep.trend || []);
    renderHeatmapCard(state.heatmap);

    const wsList = rep.byWorkspace || [];
    const wsSec = $('tel-projects-section');
    const wsActs = $('tel-ws-head-acts');
    if (wsSec) {
      if (wsList.length > 0) {
        wsSec.hidden = false;
        if (wsActs) {
          wsActs.innerHTML = state.telWs !== 'all'
            ? `<button type="button" class="text ghost" data-ws-clear="1">查看全部项目</button>`
            : '';
        }
        const maxWsUsd = Math.max(0.0001, ...wsList.map((w) => w.totalUsd || 0));
        $('tel-ws-list').innerHTML = wsList.map((w) => {
          const val = w.workspace || '__unassigned__';
          const isActive = state.telWs === val;
          const sharePct = Math.max(2, Math.round(((w.totalUsd || 0) / maxWsUsd) * 100));
          const dispName = val === '__unassigned__' ? '未关联工作区' : (w.name || w.workspace);
          const eff = Number(w.efficiencyScore || 0);
          const effBadge = eff > 0
            ? `<span class="ws-eff-badge ${eff >= 80 ? 'good' : eff >= 55 ? 'warn' : 'bad'}" data-tip="缓存与上下文效率评分 (${eff}/100)">${eff}分</span>`
            : '';
          const boundTag = w.boundInstance
            ? `<span class="ws-bound-tag" data-no-i18n data-tip="已绑定实例 ${esc(w.boundInstance)}">@${esc(w.boundInstance)}</span>`
            : '';
          const subParts = [
            `${w.sessions || 0} 会话`,
            w.subagentCalls ? `含子代理 ${w.subagentCalls} 次` : '',
            `缓存 ${(w.cacheRate || 0).toFixed(0)}%`,
            Number(w.wastedUsd || 0) >= 0.01 ? `断崖多花 ${fmtMoney(w.wastedUsd)}` : '',
            w.topModel || '',
          ].filter(Boolean).join(' · ');
          const wTip = [
            w.workspace || '未关联工作区',
            `${w.calls || 0} 次调用`,
            `已省 ${fmtMoney(w.savedUsd)}`,
            w.cacheBusts ? `断崖 ${w.cacheBusts} 次` : '',
          ].filter(Boolean).join(' · ');
          return `
            <div class="row stat clickable${isActive ? ' is-active' : ''}" data-ws-filter="${esc(val)}" data-tip-title="${esc(dispName)}" data-tip="${esc(wTip)}">
              <div class="who">
                <div class="ws-name-row">
                  <div class="name" data-no-i18n>${esc(dispName)}</div>
                  ${effBadge}
                  ${boundTag}
                </div>
                <div class="ws-meta">${esc(subParts)}</div>
              </div>
              <div class="share"><i style="width:${sharePct}%"></i></div>
              <div class="num"><b>${fmtTokens(w.totalTokens)}</b></div>
              <div class="cost">${fmtMoney(w.totalUsd)}</div>
              <div class="ws-actions">
                <button type="button" class="text ghost" data-ws-sessions="${esc(val)}">会话</button>
              </div>
            </div>`;
        }).join('');
      } else {
        wsSec.hidden = true;
      }
    }

    const models = rep.byModel || [];
    const maxModelUsd = Math.max(0.0001, ...models.map((m) => m.totalUsd || 0));
    $('tel-models-list').innerHTML = models.length ? models.map((m) => {
      const sharePct = Math.max(2, Math.round(((m.totalUsd || 0) / maxModelUsd) * 100));
      const mTip = `${m.calls || 0} 次 · 缓存 ${fmtTokens(m.cacheTokens)} · 入 ${fmtTokens(m.inputTokens)} / 出 ${fmtTokens(m.outputTokens)}`;
      return `
        <div class="row stat" data-tip-title="${esc(m.modelName)}" data-tip="${esc(mTip)}">
          <div class="who">
            <div class="name">${esc(m.modelName)}</div>
          </div>
          <div class="share"><i style="width:${sharePct}%"></i></div>
          <div class="num"><b>${fmtTokens(m.totalTokens)}</b></div>
          <div class="cost">${fmtMoney(m.totalUsd)}</div>
        </div>`;
    }).join('') : renderEmptyState('暂无模型统计');

    const accts = (rep.byAccount && rep.byAccount.length) ? rep.byAccount : (rep.byInstance || []);
    const instSec = $('tel-inst-section');
    const singleAcct = (state.overview?.accounts?.length || accts.length) <= 1 && (state.overview?.instances?.length || 0) <= 1;
    if (instSec) instSec.hidden = singleAcct && accts.length <= 1;
    const maxAcctUsd = Math.max(0.0001, ...accts.map((a) => a.totalUsd || 0));
    $('tel-inst-list').innerHTML = accts.length ? accts.map((a) => {
      const sharePct = Math.max(2, Math.round(((a.totalUsd || 0) / maxAcctUsd) * 100));
      const label = a.account || a.instanceId || '--';
      const slots = (a.instanceIds && a.instanceIds.length > 1) ? ` · ${a.instanceIds.join(' + ')}` : '';
      const aTip = `${a.calls || 0} 次 · 命中 ${(a.cacheRate || 0).toFixed(1)}%${slots}`;
      return `
        <div class="row stat" data-tip-title="${esc(label)}" data-tip="${esc(aTip)}">
          <div class="who">
            <div class="name">${esc(label)}</div>
          </div>
          <div class="share"><i style="width:${sharePct}%"></i></div>
          <div class="num"><b>${fmtTokens(a.totalTokens)}</b></div>
          <div class="cost">${fmtMoney(a.totalUsd)}</div>
        </div>`;
    }).join('') : renderEmptyState('暂无账号统计');

    const calls = rep.recentCalls || [];
    $('tel-calls-body').innerHTML = calls.length ? calls.map((rc, idx) => `
      <tr class="clickable" data-call-idx="${idx}">
        <td class="mono">${esc(rc.timeStr)}</td>
        <td class="clip" data-no-i18n data-tip="${esc(rc.account || rc.instanceId)}">${esc(rc.account || rc.instanceId)}</td>
        <td class="clip" data-no-i18n data-tip="${esc([rc.title || rc.cascadeId || '未命名', rc.workspace || ''].filter(Boolean).join(' · '))}">${esc(rc.title || rc.cascadeId || '未命名')}</td>
        <td class="clip">${esc(rc.modelName)}</td>
        <td class="num">${fmtTokens(rc.inputTokens)}</td>
        <td class="num">${fmtTokens(rc.cacheTokens)}</td>
        <td class="num">${fmtTokens(rc.outputTokens)}</td>
        <td class="num mono">${rc.tps > 0 ? `${rc.tps.toFixed(1)}` : '--'}${rc.ttftMs > 0 ? ` · ${fmtMsShort(rc.ttftMs)}` : ''}</td>
        <td class="num td-cost">${fmtMoney(rc.usd)}</td>
      </tr>
    `).join('') : '<tr><td colspan="9" class="td-empty">暂无调用记录</td></tr>';
    syncActiveTipAfterRender();
  }


  // ---- 视图 3：会话与上下文 ----
  // ---- 页面可见性感知、单飞合并与 SSE 节流刷新（防止隐藏桌面窗口/标签空转耗电） ----
  let overviewInFlight = null;
  let sessionsInFlight = null;
  let lastOverviewFetchAt = 0;
  let lastSessionsFetchAt = 0;
  let pendingOverviewRefresh = false;
  let pendingSessionsRefresh = false;
  let sseRefreshTimer = null;
  let sseQueuedKind = '';
  const delayedOverviewTimers = new Set();
  const MIN_SSE_REFRESH_MS = 1200;
  const VISIBLE_STALE_MS = 15000;

  function clearDelayedOverviewTimers() {
    for (const id of delayedOverviewTimers) clearTimeout(id);
    delayedOverviewTimers.clear();
  }

  function scheduleDeferredOverview(delayMs) {
    const id = setTimeout(() => {
      delayedOverviewTimers.delete(id);
      if (!isPageHidden()) loadOverview(true);
      else pendingOverviewRefresh = true;
    }, delayMs);
    delayedOverviewTimers.add(id);
  }

  function isPageHidden() {
    return Boolean(document.hidden);
  }

  async function loadSessions(reset = true) {
    if (sessionsInFlight) return sessionsInFlight;
    const run = (async () => {
      try {
        const q = $('session-search-input').value.trim();
        const offset = reset ? 0 : (state.sessionPage?.offset || 0);
        const data = await api('/api/sessions?' + new URLSearchParams({
          q,
          instance: state.searchInst,
          workspace: state.searchWs || 'all',
          limit: '30',
          offset: String(offset),
        }).toString());
        lastSessionsFetchAt = Date.now();
        pendingSessionsRefresh = false;
        const incoming = data.hits || [];
        if (reset || !state.sessions) {
          state.sessions = data;
          state.sessionSelected.clear();
        } else {
          state.sessions = {
            ...data,
            hits: [...(state.sessions.hits || []), ...incoming],
          };
        }
        state.sessionPage = {
          offset: offset + incoming.length,
          hasMore: Boolean(data.hasMore),
        };
        const wsFromHits = incoming
          .filter((h) => h.workspace)
          .map((h) => ({ workspace: h.workspace, name: h.workspace.split(/[\\/]/).pop() || h.workspace }));
        if (wsFromHits.length > 0) syncWorkspaceSelectOptions(wsFromHits);
        renderSessions();
      } catch (e) {
        showStatus('加载会话失败：' + humanizeError(e), 'err');
      } finally {
        sessionsInFlight = null;
      }
    })();
    sessionsInFlight = run;
    return run;
  }

  function renderSessions() {
    const data = state.sessions;
    if (!data) return;

    const live = (data.live || []).slice().sort((a, b) => {
      const rank = (st) => (st === 'waiting_approval' ? 0 : st === 'running' ? 1 : st === 'error' ? 2 : 3);
      return rank(a.state) - rank(b.state);
    });
    const renderLiveRow = (s) => {
      const wait = s.state === 'waiting_approval';
      const cls = wait ? 'warn' : s.state === 'running' ? 'ok' : s.state === 'error' ? 'err' : '';
      const label = wait ? '待确认' : s.state === 'running' ? '运行' : s.state === 'error' ? '异常' : '空闲';
      const modelLabel = (!s.model || s.model.toLowerCase() === 'unknown') ? '默认模型' : s.model;
      const liveTip = [s.workspace || '', modelLabel, fmtDurationZh(s.durationSec), s.lastTool || ''].filter(Boolean).join(' · ');
      return `
        <div class="row" data-tip="${esc(liveTip)}">
          <span class="ci-dot ${cls}"></span>
          <div class="who">
            <div class="name" data-no-i18n>${esc(s.title || s.conversationId || '活跃会话')}</div>
          </div>
          <span class="badge pill ${cls}">${label}</span>
          <button type="button" class="text ghost" data-act="focus" data-id="${esc(s.instanceId)}">聚焦</button>
        </div>`;
    };
    const liveLimit = 6;
    $('live-sessions-list').innerHTML = live.length
      ? live.slice(0, liveLimit).map(renderLiveRow).join('')
        + (live.length > liveLimit
          ? `<details class="more-fold"><summary>展开其余 ${live.length - liveLimit} 条</summary>${live.slice(liveLimit).map(renderLiveRow).join('')}</details>`
          : '')
      : renderEmptyState('暂无进行中会话');

    const ctxs = data.contexts || [];
    const ctxSec = $('sessions-context-section') || $('context-cards')?.closest('.section-block');
    if (ctxSec) ctxSec.hidden = ctxs.length === 0;
    $('context-cards').innerHTML = ctxs.length ? ctxs.map((entry, idx) => {
      const c = entry.context || {};
      const pct = Math.max(0, Math.min(100, c.usagePct || 0));
      const cls = pct >= 80 ? 'danger' : pct >= 60 ? 'warn' : 'ctx';
      const owner = entry.account || entry.instanceId;
      const topGroups = (c.tokenBreakdown || []).slice(0, 4).map((g) => `${localizeContextGroup(g.name)} ${fmtTokens(g.numTokens)}`).join(' · ');
      const ctxTip = [c.model || '默认模型', topGroups].filter(Boolean).join(' · ');
      return `
        <div class="subscription-card is-online clickable" data-ctx-idx="${idx}" data-tip="${esc(ctxTip)}">
          <div class="subscription-head">
            <b>${esc(owner)}</b>
            <span class="inst-name">${esc(c.title || c.cascadeId || '当前会话')}</span>
            <div class="subscription-head-right">
              <span class="badge pill ${pct >= 80 ? 'err' : pct >= 60 ? 'warn' : 'accent'}">${pct.toFixed(1)}%</span>
            </div>
          </div>
          <div class="quota-track"><i class="${cls}" style="width:${pct}%"></i></div>
          <div class="ctx-foot-meta">
            <span class="mono">${fmtTokens(c.estimatedTokensUsed)} / ${fmtTokens(c.maxContextTokens)}</span>
            ${pct >= 80 ? '<span class="badge warn">建议压缩</span>' : `<span>${esc(c.model || '默认模型')}</span>`}
          </div>
        </div>`;
    }).join('') : '';

    const hits = data.hits || [];
    const hasQuery = $('session-search-input').value.trim().length > 0;
    const selected = state.sessionSelected || new Set();
    $('session-hits').innerHTML = hits.length ? hits.map((h, idx) => {
      const hitTip = `${h.workspace || '无工作区'} · ${h.stepCount || 0} 步${h.modifiedAt ? ` · ${h.modifiedAt}` : ''}`;
      const key = sessionHitKey(h);
      return `
        <div class="row clickable" data-hit-idx="${idx}" data-tip="${esc(hitTip)}">
          <input type="checkbox" class="session-hit-check" data-hit-check="${idx}" aria-label="选择会话" ${selected.has(key) ? 'checked' : ''}>
          <div class="who">
            <div class="name" data-no-i18n>${esc(h.title || h.cascadeId || '未命名')}</div>
            ${hasQuery && h.snippet ? `<div class="sub hit-snippet" data-no-i18n>${esc(h.snippet)}</div>` : ''}
          </div>
          <span class="badge">${esc(h.account || h.instanceId)}</span>
          <button type="button" class="text ghost" data-hit-handoff="${idx}">交接</button>
        </div>`;
    }).join('') : renderEmptyState(hasQuery ? '未找到匹配会话' : '暂无历史会话');

    const bar = $('session-batch-bar');
    if (bar) {
      bar.hidden = hits.length === 0;
      const countEl = $('session-selected-count');
      if (countEl) countEl.textContent = `已选 ${selected.size} 条`;
      const loadState = $('session-load-state');
      if (loadState) loadState.textContent = `已加载 ${hits.length} 条`;
      const loadMore = $('session-load-more');
      if (loadMore) loadMore.hidden = !state.sessionPage?.hasMore;
      const selectAll = $('session-select-all');
      if (selectAll) {
        const pageKeys = hits.map(sessionHitKey);
        const chosen = pageKeys.filter((k) => selected.has(k)).length;
        selectAll.checked = pageKeys.length > 0 && chosen === pageKeys.length;
        selectAll.indeterminate = chosen > 0 && chosen < pageKeys.length;
      }
    }
    syncActiveTipAfterRender();
  }

  function sessionHitKey(hit) {
    return `${hit?.instanceId || 'all'}|${hit?.cascadeId || ''}`;
  }

  // ---- 视图 4：体检与窗口注入 ----

  function syncCurrencyButtons() {
    document.querySelectorAll('#cur-seg .opt[data-currency]').forEach((b) => {
      b.classList.toggle('on', b.dataset.currency === state.currency);
    });
    syncSegThumb($('cur-seg'), false);
  }

  async function loadOverview(force = false) {
    if (!force && overviewInFlight) return overviewInFlight;
    const refreshBtn = $('btn-refresh');
    if (force && refreshBtn) refreshBtn.classList.add('spin');
    maybeRefreshUpdater(force);
    const run = (async () => {
      try {
        const ov = await api('/api/overview' + (force ? '?refresh=1' : ''));
        lastOverviewFetchAt = Date.now();
        pendingOverviewRefresh = false;
        state.overview = ov;
        renderOverview();
        if (state.view === 'doctor') renderDoctor();
      } catch (e) {
        showStatus('刷新数据失败：' + humanizeError(e), 'err');
      } finally {
        if (refreshBtn) refreshBtn.classList.remove('spin');
        overviewInFlight = null;
      }
    })();
    overviewInFlight = run;
    return run;
  }


  function scheduleLiveRefresh(kind = 'overview') {
    if (isPageHidden()) {
      pendingOverviewRefresh = true;
      if (kind === 'sessions' || state.view === 'sessions') {
        pendingSessionsRefresh = true;
      }
      if (sseRefreshTimer) {
        clearTimeout(sseRefreshTimer);
        sseRefreshTimer = null;
      }
      return;
    }

    // Merge queued event priority (sessions/overview > cdp)
    if (!sseQueuedKind || sseQueuedKind === 'cdp') {
      sseQueuedKind = kind || 'overview';
    } else if (kind === 'sessions') {
      sseQueuedKind = 'sessions';
    }

    if (sseRefreshTimer) return;
    const elapsed = Date.now() - lastOverviewFetchAt;
    const delay = elapsed >= MIN_SSE_REFRESH_MS ? 180 : Math.max(180, MIN_SSE_REFRESH_MS - elapsed);
    sseRefreshTimer = setTimeout(() => {
      sseRefreshTimer = null;
      const activeKind = sseQueuedKind || 'overview';
      sseQueuedKind = '';
      if (isPageHidden()) {
        pendingOverviewRefresh = true;
        if (activeKind === 'sessions' || state.view === 'sessions') {
          pendingSessionsRefresh = true;
        }
        return;
      }
      loadOverview(false);
      if (state.view === 'sessions' && activeKind !== 'cdp') {
        loadSessions();
      }
      if (state.view === 'dock' && activeKind !== 'cdp') {
        loadDock(false);
      }
    }, delay);
  }


  function openExternalLink(rawUrl) {
    const raw = String(rawUrl || '').trim();
    if (!raw) return;
    let safeUrl = '';
    try {
      const parsed = new URL(raw);
      if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return;
      safeUrl = parsed.href;
    } catch {
      return;
    }
    if (qs.get('desktop') === '1') {
      fetch('/_desktop/open-url', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ url: safeUrl }),
      }).catch(() => {
        window.open(safeUrl, '_blank', 'noopener,noreferrer');
      });
      return;
    }
    window.open(safeUrl, '_blank', 'noopener,noreferrer');
  }


  function flushPendingOnVisible(forceCheck = false) {
    if (isPageHidden()) return;
    const now = Date.now();
    const overviewStale = pendingOverviewRefresh || (forceCheck && now - lastOverviewFetchAt > MIN_SSE_REFRESH_MS) || (now - lastOverviewFetchAt > VISIBLE_STALE_MS);
    const sessionsStale = state.view === 'sessions' && (pendingSessionsRefresh || (now - lastSessionsFetchAt > VISIBLE_STALE_MS));
    if (overviewStale) {
      pendingOverviewRefresh = false;
      loadOverview(false);
    }
    if (sessionsStale) {
      pendingSessionsRefresh = false;
      loadSessions();
    }
  }

  // ---- 详情弹窗视图组装（调用详情 / 上下文详情 / 历史会话 / 窗口注入诊断） ----
  async function triggerConversationExport(toolbarEl, mode) {
    const cid = toolbarEl?.dataset?.expCid || '';
    const inst = toolbarEl?.dataset?.expInst || 'all';
    if (!cid) return;
    const redact = Boolean(toolbarEl.querySelector('[data-exp-redact]')?.checked);
    const lang = isEnglishUI() ? 'en' : 'zh';
    const q = new URLSearchParams({
      cascadeId: cid,
      instance: inst,
      mode,
      redact: redact ? '1' : '0',
      lang,
    }).toString();

    if (mode === 'handoff') {
      try {
        const res = await api('/api/conversation/export?' + q);
        const md = res?.export?.markdown || '';
        if (!md) throw new Error('导出内容为空');
        await copyText(md, '交接简报');
      } catch (e) {
        showStatus('生成交接简报失败：' + humanizeError(e), 'err');
      }
      return;
    }

    try {
      const res = await api('/api/conversation/export?' + q);
      const exp = res?.export;
      if (!exp || !exp.markdown) throw new Error('导出内容为空');
      const blob = new Blob([exp.markdown], { type: 'text/markdown;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = exp.filename || `agymate-${mode}.md`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      showStatus(`已导出 ${a.download}${exp.redacted ? '（已脱敏）' : ''}`, 'ok');
    } catch (e) {
      showStatus('导出 Markdown 失败：' + humanizeError(e), 'err');
    }
  }

  async function copySessionHandoff(hit) {
    if (!hit?.cascadeId) return;
    const q = new URLSearchParams({
      cascadeId: hit.cascadeId,
      instance: hit.instanceId || 'all',
      mode: 'handoff',
      redact: '1',
      lang: isEnglishUI() ? 'en' : 'zh',
    }).toString();
    try {
      const res = await api('/api/conversation/export?' + q);
      const md = res?.export?.markdown || '';
      if (!md) throw new Error('导出内容为空');
      await copyText(md, '交接简报');
    } catch (e) {
      showStatus('生成交接简报失败：' + humanizeError(e), 'err');
    }
  }

  async function exportSelectedSessions(mode) {
    const items = Array.from(state.sessionSelected || [])
      .map((key) => {
        const idx = key.indexOf('|');
        return { instanceId: key.slice(0, idx), cascadeId: key.slice(idx + 1) };
      })
      .filter((it) => it.instanceId && it.cascadeId);
    if (!items.length) {
      showStatus('请先勾选要导出的会话', 'warn');
      return;
    }
    const triggerBtn = mode === 'handoff' ? $('session-export-handoff') : $('session-export-digest');
    if (triggerBtn) setBtnBusy(triggerBtn, true, '导出中…');
    try {
      const res = await fetch('/api/sessions/export', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          ...(HUB_TOKEN ? { 'X-AgyMate-Token': HUB_TOKEN } : {}),
        },
        body: JSON.stringify({
          items,
          mode,
          redact: true,
          lang: isEnglishUI() ? 'en' : 'zh',
        }),
      });
      if (!res.ok) {
        const text = await res.text();
        throw new Error(text || `HTTP ${res.status}`);
      }
      const blob = await res.blob();
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `agymate-sessions-${new Date().toISOString().replace(/[:T]/g, '-').slice(0, 19)}.zip`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      showStatus(`已打包导出 ${items.length} 条脱敏会话`, 'ok');
    } catch (e) {
      showStatus('批量导出失败：' + humanizeError(e), 'err');
    } finally {
      if (triggerBtn) setBtnBusy(triggerBtn, false);
    }
  }

  function showCallDetailModal(rc) {
    if (!rc) return;
    const tot = (rc.inputTokens || 0) + (rc.cacheTokens || 0) + (rc.outputTokens || 0);
    const actions = rc.cascadeId ? [{
      label: '会话法医与导出',
      cls: 'primary',
      onClick: () => showSessionHitDetailModal({
        cascadeId: rc.cascadeId,
        instanceId: rc.instanceId,
        account: rc.account,
        title: rc.title,
        workspace: rc.workspace,
        modifiedAt: rc.timeStr,
      }),
    }] : [];
    openDetailModal({
      title: '模型调用详情',
      sub: `${rc.timeStr || '--'} · ${rc.modelName || '未知模型'}`,
      tone: 'accent',
      actions,
      bodyHtml: `
        <div class="dtl-grid">
          <div class="dtl-row"><span class="dtl-k">所属账号</span><span class="dtl-val">${esc(rc.account || rc.instanceId || '--')}</span></div>
          <div class="dtl-row"><span class="dtl-k">会话标题</span><span class="dtl-val">${esc(rc.title || '未命名会话')}</span></div>
          ${rc.workspace ? `<div class="dtl-row"><span class="dtl-k">所属项目</span><span class="dtl-val mono">${esc(rc.workspace)}</span></div>` : ''}
          <div class="dtl-row"><span class="dtl-k">调用模型</span><span class="dtl-val">${esc(rc.modelName || '--')}</span></div>
          <div class="dtl-row"><span class="dtl-k">输入量</span><span class="dtl-val mono">${fmtTokens(rc.inputTokens)}（${(rc.inputTokens || 0).toLocaleString()}）</span></div>
          <div class="dtl-row"><span class="dtl-k">缓存命中</span><span class="dtl-val mono">${fmtTokens(rc.cacheTokens)}（${(rc.cacheTokens || 0).toLocaleString()}）</span></div>
          <div class="dtl-row"><span class="dtl-k">输出量</span><span class="dtl-val mono">${fmtTokens(rc.outputTokens)}（思 ${fmtTokens(rc.thinkingTokens)} / 答 ${fmtTokens(rc.responseTokens)}）</span></div>
          <div class="dtl-row"><span class="dtl-k">生成速度 · TTFT</span><span class="dtl-val mono">${rc.tps > 0 ? `${rc.tps.toFixed(1)} tok/s` : '--'} · 首字 ${fmtMsShort(rc.ttftMs)} · 流式 ${fmtMsShort(rc.streamMs)}</span></div>
          <div class="dtl-row"><span class="dtl-k">Prefill · 总吞吐</span><span class="dtl-val mono">${rc.prefillTps > 0 ? `${fmtTokens(rc.prefillTps)}/s` : '--'} · 总计 ${fmtTokens(tot)}</span></div>
          <div class="dtl-row"><span class="dtl-k">等效费用</span><span class="dtl-val mono" style="color:var(--green)">${fmtMoney(rc.usd)}</span></div>
        </div>
        ${rc.cascadeId ? `
          <div class="dtl-codebox">
            <div class="dtl-codebox-head">
              <span>会话标识</span>
              <button type="button" class="text" data-copy-text="${esc(rc.cascadeId)}" data-copy-label="会话标识">复制</button>
            </div>
            <code>${esc(rc.cascadeId)}</code>
          </div>` : ''}
      `,
    });
  }

  async function showContextDetailModal(entry) {
    if (!entry || !entry.context) return;
    const c = entry.context;
    const pct = Math.max(0, Math.min(100, c.usagePct || 0));
    const maxTok = Math.max(1, c.maxContextTokens || 1);
    const groups = c.tokenBreakdown || [];
    const gridHtml = render100DotGridHTML(groups, maxTok);
    const barsHtml = groups.length ? `
      <div class="dtl-section-title">上下文构成明细</div>
      <div class="dtl-bars">
        ${groups.map((g) => {
          const gPct = Math.min(100, ((g.numTokens || 0) / maxTok) * 100);
          const chTip = (g.children || []).slice(0, 8).map((ch) => `${localizeContextGroup(ch.name)}: ${fmtTokens(ch.numTokens)}`).join(' · ');
          return `
            <div${chTip ? ` data-tip="${esc(chTip)}"` : ''}>
              <div class="quota-labels">
                <span class="quota-name" style="color:var(--fg);font-weight:500">${esc(localizeContextGroup(g.name))}</span>
                <span class="quota-n">${fmtTokens(g.numTokens)}（${gPct.toFixed(1)}%）</span>
              </div>
              <div class="quota-track"><i style="width:${Math.max(1, gPct)}%"></i></div>
            </div>`;
        }).join('')}
      </div>` : '';

    openDetailModal({
      title: '上下文 /context 与遥测详情',
      sub: `${entry.account || entry.instanceId} · 占用 ${pct.toFixed(1)}%`,
      tone: pct >= 80 ? 'warn' : 'accent',
      bodyHtml: `
        <div class="dtl-grid">
          <div class="dtl-row"><span class="dtl-k">会话标题</span><span class="dtl-val">${esc(c.title || '当前活跃会话')}</span></div>
          <div class="dtl-row"><span class="dtl-k">当前模型</span><span class="dtl-val">${esc(c.model || '默认模型')}</span></div>
          <div class="dtl-row"><span class="dtl-k">容量水位</span><span class="dtl-val mono">${fmtTokens(c.estimatedTokensUsed)} / ${fmtTokens(c.maxContextTokens)}（${pct.toFixed(1)}%）</span></div>
          <div class="dtl-row"><span class="dtl-k">对话步数</span><span class="dtl-val">${c.stepCount || 0} 步</span></div>
          ${c.workspace ? `<div class="dtl-row"><span class="dtl-k">工作区目录</span><span class="dtl-val mono">${esc(c.workspace)}</span></div>` : ''}
        </div>
        ${gridHtml}
        ${barsHtml}
        <div id="dtl-turns-slot"><div class="dtl-loading">加载中…</div></div>
        ${c.cascadeId ? `
          <div class="dtl-codebox">
            <div class="dtl-codebox-head">
              <span>会话标识</span>
              <button type="button" class="text" data-copy-text="${esc(c.cascadeId)}" data-copy-label="会话标识">复制</button>
            </div>
            <code>${esc(c.cascadeId)}</code>
          </div>` : ''}
      `,
    });

    if (c.cascadeId) {
      try {
        const res = await api('/api/conversation?' + new URLSearchParams({ cascadeId: c.cascadeId, instance: entry.instanceId || '' }).toString());
        const slot = $('dtl-turns-slot');
        if (slot && res?.ok) {
          slot.innerHTML = renderTurnCurveAndListHTML(res.detail, res.context?.maxContextTokens || maxTok) || '<div class="dtl-loading">暂无多轮记录</div>';
        }
      } catch {
        const slot = $('dtl-turns-slot');
        if (slot) slot.innerHTML = '';
      }
    }
  }

  async function showSessionHitDetailModal(h) {
    if (!h) return;
    openDetailModal({
      title: '历史会话详情',
      sub: h.account || h.instanceId || '',
      tone: 'accent',
      bodyHtml: `
        <div class="dtl-grid">
          <div class="dtl-row"><span class="dtl-k">会话标题</span><span class="dtl-val">${esc(h.title || '未命名会话')}</span></div>
          <div class="dtl-row"><span class="dtl-k">所属账号</span><span class="dtl-val">${esc(h.account || h.instanceId || '--')}</span></div>
          <div class="dtl-row"><span class="dtl-k">对话步数</span><span class="dtl-val">${h.stepCount || 0} 步对话</span></div>
          ${h.modifiedAt ? `<div class="dtl-row"><span class="dtl-k">最后活跃</span><span class="dtl-val mono">${esc(h.modifiedAt)}</span></div>` : ''}
          ${h.workspace ? `<div class="dtl-row"><span class="dtl-k">工作区路径</span><span class="dtl-val mono">${esc(h.workspace)}</span></div>` : ''}
        </div>
        ${h.snippet ? `
          <div class="dtl-codebox">
            <div class="dtl-codebox-head"><span>匹配内容摘要</span></div>
            <code>${esc(h.snippet)}</code>
          </div>` : ''}
        <div id="dtl-hit-turns-slot"><div class="dtl-loading">加载中…</div></div>
        ${h.cascadeId ? `
          <div class="dtl-codebox">
            <div class="dtl-codebox-head">
              <span>会话标识</span>
              <button type="button" class="text" data-copy-text="${esc(h.cascadeId)}" data-copy-label="会话标识">复制</button>
            </div>
            <code>${esc(h.cascadeId)}</code>
          </div>` : ''}
      `,
    });

    if (h.cascadeId) {
      try {
        const res = await api('/api/conversation?' + new URLSearchParams({ cascadeId: h.cascadeId, instance: h.instanceId || '' }).toString());
        const slot = $('dtl-hit-turns-slot');
        if (slot && res?.ok) {
          const c = res.context;
          const grid = c ? render100DotGridHTML(c.tokenBreakdown, c.maxContextTokens) : '';
          const turnHtml = renderTurnCurveAndListHTML(res.detail, c?.maxContextTokens || 256000);
          slot.innerHTML = grid + turnHtml;
        }
      } catch {
        const slot = $('dtl-hit-turns-slot');
        if (slot) slot.innerHTML = '';
      }
    }
  }


  // ---- ⌘K 快速跳转 ----
  let qfItems = [];
  let qfFocusIdx = 0;

  function buildQuickFindItems(rawQuery) {
    const q = String(rawQuery || '').trim().toLowerCase();
    const matchItem = (it) => {
      if (!q) return true;
      const hay = [it.label, it.meta, it.id, it.kw].filter(Boolean).join(' ').toLowerCase();
      return hay.includes(q);
    };
    const groups = [];
    const views = [
      { id: 'overview', label: '总览', meta: '视图 · 1', kw: 'overview dashboard home quota accounts', run: () => switchView('overview') },
      { id: 'telemetry', label: '账单', meta: '视图 · 2', kw: 'billing telemetry spend cost tokens usage', run: () => switchView('telemetry') },
      { id: 'sessions', label: '会话', meta: '视图 · 3', kw: 'sessions conversations history search context', run: () => switchView('sessions') },
      { id: 'dock', label: '子代理', meta: '视图 · 4', kw: 'subagents dock gemini background tasks', run: () => switchView('dock') },
      { id: 'doctor', label: '体检', meta: '视图 · 5', kw: 'doctor health check fix cdp diagnostics', run: () => switchView('doctor') },
      { id: 'storage', label: '缓存', meta: '视图 · 6', kw: 'storage cache disk clean brain', run: () => switchView('storage') },
      { id: 'settings', label: '设置', meta: '视图 · 7', kw: 'settings config preferences theme language', run: () => switchView('settings') },
    ].filter(matchItem);
    if (views.length) groups.push({ title: '页面', items: views });

    const instActions = (state.overview?.instances || []).map((inst) => {
      const acct = (state.overview?.accounts || []).find((a) => (a.instances || []).some((s) => s.id === inst.id));
      const activeB = (acct?.buckets || []).filter((b) => !b.disabled);
      const minPct = activeB.length ? Math.round(Math.min(...activeB.map((b) => Number(b.remainingPct || 0)))) : null;
      const pctHint = minPct !== null ? ` · ${minPct}%` : '';
      const disp = inst.label || inst.id;
      const email = inst.account || acct?.displayName || '';
      if (inst.running) {
        return {
          label: `聚焦 ${disp}`,
          meta: `在线${pctHint}`,
          kw: `focus window switch ${inst.id} ${disp} ${email}`,
          run: () => api(`/api/instances/${encodeURIComponent(inst.id)}/focus`, { method: 'POST', body: '{}' })
            .then(() => showStatus(`已聚焦 ${disp}`, 'ok'))
            .catch((err) => showStatus('聚焦失败：' + humanizeError(err), 'err')),
        };
      }
      return {
        label: `启动 ${disp}`,
        meta: `离线${pctHint}`,
        kw: `launch start open profile ${inst.id} ${disp} ${email}`,
        run: () => api(`/api/instances/${encodeURIComponent(inst.id)}/launch`, { method: 'POST', body: '{}' })
          .then(() => { showStatus(`已启动 ${disp}`, 'ok'); scheduleDeferredOverview(1200); })
          .catch((err) => showStatus('启动失败：' + humanizeError(err), 'err')),
      };
    }).filter(matchItem);
    if (instActions.length) groups.push({ title: '实例窗口', items: instActions });

    const accts = (state.overview?.accounts || [])
      .map((a) => ({
        label: a.displayName || a.email || a.key,
        meta: (a.onlineCount || 0) > 0 ? '在线 · 账单' : '离线 · 账单',
        kw: `account billing ${a.displayName || ''} ${a.email || ''} ${a.key || ''}`,
        run: () => {
          state.telInst = a.key;
          syncFieldLabel('tel-inst-filter');
          switchView('telemetry');
        },
      }))
      .filter(matchItem);
    if (accts.length) groups.push({ title: '账号', items: accts });

    const actions = [
      { label: '复制最新会话交接简报', meta: '交接', kw: 'handoff export copy session markdown redact', run: () => copyLatestHandoff(null) },
      { label: '派发后台任务', meta: '子代理', kw: 'dispatch subagent dock background task', run: () => { switchView('dock'); openDockDispatchModal(); } },
      { label: '新建实例', meta: '操作', kw: 'new create profile instance sandbox', run: () => openCreateModal() },
      { label: '同步窗口浮窗', meta: '操作', kw: 'sync hud cdp overlay window', run: () => $('btn-cdp-now')?.click() },
      { label: '刷新数据', meta: '操作 · R', kw: 'refresh reload sync overview', run: () => loadOverview(true) },
      { label: '切换深浅外观', meta: '外观', kw: 'theme dark light appearance mode toggle', run: () => $('btn-theme')?.click() },
      { label: '切换中 / EN 语言', meta: '语言', kw: 'language chinese english zh en i18n toggle', run: () => $('btn-lang')?.click() },
    ].filter(matchItem);
    if (actions.length) groups.push({ title: '操作', items: actions });

    return groups;
  }

  function renderQuickFindList() {
    const host = $('qf-list');
    if (!host) return;
    const groups = buildQuickFindItems($('qf-input')?.value || '');
    qfItems = [];
    if (!groups.length) {
      host.innerHTML = '<div class="qf-empty">无匹配项</div>';
      qfFocusIdx = -1;
      return;
    }
    let idx = 0;
    host.innerHTML = groups.map((g) => {
      const rows = g.items.map((item) => {
        const curIdx = idx++;
        qfItems.push(item);
        return `
          <button type="button" class="qf-item${curIdx === qfFocusIdx ? ' focus' : ''}" data-qf-idx="${curIdx}">
            <span class="qf-item-main"><span>${esc(item.label)}</span></span>
            <span class="qf-item-meta">${esc(item.meta)}</span>
          </button>`;
      }).join('');
      return `<div><div class="qf-group-title">${esc(g.title)}</div>${rows}</div>`;
    }).join('');
    if (qfFocusIdx < 0 || qfFocusIdx >= qfItems.length) qfFocusIdx = 0;
    updateQuickFindFocus();
  }

  function updateQuickFindFocus() {
    const host = $('qf-list');
    if (!host) return;
    host.querySelectorAll('.qf-item').forEach((el, i) => {
      const on = i === qfFocusIdx;
      el.classList.toggle('focus', on);
      if (on) el.scrollIntoView({ block: 'nearest' });
    });
  }

  function openQuickFind() {
    const modal = $('quick-find-modal');
    if (!modal) return;
    const input = $('qf-input');
    if (input) input.value = '';
    qfFocusIdx = 0;
    renderQuickFindList();
    openModal(modal, input);
  }

  // ---- 新建隔离实例弹窗打开 / 关闭 ----
  function openCreateModal() {
    $('cp-error').hidden = true;
    syncAllSelectLabels();
    openModal($('create-modal'), $('cp-name'));
  }
  function closeCreateModal() {
    closeModal($('create-modal'));
    $('cp-error').hidden = true;
  }
  // Desktop companion tray menu contract (race-free quick create)
  window.__agymateOpenCreateModal = openCreateModal;

  // ---- 全局交互事件绑定 ----
  function wireEvents() {
    document.querySelectorAll('#sidebar .opt[data-view], #mobile-nav .mnav-btn').forEach((btn) => {
      btn.addEventListener('click', () => switchView(btn.dataset.view));
    });

    // 侧栏折叠（持久化）
    const shell = $('app-shell');
    if (shell && safeStorageGet('agymate-sidebar-collapsed') === '1') {
      shell.classList.add('sidebar-collapsed');
    }
    $('btn-sidebar-toggle')?.addEventListener('click', () => {
      if (!shell) return;
      const collapsed = shell.classList.toggle('sidebar-collapsed');
      safeStorageSet('agymate-sidebar-collapsed', collapsed ? '1' : '0');
    });


    // ⌘K 快速跳转事件
    $('btn-quick-find')?.addEventListener('click', openQuickFind);
    $('qf-close-btn')?.addEventListener('click', () => closeModal($('quick-find-modal')));
    $('qf-input')?.addEventListener('input', () => {
      qfFocusIdx = 0;
      renderQuickFindList();
    });
    $('qf-list')?.addEventListener('click', (e) => {
      const btn = e.target.closest('.qf-item[data-qf-idx]');
      if (!btn) return;
      const picked = qfItems[Number(btn.dataset.qfIdx)];
      closeModal($('quick-find-modal'), true);
      if (picked && typeof picked.run === 'function') picked.run();
    });
    $('qf-list')?.addEventListener('mouseover', (e) => {
      const btn = e.target.closest('.qf-item[data-qf-idx]');
      if (!btn) return;
      qfFocusIdx = Number(btn.dataset.qfIdx);
      updateQuickFindFocus();
    });

    document.querySelectorAll('#cur-seg .opt[data-currency]').forEach((btn) => {
      btn.addEventListener('click', () => {
        const nextCur = btn.dataset.currency;
        state.currency = nextCur;
        state.cfgPriceCur = nextCur;
        state.curOverridden = true;
        syncCurrencyButtons();
        syncFieldLabel('cfg-price-cur');
        renderOverview();
        renderTelemetry();
        api('/api/config', {
          method: 'PUT',
          body: JSON.stringify({ pricing: { currency: nextCur } }),
        }).catch(() => {});
      });
    });

    $('btn-refresh').addEventListener('click', () => {
      loadOverview(true);
      if (state.view === 'dock') loadDock(true);
    });
    $('btn-cdp-now').addEventListener('click', async () => {
      const btn = $('btn-cdp-now');
      btn.disabled = true;
      try {
        const res = await syncCDPNow();
        const syncedCount = (res.targets || []).length;
        const missingCount = (state.overview?.instances || []).filter((inst) => inst.running && !inst.cdpPort).length;
        const msg = missingCount > 0
          ? `浮窗已同步（${syncedCount} 个窗口，另有 ${missingCount} 个运行中实例未开 CDP）`
          : `浮窗已同步（${syncedCount} 个窗口）`;
        showStatus(msg, missingCount > 0 && syncedCount === 0 ? 'warn' : 'ok');
        loadOverview(false);
      } catch (e) {
        showStatus('同步浮窗失败：' + humanizeError(e), 'err');
      } finally {
        btn.disabled = false;
      }
    });

    // 模态框关闭与确认绑定
    $('btn-open-create-top')?.addEventListener('click', openCreateModal);
    $('btn-open-create')?.addEventListener('click', openCreateModal);
    $('cp-close-btn').addEventListener('click', closeCreateModal);
    $('cp-cancel-btn').addEventListener('click', closeCreateModal);

    $('cfm-close-btn').addEventListener('click', () => closeModal($('confirm-modal')));
    $('cfm-cancel-btn').addEventListener('click', () => closeModal($('confirm-modal')));
    $('cfm-ok-btn').addEventListener('click', () => {
      runActiveConfirm();
    });

    $('dtl-close-btn').addEventListener('click', () => closeModal($('detail-modal')));

    // 点击遮罩关闭模态框（统一覆盖全部 7 个模态框，并防提交中误关）
    ['create-modal', 'confirm-modal', 'detail-modal', 'quick-find-modal', 'recap-modal', 'dock-dispatch-modal', 'dock-prepare-modal'].forEach((mid) => {
      const mEl = $(mid);
      if (!mEl) return;
      mEl.addEventListener('click', (e) => {
        if (e.target === mEl && !isModalBusy()) closeModal(mEl);
      });
    });

    // 滚动或调整窗口大小时自动收起悬浮下拉菜单与提示，避免位置脱节
    $('view-scroll').addEventListener('scroll', () => {
      if (!$('pop-host').hidden) closePop();
      hideTip(true);
    }, { passive: true });
    window.addEventListener('resize', () => {
      if (!$('pop-host').hidden) closePop();
      hideTip(true);
      syncAllSegs(true);
    });

    // 全局悬停 / 键盘焦点提示委托
    document.addEventListener('mouseover', (e) => {
      const target = e.target.closest?.('[data-tip]');
      if (target && target.dataset.tip && !(target.tagName === 'SUMMARY' && target.parentElement?.open)) {
        if (target !== getActiveTipTarget()) showTip(target);
      } else if (getActiveTipTarget()) {
        hideTip(false);
      }
    });
    document.addEventListener('mouseout', (e) => {
      if (!getActiveTipTarget()) return;
      const next = e.relatedTarget?.closest?.('[data-tip]');
      if (!next) hideTip(false);
    });
    document.addEventListener('focusin', (e) => {
      const help = e.target.closest?.('button.help-dot[data-tip]');
      if (help) showTip(help, true);
    });
    document.addEventListener('focusout', (e) => {
      if (e.target.closest?.('button.help-dot[data-tip]')) hideTip(true);
    });

    // 全局点击事件委托
    document.body.addEventListener('click', async (e) => {
      const helpBtn = e.target.closest('button.help-dot[data-tip]');
      if (helpBtn) {
        e.preventDefault();
        e.stopPropagation();
        if (getActiveTipTarget() === helpBtn && !$('tip-host').hidden) {
          hideTip(true);
        } else {
          showTip(helpBtn, true);
        }
        return;
      }

      if (getActiveTipTarget() && !e.target.closest('[data-tip]')) {
        hideTip(true);
      }

      const copyBtn = e.target.closest('button[data-copy-text]');
      if (copyBtn) {
        e.stopPropagation();
        const ok = await copyText(copyBtn.dataset.copyText, copyBtn.dataset.copyLabel || '内容');
        if (ok) {
          if (!copyBtn.dataset.origLabel) {
            copyBtn.dataset.origLabel = copyBtn.textContent;
          }
          clearTimeout(copyBtn._copyTimer);
          copyBtn.textContent = '已复制';
          copyBtn._copyTimer = setTimeout(() => {
            if (copyBtn.isConnected && copyBtn.dataset.origLabel) {
              copyBtn.textContent = copyBtn.dataset.origLabel;
            }
          }, 1600);
        }
        return;
      }

      if (e.target.closest('button[data-open-create]')) {
        openCreateModal();
        return;
      }

      const sw = e.target.closest('button[role="switch"]');
      if (sw) {
        const next = sw.getAttribute('aria-checked') !== 'true';
        sw.setAttribute('aria-checked', next ? 'true' : 'false');
        return;
      }

      const fieldBtn = e.target.closest('button.field[data-select]');
      if (fieldBtn) {
        e.stopPropagation();
        openPop(fieldBtn);
        return;
      }

      if (!e.target.closest('#pop-host')) {
        closePop();
      }

      // 详情点击委托（账单调用行、上下文卡片、会话命中行、CDP 目标行）
      const callRow = e.target.closest('tr[data-call-idx]');
      if (callRow && !e.target.closest('button')) {
        const rc = state.telemetry?.report?.recentCalls?.[Number(callRow.dataset.callIdx)];
        showCallDetailModal(rc);
        return;
      }

      const ctxCard = e.target.closest('[data-ctx-idx]');
      if (ctxCard && !e.target.closest('button')) {
        const entry = state.sessions?.contexts?.[Number(ctxCard.dataset.ctxIdx)];
        showContextDetailModal(entry);
        return;
      }

      const hitCheck = e.target.closest('input[data-hit-check]');
      if (hitCheck) {
        const h = state.sessions?.hits?.[Number(hitCheck.dataset.hitCheck)];
        if (h) {
          const key = sessionHitKey(h);
          if (hitCheck.checked) state.sessionSelected.add(key);
          else state.sessionSelected.delete(key);
          renderSessions();
        }
        return;
      }

      const selectAll = e.target.closest('#session-select-all');
      if (selectAll) {
        const hits = state.sessions?.hits || [];
        for (const h of hits) {
          const key = sessionHitKey(h);
          if (selectAll.checked) state.sessionSelected.add(key);
          else state.sessionSelected.delete(key);
        }
        renderSessions();
        return;
      }

      const handoffBtn = e.target.closest('button[data-hit-handoff]');
      if (handoffBtn) {
        const h = state.sessions?.hits?.[Number(handoffBtn.dataset.hitHandoff)];
        if (h) await copySessionHandoff(h);
        return;
      }

      const hitRow = e.target.closest('[data-hit-idx]');
      if (hitRow && !e.target.closest('button, input')) {
        const h = state.sessions?.hits?.[Number(hitRow.dataset.hitIdx)];
        showSessionHitDetailModal(h);
        return;
      }

      const cdpTrigger = e.target.closest('[data-cdp-idx]');
      if (cdpTrigger) {
        const t = state.overview?.cdpTargets?.[Number(cdpTrigger.dataset.cdpIdx)];
        showCDPTargetDetailModal(t);
        return;
      }

      // 推荐切换条快捷操作（复制交接简报）
      const recBtn = e.target.closest('button[data-rec-act]');
      if (recBtn) {
        if (recBtn.dataset.recAct === 'handoff') {
          await copyLatestHandoff(recBtn);
        }
        return;
      }

      // 客户端自动更新后的实例收敛操作
      const vBtn = e.target.closest('button[data-version-act]');
      if (vBtn) {
        const vact = vBtn.dataset.versionAct;
        const vu = state.overview?.versionUpdate || {};
        if (vact === 'ack') {
          try {
            await api('/api/instances/version-ack', { method: 'POST', body: '{}' });
            showStatus('已关闭更新提示', 'ok');
            await loadOverview(false);
          } catch (err) {
            showStatus('操作失败：' + humanizeError(err), 'err');
          }
          return;
        }
        if (vact === 'resume') {
          const resumeCount = Array.isArray(vu.resumeCandidates) ? vu.resumeCandidates.length : 0;
          openConfirmModal({
            title: '恢复更新前窗口',
            sub: `${resumeCount} 个实例将在更新后重新打开`,
            desc: '自动更新会关闭所有隔离窗口。恢复会按间隔依次启动这些窗口，不会影响主客户端与登录态。',
            tone: 'accent',
            danger: false,
            okLabel: '恢复窗口',
            busyLabel: '恢复中…',
            meta: [
              { k: '待恢复', v: `${resumeCount} 个实例` },
              { k: '客户端版本', v: state.overview?.appVersion || '未知' },
            ],
            onConfirm: async () => {
              const res = await api('/api/instances/resume', { method: 'POST', body: '{}' });
              const started = res?.started || [];
              const errs = res?.errors || [];
              showStatus(`已恢复 ${started.length} 个窗口${errs.length ? `，${errs.length} 个失败` : ''}`, errs.length ? 'err' : 'ok', 6000);
              scheduleDeferredOverview(1800);
              scheduleDeferredOverview(5000);
            },
          });
          return;
        }
        if (vact === 'sync' || vact === 'sync-restart') {
          const restart = vact === 'sync-restart';
          const run = async () => {
            vBtn.disabled = true;
            try {
              const res = await api('/api/instances/sync', {
                method: 'POST',
                body: JSON.stringify({ restart }),
              });
              const rep = res?.report || {};
              const failed = (rep.errors || []).length;
              showStatus(
                `实例同步完成：已同步 ${rep.synced || 0} 个${rep.restarted ? `，重启 ${rep.restarted} 个` : ''}${failed ? `，失败 ${failed} 个` : ''}`,
                failed ? 'err' : 'ok',
                6000,
              );
              scheduleDeferredOverview(1200);
              if (restart) scheduleDeferredOverview(5000);
            } catch (err) {
              showStatus('同步失败：' + humanizeError(err), 'err');
            } finally {
              vBtn.disabled = false;
            }
          };
          if (restart) {
            openConfirmModal({
              title: '同步并重启运行中窗口',
              sub: '按当前客户端版本收敛所有隔离实例',
              desc: '已停止实例会清理旧版本缓存并记录新版本；运行中窗口会依次优雅重启以加载新版本。不会影响主客户端与登录态。',
              tone: 'warn',
              danger: false,
              okLabel: '同步并重启',
              busyLabel: '处理中…',
              meta: [
                { k: '客户端版本', v: state.overview?.appVersion || '未知' },
                { k: '待重启', v: `${(state.overview?.pendingRestart || []).length} 个窗口` },
              ],
              onConfirm: run,
            });
            return;
          }
          await run();
          return;
        }
      }

      // 客户端实例生命周期操作
      const btn = e.target.closest('button[data-act]');
      if (!btn) return;
      const act = btn.dataset.act;
      const id = btn.dataset.id;
      const card = btn.closest('.subscription-card');
      const instObj = (state.overview?.instances || []).find((it) => it.id === id);
      const instLabel = instObj?.label ? `${instObj.label} (${id})` : id;

      if (act === 'stop') {
        const hasBusy = instObj && (instObj.liveState === 'running' || instObj.liveState === 'waiting_approval');
        openConfirmModal({
          title: '停止实例',
          sub: instLabel,
          desc: hasBusy ? '当前仍有活跃任务，停止将直接关闭窗口。' : '关闭该隔离窗口，可随时重启。',
          tone: hasBusy ? 'danger' : 'warn',
          danger: true,
          okLabel: '停止',
          busyLabel: '停止中…',
          meta: [
            { k: '实例', v: instLabel },
            { k: '状态', v: hasBusy ? '任务运行中' : '空闲', cls: hasBusy ? 'danger' : '' },
          ],
          onConfirm: async () => {
            await api(`/api/instances/${encodeURIComponent(id)}/stop`, { method: 'POST', body: '{}' });
            showStatus(`已停止 ${id}`, 'ok');
            flashEl(card);
            scheduleDeferredOverview(600);
          },
        });
        return;
      }

      if (act === 'relaunch-cdp') {
        const hasBusy = instObj && (instObj.liveState === 'running' || instObj.liveState === 'waiting_approval');
        openConfirmModal({
          title: '重启并开启浮窗',
          sub: instLabel,
          desc: hasBusy
            ? '当前仍有活跃任务，优雅重启会先关闭该窗口再重新打开（不会影响其他实例窗口与登录态）。'
            : '将优雅退出并重新打开该窗口以启用窗口悬浮窗，不会影响其他实例窗口与登录态。',
          tone: hasBusy ? 'danger' : 'warn',
          danger: hasBusy,
          okLabel: '重启开启浮窗',
          busyLabel: '重启中…',
          meta: [
            { k: '实例', v: instLabel },
            { k: '状态', v: hasBusy ? '任务运行中' : '空闲', cls: hasBusy ? 'danger' : '' },
          ],
          onConfirm: async () => {
            await api(`/api/instances/${encodeURIComponent(id)}/launch`, {
              method: 'POST',
              body: JSON.stringify({ restartForCdp: true }),
            });
            showStatus(`正在重启并开启浮窗：${id}`, 'ok');
            flashEl(card);
            scheduleDeferredOverview(1600);
            scheduleDeferredOverview(4200);
          },
        });
        return;
      }

      if (act === 'restart-update') {
        const hasBusy = instObj && (instObj.liveState === 'running' || instObj.liveState === 'waiting_approval');
        openConfirmModal({
          title: '重启并加载新版本',
          sub: instLabel,
          desc: hasBusy
            ? '当前仍有活跃任务。优雅重启会先关闭该窗口再重新打开以加载新版本（不会影响其他实例窗口与登录态）。'
            : '将优雅重启该窗口以加载新版本，并在重启前清理旧版本缓存。',
          tone: hasBusy ? 'danger' : 'warn',
          danger: hasBusy,
          okLabel: '重启更新',
          busyLabel: '重启中…',
          meta: [
            { k: '实例', v: instLabel },
            { k: '客户端版本', v: instObj?.appVersion || '未知' },
            { k: '当前内核', v: instObj?.runtimeVersion || instObj?.recordedAppVersion || '旧版' },
          ],
          onConfirm: async () => {
            await api(`/api/instances/${encodeURIComponent(id)}/restart`, { method: 'POST', body: '{}' });
            showStatus(`正在重启并加载新版本：${id}`, 'ok');
            flashEl(card);
            scheduleDeferredOverview(1600);
            scheduleDeferredOverview(4500);
          },
        });
        return;
      }

      if (act === 'delete') {
        openConfirmModal({
          title: '删除实例',
          sub: instLabel,
          desc: '将移除该隔离实例的配置与目录，此操作不可撤销。',
          tone: 'danger',
          danger: true,
          okLabel: '删除',
          busyLabel: '删除中…',
          meta: [
            { k: '标识', v: id },
            ...(instObj?.account ? [{ k: '账号', v: instObj.account }] : []),
          ],
          onConfirm: async () => {
            await api(`/api/instances/${encodeURIComponent(id)}/delete`, { method: 'POST', body: '{}' });
            showStatus(`已删除 ${id}`, 'ok');
            scheduleDeferredOverview(300);
          },
        });
        return;
      }

      btn.disabled = true;
      try {
        if (act === 'focus') {
          await api(`/api/instances/${encodeURIComponent(id)}/focus`, { method: 'POST', body: '{}' });
          showStatus(`已将窗口置于前台：${id}`, 'ok');
        } else if (act === 'launch') {
          const res = await api(`/api/instances/${encodeURIComponent(id)}/launch`, { method: 'POST', body: '{}' });
          if (res?.oauthHint) {
            showStatus(res.oauthHint, 'ok', 6000);
          } else {
            showStatus(`正在启动实例：${id}`, 'ok');
          }
          flashEl(card);
          scheduleDeferredOverview(1200);
        } else if (act === 'heal') {
          await api(`/api/instances/${encodeURIComponent(id)}/heal`, { method: 'POST', body: '{}' });
          showStatus(`实例 ${id} 自愈修复完成`, 'ok');
          flashEl(card);
          scheduleDeferredOverview(400);
        }
      } catch (err) {
        showStatus('操作失败：' + humanizeError(err), 'err');
      } finally {
        btn.disabled = false;
      }
    });

    // 全局键盘导航：⌘K 快速跳转、下拉菜单方向键、Escape 关闭、模态框焦点陷阱
    document.addEventListener('keydown', (e) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        const qfModal = $('quick-find-modal');
        if (qfModal && !qfModal.hidden) {
          closeModal(qfModal);
        } else if (modalStack.length === 0) {
          openQuickFind();
        }
        return;
      }

      const qfModal = $('quick-find-modal');
      if (qfModal && !qfModal.hidden) {
        if (e.key === 'ArrowDown' && qfItems.length > 0) {
          e.preventDefault();
          qfFocusIdx = (qfFocusIdx + 1) % qfItems.length;
          updateQuickFindFocus();
          return;
        }
        if (e.key === 'ArrowUp' && qfItems.length > 0) {
          e.preventDefault();
          qfFocusIdx = (qfFocusIdx - 1 + qfItems.length) % qfItems.length;
          updateQuickFindFocus();
          return;
        }
        if (e.key === 'Enter' && !e.isComposing && e.keyCode !== 229 && qfFocusIdx >= 0 && qfFocusIdx < qfItems.length) {
          e.preventDefault();
          const picked = qfItems[qfFocusIdx];
          closeModal(qfModal, true);
          if (picked && typeof picked.run === 'function') picked.run();
          return;
        }
      }

      if (e.key === 'Escape' && $('tip-host') && !$('tip-host').hidden) {
        hideTip(true);
      }
      if (handlePopKeydown(e)) return;

      if (modalStack.length > 0) {
        const topModal = modalStack[modalStack.length - 1].el;
        if (e.key === 'Escape') {
          e.preventDefault();
          if (!isModalBusy()) closeModal(topModal);
          return;
        }
        if (e.key === 'Tab') {
          const focusables = getFocusableElements(topModal);
          if (focusables.length === 0) {
            e.preventDefault();
            return;
          }
          const first = focusables[0];
          const last = focusables[focusables.length - 1];
          if (e.shiftKey && document.activeElement === first) {
            e.preventDefault();
            last.focus();
          } else if (!e.shiftKey && document.activeElement === last) {
            e.preventDefault();
            first.focus();
          }
        }
        return;
      }

      // 安全单键快捷操作（仅在无弹窗、无输入焦点、无 IME 组字、无修饰键时生效）
      if (e.metaKey || e.ctrlKey || e.altKey || e.isComposing || e.keyCode === 229) return;
      const activeTag = (document.activeElement?.tagName || '').toUpperCase();
      if (activeTag === 'INPUT' || activeTag === 'TEXTAREA' || activeTag === 'SELECT' || document.activeElement?.isContentEditable) return;
      if (e.key === '/') {
        e.preventDefault();
        if (state.view === 'sessions' && $('session-search-input')) {
          $('session-search-input').focus();
        } else {
          openQuickFind();
        }
        return;
      }
      if (e.key === 'r' || e.key === 'R') {
        e.preventDefault();
        loadOverview(true);
        if (state.view === 'telemetry') loadTelemetry();
        else if (state.view === 'sessions') loadSessions();
        else if (state.view === 'doctor') loadDoctor();
        else if (state.view === 'storage') loadCache();
        return;
      }
      const viewShortcutOrder = ['overview', 'telemetry', 'sessions', 'dock', 'doctor', 'storage', 'settings'];
      if (e.key >= '1' && e.key <= '7') {
        const targetView = viewShortcutOrder[Number(e.key) - 1];
        if (targetView) {
          e.preventDefault();
          switchView(targetView);
        }
      }
    });

    // 账单区间切换与 CSV 导出
    $('telemetry-presets').addEventListener('click', (e) => {
      const b = e.target.closest('button[data-preset]');
      if (!b) return;
      state.preset = b.dataset.preset;
      document.querySelectorAll('#telemetry-presets .opt').forEach((t) => t.classList.toggle('on', t === b));
      syncSegThumb($('telemetry-presets'), false);
      loadTelemetry();
    });

    $('tel-source-filter')?.addEventListener('click', (e) => {
      const b = e.target.closest('button[data-source]');
      if (!b) return;
      state.telSource = b.dataset.source || 'all';
      document.querySelectorAll('#tel-source-filter .opt').forEach((t) => t.classList.toggle('on', t === b));
      syncSegThumb($('tel-source-filter'), false);
      loadTelemetry();
    });

    $('btn-export-csv').addEventListener('click', async () => {
      const btn = $('btn-export-csv');
      btn.disabled = true;
      try {
        const payload = {
          preset: state.preset,
          mode: state.mode,
          instance: state.telInst,
          workspace: state.telWs || 'all',
        };
        if (state.telSource && state.telSource !== 'all') {
          payload.source = state.telSource;
        }
        const res = await api('/api/telemetry/save-csv', {
          method: 'POST',
          body: JSON.stringify(payload),
        });
        showStatus(`账单已导出至 ${res.path}`, 'ok', 4200);
      } catch (e) {
        showStatus('导出账单失败：' + humanizeError(e), 'err');
      } finally {
        btn.disabled = false;
      }
    });

    // 项目账单点击下钻 / 跳转该项目会话
    $('tel-ws-list')?.addEventListener('click', (e) => {
      const sessBtn = e.target.closest('button[data-ws-sessions]');
      if (sessBtn) {
        e.stopPropagation();
        state.searchWs = sessBtn.dataset.wsSessions || 'all';
        syncFieldLabel('session-search-ws');
        switchView('sessions');
        return;
      }
      const row = e.target.closest('.row[data-ws-filter]');
      if (!row) return;
      const val = row.dataset.wsFilter || 'all';
      state.telWs = state.telWs === val ? 'all' : val;
      syncFieldLabel('tel-ws-filter');
      syncHashRoute();
      loadTelemetry();
    });
    $('tel-ws-head-acts')?.addEventListener('click', (e) => {
      if (!e.target.closest('[data-ws-clear]')) return;
      state.telWs = 'all';
      syncFieldLabel('tel-ws-filter');
      syncHashRoute();
      loadTelemetry();
    });

    // 会话详情法医轮次筛选 & Markdown/交接简报导出
    $('dtl-body')?.addEventListener('click', async (e) => {
      const pill = e.target.closest('button[data-turn-filter]');
      if (pill) {
        const bar = pill.closest('.turn-filter-bar');
        const mode = pill.dataset.turnFilter || 'all';
        bar?.querySelectorAll('.turn-pill').forEach((b) => b.classList.toggle('on', b === pill));
        const list = bar?.nextElementSibling;
        if (list && list.classList.contains('turn-acc-list')) {
          list.querySelectorAll('.turn-acc').forEach((item) => {
            if (mode === 'all') item.hidden = false;
            else if (mode === 'spike') item.hidden = item.dataset.tSpike !== '1';
            else if (mode === 'bust') item.hidden = item.dataset.tBust !== '1';
            else if (mode === 'compact') item.hidden = item.dataset.tCompact !== '1';
          });
        }
        return;
      }
      const expBtn = e.target.closest('button[data-exp-act]');
      if (expBtn) {
        const toolbar = expBtn.closest('.export-toolbar');
        expBtn.disabled = true;
        try {
          await triggerConversationExport(toolbar, expBtn.dataset.expAct);
        } finally {
          expBtn.disabled = false;
        }
      }
    });


    $('btn-share-recap')?.addEventListener('click', () => {
      state.recapTheme = document.documentElement.classList.contains('dark') ? 'dark' : 'light';
      document.querySelectorAll('#recap-theme-seg .opt').forEach((b) => b.classList.toggle('on', b.dataset.recapTheme === state.recapTheme));
      const chk = $('recap-redact-chk');
      if (chk) chk.checked = !!state.recapRedact;
      renderRecapPreview();
      openModal($('recap-modal'), $('recap-copy-png'));
      requestAnimationFrame(() => syncSegThumb($('recap-theme-seg'), true));
    });
    $('recap-close-btn')?.addEventListener('click', () => closeModal($('recap-modal')));
    $('recap-theme-seg')?.addEventListener('click', (e) => {
      const b = e.target.closest('.opt[data-recap-theme]');
      if (!b) return;
      state.recapTheme = b.dataset.recapTheme;
      document.querySelectorAll('#recap-theme-seg .opt').forEach((t) => t.classList.toggle('on', t === b));
      syncSegThumb($('recap-theme-seg'), false);
      renderRecapPreview();
    });
    $('recap-redact-chk')?.addEventListener('change', (e) => {
      state.recapRedact = !!e.target.checked;
      renderRecapPreview();
    });
    $('recap-dl-svg')?.addEventListener('click', () => {
      const svg = buildRecapSVG();
      const blob = new Blob([svg], { type: 'image/svg+xml;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `agymate-recap-${state.preset}.svg`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      showStatus('SVG 复盘卡片已下载', 'ok');
    });
    $('recap-dl-png')?.addEventListener('click', async () => {
      try {
        const blob = await svgToPngBlob(buildRecapSVG());
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = `agymate-recap-${state.preset}.png`;
        document.body.appendChild(a);
        a.click();
        a.remove();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
        showStatus('PNG 复盘卡片已下载', 'ok');
      } catch (e) {
        showStatus('生成 PNG 失败：' + humanizeError(e), 'err');
      }
    });
    $('recap-copy-png')?.addEventListener('click', async () => {
      try {
        const blob = await svgToPngBlob(buildRecapSVG());
        if (navigator.clipboard && typeof ClipboardItem !== 'undefined') {
          await navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })]);
          showStatus('复盘卡片已复制到剪贴板', 'ok');
        } else {
          const url = URL.createObjectURL(blob);
          const a = document.createElement('a');
          a.href = url;
          a.download = `agymate-recap-${state.preset}.png`;
          document.body.appendChild(a);
          a.click();
          a.remove();
          setTimeout(() => URL.revokeObjectURL(url), 1000);
          showStatus('当前浏览器不支持直接复制图片，已改为下载 PNG', 'ok');
        }
      } catch (e) {
        showStatus('复制图片失败：' + humanizeError(e), 'err');
      }
    });

    window.addEventListener('hashchange', () => {
      const parsed = parseHashRoute();
      if (!parsed) return;
      if (parsed.view === 'telemetry') {
        state.telWs = parsed.workspace || 'all';
        syncFieldLabel('tel-ws-filter');
      } else if (parsed.view === 'sessions') {
        state.searchWs = parsed.workspace || 'all';
        syncFieldLabel('session-search-ws');
      }
      switchView(parsed.view, { fromHash: true });
    });

    // 总览页单账号快捷复制交接简报
    $('btn-overview-handoff')?.addEventListener('click', (e) => {
      copyLatestHandoff(e.currentTarget);
    });

    // 会话检索提交（防中文 IME 组字误提交）
    let sessionSearchComposing = false;
    const sessionSearchInput = $('session-search-input');
    sessionSearchInput?.addEventListener('compositionstart', () => { sessionSearchComposing = true; });
    sessionSearchInput?.addEventListener('compositionend', () => { sessionSearchComposing = false; });
    sessionSearchInput?.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && (sessionSearchComposing || e.isComposing || e.keyCode === 229)) {
        e.preventDefault();
      }
    });
    $('session-search-form').addEventListener('submit', (e) => {
      e.preventDefault();
      if (sessionSearchComposing) return;
      loadSessions(true);
    });
    $('session-load-more')?.addEventListener('click', () => loadSessions(false));
    $('session-export-digest')?.addEventListener('click', () => exportSelectedSessions('digest'));
    $('session-export-handoff')?.addEventListener('click', () => exportSelectedSessions('handoff'));

    // 体检 / 缓存 / 设置 / 更新助手 / 子代理模块事件绑定
    const wireCtx = { api, switchView, loadOverview, renderOverview, openExternalLink, syncFieldLabel, syncAllSelectLabels };
    wireSettingsViewsEvents(wireCtx);
    wireDockEvents(wireCtx);

    // 新建隔离实例模态框提交（带防重复提交与内联中文错误反馈）
    $('create-profile-form').addEventListener('submit', async (e) => {
      e.preventDefault();
      if (isModalBusy()) return;
      const errBox = $('cp-error');
      const submitBtn = $('cp-submit-btn');
      const cancelBtn = $('cp-cancel-btn');
      const closeBtn = $('cp-close-btn');
      errBox.hidden = true;

      const nameVal = $('cp-name').value.trim();
      if (!/^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/.test(nameVal)) {
        errBox.textContent = '实例标识须以字母或数字开头，仅限字母、数字、点、下划线与连字符（最长 64 位）';
        errBox.hidden = false;
        $('cp-name').focus();
        return;
      }

      const body = {
        name: nameVal,
        description: $('cp-desc').value.trim(),
        linksPolicy: state.cpLinks,
        inheritFrom: state.cpInherit,
        inheritMcp: getSwitch('cp-mcp'),
        launch: getSwitch('cp-launch'),
      };

      setModalBusy(true);
      cancelBtn.disabled = true;
      closeBtn.disabled = true;
      setBtnBusy(submitBtn, true, '正在创建…');
      try {
        await api('/api/profiles/create', { method: 'POST', body: JSON.stringify(body) });
        setModalBusy(false);
        cancelBtn.disabled = false;
        closeBtn.disabled = false;
        setBtnBusy(submitBtn, false);
        closeCreateModal();
        $('create-profile-form').reset();
        setSwitch('cp-mcp', true);
        setSwitch('cp-launch', false);
        state.cpLinks = 'minimal';
        state.cpInherit = 'host';
        syncAllSelectLabels();
        showStatus(`隔离实例「${body.name}」已创建${body.launch ? '并正在启动' : ''}`, 'ok');
        loadOverview(true);
      } catch (err) {
        setModalBusy(false);
        cancelBtn.disabled = false;
        closeBtn.disabled = false;
        setBtnBusy(submitBtn, false);
        errBox.textContent = humanizeError(err);
        errBox.hidden = false;
      }
    });

    if (typeof ResizeObserver !== 'undefined') {
      const ro = new ResizeObserver(() => syncAllSegs(true));
      document.querySelectorAll('.segs').forEach((s) => ro.observe(s));
    }
  }

  function parseSSEKind(raw) {
    if (!raw) return 'overview';
    try {
      const parsed = JSON.parse(raw);
      return typeof parsed === 'string' ? parsed : 'overview';
    } catch {
      return String(raw).replace(/^"|"$/g, '').trim() || 'overview';
    }
  }

  function connectSSE() {
    const pill = $('sse-pill');
    const es = new EventSource('/api/events');
    es.addEventListener('connected', () => {
      pill.className = 'sse-dot-btn ok';
      syncSSEPillTooltip();
    });
    es.addEventListener('update', (ev) => {
      scheduleLiveRefresh(parseSSEKind(ev?.data));
    });
    es.onerror = () => {
      pill.className = 'sse-dot-btn err';
      syncSSEPillTooltip();
    };

    document.addEventListener('visibilitychange', () => {
      if (document.hidden) {
        clearDelayedOverviewTimers();
        if (sseRefreshTimer) {
          clearTimeout(sseRefreshTimer);
          sseRefreshTimer = null;
        }
        return;
      }
      flushPendingOnVisible(false);
    });
  }

  Object.assign(NS, {
    api,
    syncAllSelectLabels,
    switchView,
    renderOverview,
    loadOverview,
    openExternalLink,
  });

  initThemeAndBridge();
  syncAllSelectLabels();
  wireEvents();
  requestAnimationFrame(() => syncAllSegs(true));
  connectSSE();
  loadOverview(false);
  const applyRouteFromHash = () => {
    const route = parseHashRoute();
    if (!route) return false;
    if (route.view === 'telemetry' && route.workspace) {
      state.telWs = route.workspace;
      syncFieldLabel('tel-ws-filter');
    } else if (route.view === 'sessions' && route.workspace) {
      state.searchWs = route.workspace;
      syncFieldLabel('session-search-ws');
    }
    switchView(route.view, { fromHash: true });
    if (route.action === 'create') {
      openCreateModal();
      syncHashRoute();
    }
    return true;
  };
  window.addEventListener('hashchange', applyRouteFromHash);
  if (!applyRouteFromHash() && qs.get('mode') === 'sidecar' && qs.get('conversationId')) {
    switchView('sessions');
  }
})();
