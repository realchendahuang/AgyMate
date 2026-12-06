'use strict';

(function () {
  const qs = new URLSearchParams(location.search);

  const state = {
    view: 'overview',
    overview: null,
    telemetry: null,
    heatmap: null,
    sessions: null,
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
    searchInst: 'all',
    searchWs: 'all',
    cacheInst: 'all',
    recapTheme: 'light',
    recapRedact: true,
    knownWorkspaces: [],
    cdpPos: 'top-right',
    cfgPriceMode: 'std',
    cfgPriceCur: 'USD',
    cpLinks: 'minimal',
    cpInherit: 'host',
    defaultChartMeta: '',
    syncMeta: '',
  };

  function activeLocale() {
    const lang = window.AgyI18n?.getLang ? window.AgyI18n.getLang() : (document.documentElement.lang || 'zh');
    return String(lang).toLowerCase().startsWith('en') ? 'en-US' : 'zh-CN';
  }

  function isEnglishUI() {
    return activeLocale().startsWith('en');
  }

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
      get: () => state.cfgLang || 'auto',
      set: (v) => { state.cfgLang = v; },
      options: [
        { value: 'auto', label: '跟随系统' },
        { value: 'zh', label: '简体中文' },
        { value: 'en', label: 'English' },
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
  };

  const $ = (id) => document.getElementById(id);

  function esc(str) {
    return String(str ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function getLocalStorage() {
    try { return window.localStorage; } catch { return null; }
  }
  function safeStorageGet(key) {
    try { return getLocalStorage()?.getItem(key) ?? null; } catch { return null; }
  }
  function safeStorageSet(key, val) {
    try { getLocalStorage()?.setItem(key, val); } catch {}
  }
  function safeStorageRemove(key) {
    try { getLocalStorage()?.removeItem(key); } catch {}
  }

  function getSwitch(id) {
    const el = $(id);
    return el ? el.getAttribute('aria-checked') === 'true' : false;
  }
  function setSwitch(id, on) {
    const el = $(id);
    if (el) el.setAttribute('aria-checked', on ? 'true' : 'false');
  }

  function fmtTokens(n) {
    n = Number(n || 0);
    if (n >= 1e9) return (n / 1e9).toFixed(2) + 'B';
    if (n >= 1e6) return (n / 1e6).toFixed(2) + 'M';
    if (n >= 1e3) return (n / 1e3).toFixed(1) + 'k';
    return String(Math.round(n));
  }

  function fmtBytes(b) {
    b = Number(b || 0);
    if (b >= 1024 ** 3) return (b / 1024 ** 3).toFixed(2) + ' GB';
    if (b >= 1024 ** 2) return (b / 1024 ** 2).toFixed(1) + ' MB';
    if (b >= 1024) return (b / 1024).toFixed(0) + ' KB';
    return b + ' B';
  }

  function fmtMsShort(ms) {
    const n = Number(ms || 0);
    if (!Number.isFinite(n) || n <= 0) return '--';
    return n < 1000 ? `${Math.round(n)}ms` : `${(n / 1000).toFixed(2).replace(/\.?0+$/, '')}s`;
  }

  function fmtMoney(usd) {
    const val = Number(usd || 0);
    if (state.currency === 'CNY') {
      const cny = val * (state.usdToCny || 7.2);
      return '¥' + (cny >= 1000 ? cny.toLocaleString('en-US', { minimumFractionDigits: 1, maximumFractionDigits: 1 }) : cny.toFixed(2));
    }
    if (val >= 1000) {
      return '$' + val.toLocaleString('en-US', { minimumFractionDigits: 1, maximumFractionDigits: 1 });
    }
    return val >= 100 ? '$' + val.toFixed(1) : '$' + val.toFixed(2);
  }

  function fmtResetShort(unixSec) {
    if (!unixSec || unixSec <= 0) return '';
    const diff = unixSec - Math.floor(Date.now() / 1000);
    if (diff <= 0) return '重置';
    const mins = Math.floor(diff / 60);
    const hrs = Math.floor(mins / 60);
    const days = Math.floor(hrs / 24);
    if (days > 0) return `${days}d`;
    if (hrs > 0) return `${hrs}h`;
    return `${Math.max(1, mins)}m`;
  }

  function localizeQuotaGroupShort(groupRaw) {
    const g = String(groupRaw || '').trim();
    if (!g) return '';
    const low = g.toLowerCase();
    if (low.includes('gemini')) return 'Gemini';
    if (low.includes('claude') || low.includes('gpt') || low.includes('3p')) return 'Claude';
    return g.replace(/\s+models$/i, '').trim();
  }

  const RING_C = 2 * Math.PI * 23; // ~144.513
  function renderRingItem({ pct, label, sub = '', subWarn = false, tone = '', tipTitle = '', tip = '' }) {
    const p = Math.max(0, Math.min(100, Number(pct || 0)));
    const offset = (RING_C * (1 - p / 100)).toFixed(2);
    const arcCls = [tone, p <= 0.1 ? 'empty' : ''].filter(Boolean).join(' ');
    const pctCls = (tone === 'danger' || tone === 'warn') ? tone : '';
    return `
      <div class="ring-item"${tipTitle ? ` data-tip-title="${esc(tipTitle)}"` : ''}${tip ? ` data-tip="${esc(tip)}"` : ''}>
        <div class="ring-wrap">
          <svg class="ring-svg" viewBox="0 0 56 56" aria-hidden="true">
            <circle class="ring-track" cx="28" cy="28" r="23"></circle>
            <circle class="ring-arc ${arcCls}" cx="28" cy="28" r="23" stroke-dasharray="${RING_C.toFixed(2)}" stroke-dashoffset="${offset}"></circle>
          </svg>
          <span class="ring-pct ${pctCls}">${p.toFixed(0)}%</span>
        </div>
        <div class="ring-meta">
          <span class="ring-lbl">${esc(label)}</span>
          ${sub ? `<span class="ring-sub${subWarn ? ' warn' : ''}">${esc(sub)}</span>` : ''}
        </div>
      </div>`;
  }

  function fmtResetLeft(unixSec) {
    if (!unixSec || unixSec <= 0) return '';
    const diff = unixSec - Math.floor(Date.now() / 1000);
    if (diff <= 0) return '即将重置';
    const mins = Math.floor(diff / 60);
    const hrs = Math.floor(mins / 60);
    const days = Math.floor(hrs / 24);
    if (days > 0) {
      const remH = hrs % 24;
      return remH > 0 ? `${days}天${remH}小时` : `${days}天`;
    }
    if (hrs > 0) {
      const remM = mins % 60;
      return remM > 0 ? `${hrs}小时${remM}分` : `${hrs}小时`;
    }
    return `${Math.max(1, mins)}分钟`;
  }

  function fmtDurationZh(sec) {
    const s = Math.max(0, Math.round(Number(sec || 0)));
    if (s < 60) return `${s}秒`;
    const mins = Math.floor(s / 60);
    const remS = s % 60;
    if (mins < 60) return remS > 0 ? `${mins}分${remS}秒` : `${mins}分钟`;
    const hrs = Math.floor(mins / 60);
    const remM = mins % 60;
    return remM > 0 ? `${hrs}小时${remM}分` : `${hrs}小时`;
  }

  function humanizeError(err) {
    const raw = String((err && err.message) ? err.message : err || '未知错误').trim();
    const low = raw.toLowerCase();
    if (low.includes('failed to fetch') || low.includes('networkerror') || low.includes('load failed')) {
      return '无法连接本地后台服务，请确认 AgyMate 服务正在运行';
    }
    if (low.includes('aborted') || low.includes('timeout')) {
      return '请求响应超时，请稍后重试';
    }
    if (/^http\s+5\d\d$/i.test(raw)) {
      return `后台服务暂时繁忙（状态码 ${raw.replace(/\D+/g, '')}）`;
    }
    if (/^http\s+404$/i.test(raw)) {
      return '请求的接口不存在，请确认后台服务已更新至最新版本';
    }
    return raw;
  }

  // ---- 中文化语义兜底映射 ----
  const CTX_GROUP_ZH = {
    'system prompt': '系统提示词',
    'system_prompt': '系统提示词',
    'system instructions': '系统指令',
    'system': '系统指令',
    'tool definitions': '工具定义',
    'tool_definitions': '工具定义',
    'tools': '内置工具定义',
    'mcp tools': '扩展工具 (MCP)',
    'mcp_servers': '扩展工具服务',
    'mcp': '扩展工具服务',
    'subagents': '子代理配置',
    'plugins': '插件目录',
    'featured_plugins': '精选插件目录',
    'chat messages': '对话消息历史',
    'conversation history': '对话消息历史',
    'chat history': '对话消息历史',
    'messages': '对话消息',
    'history': '历史上下文',
    'tool outputs': '工具输出',
    'tool results': '工具返回结果',
    'tool_results': '工具返回结果',
    'user messages': '用户输入',
    'user input': '用户输入',
    'assistant messages': '模型回复',
    'model responses': '模型回复',
    'workspace': '工作区上下文',
    'files': '引用文件',
    'file context': '文件上下文',
    'code context': '代码上下文',
    'memories': '长期记忆',
    'memory': '长期记忆',
    'rules': '自定义规则',
    'user_rules': '用户全局规则',
    'user rules': '用户全局规则',
    'skills': '技能指令',
    'identity': '身份设定',
    'artifacts': '产物规范',
    'conversation_transcript': '转录规范',
    'guidelines': '安全准则',
    'communication_style': '回复风格',
    'slash_commands': '快捷命令',
    'messaging': '异步消息机制',
    'user_information': '工作区环境信息',
    'swarm_worker': '多代理协作规范',
    'other': '其他开销',
    'misc': '其他内容',
    'overhead': '协议开销',
  };

  function localizeContextGroup(name) {
    const raw = String(name || '').trim();
    if (!raw) return '未分类项';
    const hit = CTX_GROUP_ZH[raw.toLowerCase()];
    if (hit) return hit;
    return raw;
  }

  function localizeQuotaGroup(groupRaw) {
    const g = String(groupRaw || '').trim();
    if (!g) return '';
    const low = g.toLowerCase();
    if (low === 'gemini models' || low === 'gemini') return 'Gemini';
    if (low.includes('claude') && low.includes('gpt')) return 'Claude / GPT';
    if (low === 'claude models' || low === 'claude') return 'Claude';
    if (low === 'gpt models' || low === 'openai') return 'GPT';
    return g.replace(/\s+models$/i, '');
  }

  function shortPlanName(plan) {
    const raw = String(plan || '').trim();
    if (!raw) return '';
    const low = raw.toLowerCase();
    if (low.includes('ultra')) return 'Ultra';
    if (low.includes('pro')) return 'Pro';
    if (low.includes('team')) return 'Team';
    if (low.includes('enterprise')) return 'Enterprise';
    if (low.includes('starter')) return 'Starter';
    if (low.includes('free')) return 'Free';
    return raw.replace(/^google\s+ai\s+/i, '').replace(/\s+quota$/i, '').trim();
  }

  function localizeQuotaWindow(bucket) {
    const win = String(bucket.window || '').trim().toLowerCase();
    const disp = String(bucket.displayName || '').trim();
    const dlow = disp.toLowerCase();
    if (win === '5h' || dlow.includes('five hour') || dlow.includes('5-hour') || dlow.includes('5 hour') || dlow === '5h') {
      return '5h';
    }
    if (win === 'weekly' || win === '7d' || dlow.includes('weekly') || dlow.includes('7-day')) {
      return '周';
    }
    if (win === 'daily' || win === '24h' || dlow.includes('daily')) {
      return '日';
    }
    if (win === 'monthly' || dlow.includes('monthly')) {
      return '月';
    }
    if (!disp) return '配额';
    return disp
      .replace(/\blimit\s+remaining\b/gi, '')
      .replace(/\bremaining\b/gi, '')
      .trim() || '配额';
  }

  function localizeQuotaName(bucket) {
    if (!bucket) return '配额';
    const grp = localizeQuotaGroup(bucket.groupName);
    const winLabel = localizeQuotaWindow(bucket);
    if (grp && !winLabel.toLowerCase().includes(grp.toLowerCase())) {
      return `${grp} · ${winLabel}`;
    }
    return winLabel || grp || '配额';
  }

  function sortQuotaBuckets(buckets) {
    const winRank = (b) => {
      const w = String(b.window || '').toLowerCase();
      const d = String(b.displayName || '').toLowerCase();
      if (w === '5h' || d.includes('five hour') || d.includes('5-hour')) return 1;
      if (w === 'daily' || d.includes('daily')) return 2;
      if (w === 'weekly' || d.includes('weekly')) return 3;
      return 4;
    };
    return (buckets || []).slice().sort((a, b) => {
      if (!!a.disabled !== !!b.disabled) return a.disabled ? 1 : -1;
      const ga = String(a.groupName || '');
      const gb = String(b.groupName || '');
      if (ga !== gb) return 0;
      return winRank(a) - winRank(b);
    });
  }

  function localizeGranularity(gran) {
    const low = String(gran || '').trim().toLowerCase();
    if (!low) return '';
    if (low === 'hour' || low === 'hourly' || low === '1h' || low === '小时') return '按小时';
    if (low === 'day' || low === 'daily' || low === '1d' || low === '天') return '按天';
    if (low === '15m' || low === '15min') return '按15分钟';
    if (low === '5m' || low === '5min') return '按5分钟';
    if (low === 'month' || low === 'monthly' || low === '月') return '按月';
    return gran;
  }

  function localizePresetLabel(label, preset) {
    const map = {
      today: '今日',
      yesterday: '昨日',
      last_5h: '近5小时',
      last_7d: '近7天',
      this_month: '本月',
      all_time: '全部时间',
    };
    if (preset && map[preset]) return map[preset];
    const raw = String(label || '').trim();
    if (raw === '近5h') return '近5小时';
    return raw || '当前区间';
  }

  function renderEmptyState(title, hint = '', actionHtml = '') {
    return `
      <div class="empty-state">
        <div class="empty-title"${hint ? ` data-tip="${esc(hint)}"` : ''}>${esc(title)}</div>
        ${actionHtml ? `<div class="empty-act">${actionHtml}</div>` : ''}
      </div>`;
  }

  // ---- 统一毛玻璃悬停提示管理器 (#tip-host) ----
  let activeTipTarget = null;
  let tipShowTimer = null;
  let tipHideTimer = null;

  function positionTip(el) {
    const tip = $('tip-host');
    if (!tip || !el || !el.isConnected) return;
    const ar = el.getBoundingClientRect();
    if (ar.width === 0 && ar.height === 0) {
      hideTip(true);
      return;
    }
    tip.style.left = '-9999px';
    tip.style.top = '-9999px';
    tip.hidden = false;
    const tr = tip.getBoundingClientRect();
    const vw = window.innerWidth || 1280;
    const vh = window.innerHeight || 800;
    const left = Math.max(8, Math.min(vw - tr.width - 8, Math.round(ar.left + ar.width / 2 - tr.width / 2)));
    const spaceAbove = ar.top - 8;
    const spaceBelow = vh - ar.bottom - 8;
    const placeAbove = spaceAbove >= tr.height + 6 || (spaceAbove > spaceBelow && spaceBelow < tr.height + 6);
    const rawTop = placeAbove ? (ar.top - tr.height - 7) : (ar.bottom + 7);
    const top = Math.max(8, Math.min(vh - tr.height - 8, Math.round(rawTop)));
    tip.classList.toggle('below', !placeAbove);
    tip.style.left = left + 'px';
    tip.style.top = top + 'px';
  }

  function showTip(el, instant = false) {
    if (!el || !el.dataset || !el.dataset.tip) return;
    if (tipHideTimer) { clearTimeout(tipHideTimer); tipHideTimer = null; }
    if (tipShowTimer) { clearTimeout(tipShowTimer); tipShowTimer = null; }
    const popHost = $('pop-host');
    if (popHost && !popHost.hidden && !el.closest('#pop-host')) return;

    const renderNow = () => {
      const tip = $('tip-host');
      if (!tip || !el.isConnected || !el.dataset.tip) return;
      activeTipTarget = el;
      const title = el.dataset.tipTitle || '';
      const body = el.dataset.tip || '';
      tip.innerHTML = `${title ? `<div class="tip-title">${esc(title)}</div>` : ''}<div class="tip-body">${esc(body)}</div>`;
      positionTip(el);
    };

    if (instant || el.classList.contains('help-dot')) {
      renderNow();
    } else {
      tipShowTimer = setTimeout(renderNow, 90);
    }
  }

  function hideTip(immediate = false) {
    if (tipShowTimer) { clearTimeout(tipShowTimer); tipShowTimer = null; }
    const doHide = () => {
      if (tipHideTimer) { clearTimeout(tipHideTimer); tipHideTimer = null; }
      const tip = $('tip-host');
      if (tip) tip.hidden = true;
      activeTipTarget = null;
    };
    if (immediate) {
      doHide();
    } else {
      if (tipHideTimer) clearTimeout(tipHideTimer);
      tipHideTimer = setTimeout(doHide, 60);
    }
  }

  function syncActiveTipAfterRender() {
    if (activeTipTarget && !activeTipTarget.isConnected) {
      hideTip(true);
    }
  }

  // ---- 轻提示胶囊 Toast ----
  let statusTimer = null;
  const TOAST_ICONS = {
    ok: '<svg width="13" height="13" viewBox="0 0 14 14" fill="none"><circle cx="7" cy="7" r="5.8" stroke="currentColor" stroke-width="1.4"/><path d="M4.5 7.2 6.2 8.9 9.6 5.3" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>',
    err: '<svg width="13" height="13" viewBox="0 0 14 14" fill="none"><circle cx="7" cy="7" r="5.8" stroke="currentColor" stroke-width="1.4"/><path d="M7 4.3v3.3M7 9.6v.1" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>',
    warn: '<svg width="13" height="13" viewBox="0 0 14 14" fill="none"><path d="M7 2.2 12.6 11.8H1.4L7 2.2Z" stroke="currentColor" stroke-width="1.35" stroke-linejoin="round"/><path d="M7 5.8v2.6M7 10.1v.1" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/></svg>',
    busy: '<span class="btn-spin"></span>',
  };

  function showStatus(msg, kind = '', ttlMs = 0) {
    const el = $('status-pill');
    if (!el) return;
    const toneCls = (kind === 'ok' || kind === 'err' || kind === 'warn') ? kind : '';
    const iconHtml = TOAST_ICONS[kind] ? `<span class="st-ico">${TOAST_ICONS[kind]}</span>` : '';
    el.innerHTML = `${iconHtml}<span>${esc(msg)}</span>`;
    el.className = 'status lift tone-chrome-glass-elevated' + (toneCls ? ' ' + toneCls : '');
    el.hidden = false;
    clearTimeout(statusTimer);
    if (kind === 'busy' && ttlMs <= 0) return;
    const delay = ttlMs > 0 ? ttlMs : (kind === 'err' ? 4600 : 2800);
    statusTimer = setTimeout(() => { el.hidden = true; }, delay);
  }

  function flashEl(el) {
    if (!el) return;
    el.classList.remove('flash');
    void el.offsetWidth;
    el.classList.add('flash');
  }

  async function copyText(text, label = '内容') {
    const str = String(text ?? '');
    if (!str) return false;
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        await navigator.clipboard.writeText(str);
      } else {
        const ta = document.createElement('textarea');
        ta.value = str;
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.select();
        document.execCommand('copy');
        ta.remove();
      }
      showStatus(`已复制${label}`, 'ok');
      return true;
    } catch {
      showStatus(`复制${label}失败，请手动选中复制`, 'warn');
      return false;
    }
  }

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

  // ---- Magpie 宿主桥接（主题同步 / 可见性节流 / 快捷刷新） ----
  function applyMagpieTokens(tokens) {
    if (!tokens || typeof tokens !== 'object') return;
    const root = document.documentElement;
    for (const [k, v] of Object.entries(tokens)) {
      if (/^--[a-z0-9-]+$/i.test(k) && typeof v === 'string' && v.trim()) {
        root.style.setProperty(k, v.trim());
      }
    }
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

    window.addEventListener('message', (ev) => {
      const msg = ev.data;
      if (!msg || msg.magpie !== 1) return;
      if (msg.event === 'theme' && msg.data) {
        if (typeof msg.data.dark === 'boolean') {
          applyThemeName(msg.data.dark, true);
        }
        if (msg.data.tokens) applyMagpieTokens(msg.data.tokens);
      } else if (msg.event === 'visibility' && msg.data) {
        document.documentElement.classList.toggle('magpie-out-of-sight', !msg.data.visible);
        if (msg.data.visible) {
          flushPendingOnVisible(true);
        } else if (sseRefreshTimer) {
          clearTimeout(sseRefreshTimer);
          sseRefreshTimer = null;
        }
      } else if (msg.event === 'action') {
        switchView('overview');
        loadOverview(true);
      }
    });

    if (qs.get('embed') === 'magpie' && window.parent && window.parent !== window) {
      try {
        window.parent.postMessage({ magpie: 1, type: 'hello' }, '*');
      } catch {}
    }
  }

  // ---- 分段滑块动画同步 ----
  function syncSegThumb(segEl, instant = false) {
    if (!segEl) return;
    const thumb = segEl.querySelector('.thumb');
    const active = segEl.querySelector('.opt.on');
    if (!thumb || !active) return;
    if (instant) segEl.classList.add('still');
    thumb.style.width = active.offsetWidth + 'px';
    thumb.style.transform = `translateX(${active.offsetLeft}px)`;
    if (instant) {
      void thumb.offsetWidth;
      segEl.classList.remove('still');
    }
  }

  function syncAllSegs(instant = false) {
    document.querySelectorAll('.segs').forEach((s) => syncSegThumb(s, instant));
  }

  // ---- 统一模态框管理器（支持焦点锁定、Escape 关闭、防背景滚动、异步防重提） ----
  const modalStack = [];
  let modalBusy = false;

  const MODAL_ICONS = {
    danger: '<svg width="17" height="17" viewBox="0 0 16 16" fill="none"><path d="M8 2.2 14.2 13H1.8L8 2.2Z" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"/><path d="M8 6.2v3.2M8 11.2v.1" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>',
    warn: '<svg width="17" height="17" viewBox="0 0 16 16" fill="none"><circle cx="8" cy="8" r="6" stroke="currentColor" stroke-width="1.4"/><path d="M8 5v3.5M8 10.7v.1" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>',
    accent: '<svg width="17" height="17" viewBox="0 0 16 16" fill="none"><circle cx="8" cy="8" r="6" stroke="currentColor" stroke-width="1.4"/><path d="M8 7.2v3.6M8 5.1v.1" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/></svg>',
    ok: '<svg width="17" height="17" viewBox="0 0 16 16" fill="none"><circle cx="8" cy="8" r="6" stroke="currentColor" stroke-width="1.4"/><path d="M5.2 8.2 7.1 10.1 11 6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>',
  };

  function getFocusableElements(container) {
    if (!container) return [];
    return Array.from(
      container.querySelectorAll('button:not(:disabled), input:not(:disabled), [href], [tabindex]:not([tabindex="-1"])'),
    ).filter((el) => !el.hidden && el.offsetParent !== null);
  }

  function openModal(modalEl, focusEl = null) {
    if (!modalEl) return;
    hideTip(true);
    closePop();
    const prevFocus = document.activeElement;
    modalEl.classList.remove('closing');
    modalEl.hidden = false;
    document.body.classList.add('modal-open');

    const existingIdx = modalStack.findIndex((m) => m.el === modalEl);
    if (existingIdx >= 0) modalStack.splice(existingIdx, 1);
    modalStack.push({ el: modalEl, prevFocus });

    setTimeout(() => {
      const target = focusEl || getFocusableElements(modalEl)[0];
      if (target && typeof target.focus === 'function') {
        target.focus({ preventScroll: true });
      }
    }, 30);
  }

  function closeModal(modalEl, immediate = false) {
    if (!modalEl || modalEl.hidden) return;
    if (modalBusy) return;
    closePop();

    const idx = modalStack.findIndex((m) => m.el === modalEl);
    const entry = idx >= 0 ? modalStack.splice(idx, 1)[0] : null;

    const finish = () => {
      modalEl.classList.remove('closing');
      modalEl.hidden = true;
      if (modalStack.length === 0) {
        document.body.classList.remove('modal-open');
      }
      if (entry && entry.prevFocus && typeof entry.prevFocus.focus === 'function' && entry.prevFocus.isConnected) {
        try { entry.prevFocus.focus({ preventScroll: true }); } catch {}
      }
    };

    const reduceMotion = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    if (immediate || reduceMotion) {
      finish();
    } else {
      modalEl.classList.add('closing');
      setTimeout(finish, 140);
    }
  }

  function setBtnBusy(btn, busy, busyLabel = '处理中…') {
    if (!btn) return;
    if (busy) {
      if (!btn.dataset.origHtml) btn.dataset.origHtml = btn.innerHTML;
      btn.disabled = true;
      btn.innerHTML = `<span class="btn-spin" aria-hidden="true"></span><span>${esc(busyLabel)}</span>`;
    } else {
      btn.disabled = false;
      if (btn.dataset.origHtml) {
        btn.innerHTML = btn.dataset.origHtml;
        delete btn.dataset.origHtml;
      }
    }
  }

  // 通用中文确认弹窗控制器
  let activeConfirmAction = null;
  function openConfirmModal(opts = {}) {
    const modal = $('confirm-modal');
    if (!modal) return;
    const tone = opts.tone || (opts.danger !== false ? 'danger' : 'accent');
    const iconBox = $('cfm-icon');
    iconBox.className = `modal-icon ${tone}`;
    iconBox.innerHTML = MODAL_ICONS[tone] || MODAL_ICONS.danger;

    $('cfm-title').textContent = opts.title || '请确认操作';
    const subEl = $('cfm-sub');
    if (opts.sub) {
      subEl.textContent = opts.sub;
      subEl.hidden = false;
    } else {
      subEl.hidden = true;
    }

    $('cfm-desc').textContent = opts.desc || '';

    const metaEl = $('cfm-meta');
    const rows = Array.isArray(opts.meta) ? opts.meta.filter((r) => r && r.k) : [];
    if (rows.length > 0) {
      metaEl.innerHTML = rows.map((r) => `
        <div class="cfm-kv">
          <span>${esc(r.k)}</span>
          <b class="${esc(r.cls || '')}">${esc(r.v)}</b>
        </div>`).join('');
      metaEl.hidden = false;
    } else {
      metaEl.innerHTML = '';
      metaEl.hidden = true;
    }

    const errEl = $('cfm-error');
    errEl.hidden = true;
    errEl.textContent = '';

    const cancelBtn = $('cfm-cancel-btn');
    const okBtn = $('cfm-ok-btn');
    cancelBtn.textContent = opts.cancelLabel || '取消';
    delete okBtn.dataset.origHtml;
    okBtn.disabled = false;
    okBtn.textContent = opts.okLabel || '确认执行';
    okBtn.className = opts.danger !== false ? 'text danger-fill' : 'text primary';

    activeConfirmAction = async () => {
      if (modalBusy) return;
      errEl.hidden = true;
      if (typeof opts.onConfirm !== 'function') {
        closeModal(modal);
        return;
      }
      modalBusy = true;
      cancelBtn.disabled = true;
      $('cfm-close-btn').disabled = true;
      setBtnBusy(okBtn, true, opts.busyLabel || '执行中…');
      try {
        await opts.onConfirm();
        modalBusy = false;
        cancelBtn.disabled = false;
        $('cfm-close-btn').disabled = false;
        setBtnBusy(okBtn, false);
        closeModal(modal);
      } catch (err) {
        modalBusy = false;
        cancelBtn.disabled = false;
        $('cfm-close-btn').disabled = false;
        setBtnBusy(okBtn, false);
        errEl.textContent = humanizeError(err);
        errEl.hidden = false;
      }
    };

    openModal(modal, opts.danger !== false ? cancelBtn : okBtn);
  }

  // 通用中文详情与引导模态框控制器
  function openDetailModal(opts = {}) {
    const modal = $('detail-modal');
    if (!modal) return;
    const tone = opts.tone || 'accent';
    const iconBox = $('dtl-icon');
    iconBox.className = `modal-icon ${tone}`;
    iconBox.innerHTML = MODAL_ICONS[tone] || MODAL_ICONS.accent;

    $('dtl-title').textContent = opts.title || '详情信息';
    const subEl = $('dtl-sub');
    if (opts.sub) {
      subEl.textContent = opts.sub;
      subEl.hidden = false;
    } else {
      subEl.hidden = true;
    }

    $('dtl-body').innerHTML = opts.bodyHtml || '';

    const foot = $('dtl-foot');
    const actions = Array.isArray(opts.actions) ? opts.actions : [];
    const btnsHtml = actions.map((a, idx) => `
      <button type="button" class="text ${esc(a.cls || '')}" data-dtl-act="${idx}">${esc(a.label)}</button>
    `).join('') + `<button type="button" class="text ${actions.some((a) => (a.cls || '').includes('primary')) ? '' : 'primary'}" id="dtl-ok-btn">${esc(opts.closeLabel || '关闭')}</button>`;
    foot.innerHTML = btnsHtml;

    foot.querySelectorAll('button[data-dtl-act]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const actDef = actions[Number(btn.dataset.dtlAct)];
        if (!actDef || typeof actDef.onClick !== 'function') return;
        btn.disabled = true;
        try {
          await actDef.onClick();
          if (actDef.closeOnDone) closeModal(modal);
        } finally {
          btn.disabled = false;
        }
      });
    });

    $('dtl-ok-btn')?.addEventListener('click', () => closeModal(modal));
    openModal(modal, $('dtl-ok-btn'));
  }

  // ---- 自定义毛玻璃下拉菜单控制器（完整键盘可达性 + 边缘防裁剪） ----
  let activePopField = null;
  let activePopOptions = [];
  let activePopOnPick = null;
  let activePopFocusIdx = -1;

  function syncFieldLabel(id) {
    const def = SELECT_DEFS[id];
    const btn = $(id);
    if (!def || !btn) return;
    const cur = def.get();
    const match = def.options.find((o) => o.value === cur) || def.options[0];
    const vEl = btn.querySelector('.v');
    if (vEl && match) vEl.textContent = match.shortLabel || match.label;
  }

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

  function updatePopFocusVisual() {
    const host = $('pop-host');
    if (!host || host.hidden) return;
    const items = host.querySelectorAll('.pop-item');
    items.forEach((el, idx) => {
      const focused = idx === activePopFocusIdx;
      el.classList.toggle('focus', focused);
      if (focused) {
        el.scrollIntoView({ block: 'nearest' });
      }
    });
  }

  function closePop(restoreFocus = false) {
    const host = $('pop-host');
    if (host) host.hidden = true;
    const prevField = activePopField;
    if (activePopField) {
      activePopField.classList.remove('open');
      activePopField.removeAttribute('aria-expanded');
      activePopField = null;
    }
    activePopOptions = [];
    activePopOnPick = null;
    activePopFocusIdx = -1;
    if (restoreFocus && prevField && typeof prevField.focus === 'function') {
      prevField.focus({ preventScroll: true });
    }
  }

  function openPopoverHost(anchorEl, options, curVal, onPick) {
    const host = $('pop-host');
    if (!anchorEl || !host || !Array.isArray(options) || !options.length) return;
    hideTip(true);

    if (activePopField === anchorEl && !host.hidden) {
      closePop();
      return;
    }
    closePop();

    activePopField = anchorEl;
    activePopOptions = options;
    activePopOnPick = onPick;
    anchorEl.classList.add('open');
    anchorEl.setAttribute('aria-expanded', 'true');

    const selIdx = curVal !== undefined ? options.findIndex((o) => o.value === curVal) : -1;
    activePopFocusIdx = selIdx >= 0 ? selIdx : 0;

    host.innerHTML = options.map((opt, idx) => {
      const selected = curVal !== undefined && opt.value === curVal;
      const focused = idx === activePopFocusIdx;
      return `
        <button type="button" class="pop-item ${selected ? 'on' : ''} ${focused ? 'focus' : ''}" role="option" aria-selected="${selected}" data-pop-idx="${idx}"${opt.desc ? ` data-tip="${esc(opt.desc)}"` : ''}>
          <span class="pm-check">${selected ? '<svg width="12" height="12" viewBox="0 0 12 12"><path d="M2.2 6.4 4.8 9 9.8 3.2" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"/></svg>' : ''}</span>
          <span class="pi-body">
            <span class="pi-label">${esc(opt.label)}</span>
          </span>
        </button>`;
    }).join('');

    host.style.left = '8px';
    host.style.top = '8px';
    const rect = anchorEl.getBoundingClientRect();
    const minW = Math.min(window.innerWidth - 16, Math.max(168, Math.round(rect.width)));
    host.style.minWidth = minW + 'px';
    host.hidden = false;

    const popRect = host.getBoundingClientRect();
    const spaceBelow = window.innerHeight - rect.bottom - 10;
    const openUp = spaceBelow < Math.min(popRect.height, 220) && rect.top > spaceBelow;
    host.classList.toggle('up', openUp);

    let left = rect.left;
    if (left + popRect.width > window.innerWidth - 8) {
      left = window.innerWidth - popRect.width - 8;
    }
    left = Math.max(8, left);

    const top = openUp
      ? Math.max(8, rect.top - popRect.height - 6)
      : Math.min(window.innerHeight - popRect.height - 8, rect.bottom + 6);

    host.style.left = Math.round(left) + 'px';
    host.style.top = Math.round(top) + 'px';
    host.style.setProperty('--ox', Math.max(16, Math.min(popRect.width - 16, Math.round(rect.left - left + rect.width / 2))) + 'px');

    host.querySelectorAll('.pop-item').forEach((item) => {
      item.addEventListener('mouseenter', () => {
        activePopFocusIdx = Number(item.dataset.popIdx);
        updatePopFocusVisual();
      });
      item.addEventListener('click', (ev) => {
        ev.stopPropagation();
        const picked = options[Number(item.dataset.popIdx)];
        closePop(true);
        if (picked && onPick) onPick(picked);
      });
    });

    updatePopFocusVisual();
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

  // ---- Colab 网页授权与账号绑定菜单 ----
  async function triggerColabLogin(loginHint = '') {
    try {
      showStatus('正在请求网页授权地址…', 'busy');
      const res = await api('/api/colab/accounts/login', {
        method: 'POST',
        body: JSON.stringify({ loginHint, openBrowser: true }),
      });
      if (res.opened) {
        showStatus('已在浏览器打开 Google 授权页，授权完成后将自动同步', 'ok', 4500);
      } else if (res.authUrl) {
        $('status-pill').hidden = true;
        openDetailModal({
          title: '完成云算力账号网页授权',
          sub: loginHint ? `目标账号：${loginHint}` : '请在浏览器中打开下方授权链接',
          tone: 'accent',
          bodyHtml: `
            <p class="cfm-desc">请在浏览器中打开下方授权链接完成登录：</p>
            <div class="dtl-codebox">
              <div class="dtl-codebox-head">
                <span>授权链接</span>
                <button type="button" class="text" data-copy-text="${esc(res.authUrl)}" data-copy-label="授权链接">复制链接</button>
              </div>
              <code>${esc(res.authUrl)}</code>
            </div>`,
          actions: [
            {
              label: '在新窗口打开',
              cls: 'primary',
              closeOnDone: true,
              onClick: () => { window.open(res.authUrl, '_blank', 'noopener,noreferrer'); },
            },
          ],
          closeLabel: '稍后处理',
        });
      }
    } catch (err) {
      showStatus('发起授权失败：' + humanizeError(err), 'err');
    }
  }

  function openColabBindPop(anchorBtn) {
    const ov = state.overview || {};
    const bound = new Set(
      ((ov.colab && ov.colab.accounts) || [])
        .filter((c) => c.account && (c.ok || c.source === 'oauth'))
        .map((c) => c.account.toLowerCase()),
    );
    const localEmails = [];
    const seen = new Set();
    (ov.accounts || []).forEach((acct) => {
      const em = (acct.email || '').trim();
      const low = em.toLowerCase();
      if (em && !bound.has(low) && !seen.has(low)) {
        seen.add(low);
        localEmails.push(em);
      }
    });

    const options = localEmails.map((em) => ({
      value: em,
      label: `绑定 ${em}`,
      desc: '使用客户端已登录的同邮箱账号快速授权',
    }));
    options.push({
      value: '',
      label: '绑定其他 Google 账号…',
      desc: '在浏览器中选择任意账号完成网页授权',
    });

    openPopoverHost(anchorBtn, options, undefined, (picked) => {
      triggerColabLogin(picked.value);
    });
  }

  const VIEW_TITLES = {
    overview: '总览',
    telemetry: '账单',
    sessions: '会话',
    doctor: '体检',
    storage: '缓存',
    settings: '设置',
  };

  const VALID_VIEWS = new Set(['overview', 'telemetry', 'sessions', 'doctor', 'storage', 'settings']);

  function parseHashRoute() {
    const raw = String(location.hash || '').replace(/^#\/?/, '').trim();
    if (!raw) return null;
    const qIdx = raw.indexOf('?');
    const viewPart = (qIdx >= 0 ? raw.slice(0, qIdx) : raw).toLowerCase();
    if (!VALID_VIEWS.has(viewPart)) return null;
    const params = qIdx >= 0 ? new URLSearchParams(raw.slice(qIdx + 1)) : new URLSearchParams();
    return { view: viewPart, workspace: params.get('workspace') || '' };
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
    document.querySelectorAll('#main-nav .opt, #mobile-nav .mnav-btn').forEach((btn) => {
      const on = btn.dataset.view === view;
      btn.classList.toggle('on', on);
      if (btn.getAttribute('role') === 'tab') {
        btn.setAttribute('aria-selected', on ? 'true' : 'false');
      }
    });
    const crumb = $('crumb-current');
    if (crumb) crumb.textContent = VIEW_TITLES[view] || view;
    document.querySelectorAll('.view-panel').forEach((sec) => {
      sec.hidden = sec.id !== `view-${view}`;
    });
    if (!opts.fromHash) syncHashRoute();
    requestAnimationFrame(() => syncAllSegs(true));
    if (view === 'telemetry') loadTelemetry();
    if (view === 'sessions') loadSessions();
    if (view === 'doctor') loadDoctor();
    if (view === 'storage') loadCache();
    if (view === 'settings') loadConfig();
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
    } else {
      docBadge.hidden = true;
    }

    const sum = ov.todaySummary || {};
    const burn = ov.burnRate15m || {};
    const roi = ov.monthRoi || {};

    const KPI_ICONS = {
      card: '<svg class="kpi-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="2" y="5" width="20" height="14" rx="2"/><path d="M2 10h20"/></svg>',
      trend: '<svg class="kpi-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 17l6-6 4 4 8-8"/><path d="M15 7h6v6"/></svg>',
      pulse: '<svg class="kpi-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 12h4l2.5-6 3.5 12 2.5-6H20"/></svg>',
      zap: '<svg class="kpi-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polygon points="13 2 3 14 12 14 11 22 21 10 12 10 13 2"/></svg>',
    };

    const subUsd = roi.subUsd || 0;
    const acctCount = accounts.length || instances.length;
    const roiKpiHtml = subUsd > 0
      ? `<div class="kpi" data-tip="订阅基准 ${fmtMoney(subUsd)} · ${acctCount} 个账号">
          <div class="kpi-head"><span class="kpi-label">本月回本</span>${KPI_ICONS.trend}</div>
          <div class="kpi-val"><b>${fmtMoney(roi.allMonthUsd)}</b><span class="kpi-pill">${(roi.roiMultiple || 0).toFixed(1)}×</span></div>
          <span class="kpi-sub">基准 ${fmtMoney(subUsd)}</span>
        </div>`
      : `<div class="kpi" data-tip="${acctCount} 个账号 · 在线 ${onlineInstances}/${instances.length}">
          <div class="kpi-head"><span class="kpi-label">本月累计</span>${KPI_ICONS.trend}</div>
          <div class="kpi-val"><b>${fmtMoney(roi.allMonthUsd)}</b></div>
          <span class="kpi-sub">${acctCount} 个账号</span>
        </div>`;

    $('overview-kpis').innerHTML = `
      <div class="kpi" data-tip="15m 速率 ${fmtMoney(burn.usdPerHour)}/h · ${fmtTokens(burn.tokensPerMin)}/m">
        <div class="kpi-head"><span class="kpi-label">今日消费</span>${KPI_ICONS.card}</div>
        <div class="kpi-val"><b>${fmtMoney(sum.totalUsd)}</b></div>
        <span class="kpi-sub">${(sum.calls || 0).toLocaleString()} 次调用</span>
      </div>
      ${roiKpiHtml}
      <div class="kpi" data-tip="运行中 ${runCount} · 待确认 ${waitCount}">
        <div class="kpi-head"><span class="kpi-label">活跃会话</span>${KPI_ICONS.pulse}</div>
        <div class="kpi-val"><b>${runCount + waitCount}</b>${waitCount > 0 ? `<span class="kpi-pill warn">${waitCount} 待确认</span>` : ''}</div>
        <span class="kpi-sub">在线 ${onlineAccounts}/${acctCount}</span>
      </div>
      <div class="kpi" data-tip="已省 ${fmtMoney(sum.savedByCacheUsd)}">
        <div class="kpi-head"><span class="kpi-label">缓存命中</span>${KPI_ICONS.zap}</div>
        <div class="kpi-val"><b>${(sum.cacheHitRate || 0).toFixed(1)}%</b></div>
        <span class="kpi-sub">省 ${fmtMoney(sum.savedByCacheUsd)}</span>
      </div>
    `;

    renderColabRadar(ov.colab);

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
        ? `<button type="button" class="text soft-blue" data-act="relaunch-cdp" data-id="${esc(inst.id)}" data-tip="优雅重启该窗口以启用悬浮窗与汉化">开启浮窗</button>`
        : '';
      if (isRO) {
        if (inst.running) {
          return `<button type="button" class="text ghost" data-act="focus" data-id="${esc(inst.id)}">聚焦</button>${enableHudBtn}`;
        }
        return isBuiltinSlot
          ? `<button type="button" class="text soft-blue" data-act="launch" data-id="${esc(inst.id)}">启动</button>`
          : '';
      }
      return inst.running
        ? `<button type="button" class="text ghost" data-act="focus" data-id="${esc(inst.id)}">聚焦</button>${enableHudBtn}
           <button type="button" class="text ghost" data-act="heal" data-id="${esc(inst.id)}">自愈</button>
           <button type="button" class="text danger" data-act="stop" data-id="${esc(inst.id)}">停止</button>`
        : `<button type="button" class="text soft-blue" data-act="launch" data-id="${esc(inst.id)}">启动</button>
           <button type="button" class="text ghost" data-act="heal" data-id="${esc(inst.id)}">自愈</button>
           <button type="button" class="text danger" data-act="delete" data-id="${esc(inst.id)}">删除</button>`;
    };

    const gridEl = $('instance-grid');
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

    gridEl.innerHTML = accounts.length ? accounts.map((acct) => {
      const slots = acct.instances || [];
      const isOnline = (acct.onlineCount || 0) > 0;
      const isWait = acct.liveState === 'waiting_approval';
      const mismatchSlot = slots.find((s) => s.accountMismatch);
      const keychainSlot = slots.find((s) => s.hostKeychainLinked);
      const noCdpSlot = slots.find((s) => s.running && !s.cdpPort);
      const isoWarnBadge = mismatchSlot
        ? `<span class="badge pill err" data-tip="${esc(`账号串号：当前读到 ${mismatchSlot.accountMismatch}（期望 ${mismatchSlot.sandboxAccount || acct.displayName}），请勿在该窗口内退出登录，先执行安全修复并重启实例`)}"><i class="b-dot"></i>账号串号</span>`
        : keychainSlot
          ? `<span class="badge pill warn" data-tip="${esc('沙盒仍软链宿主钥匙串，Antigravity >= 2.36 启动后会串号，请点击自愈或安全修复')}">共享钥匙串</span>`
          : noCdpSlot
            ? `<span class="badge pill warn" data-tip="${esc('该窗口未开启 CDP 调试口，点击「开启浮窗」即可优雅重启并启用悬浮窗与汉化')}">无浮窗</span>`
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
        const metaVer = [s0.hub?.lsVersion ? `内核 ${s0.hub.lsVersion}` : '', s0.cdpPort ? `端口 ${s0.cdpPort}` : ''].filter(Boolean).join(' · ');
        subText = [s0.label || s0.id, metaVer, slotKindText(s0)].filter(Boolean).join(' · ');
      } else {
        subText = `${slots.length} 个实例 · ${acct.onlineCount || 0} 在线`;
      }
      const todayDetail = `今日 ${fmtMoney(acct.todayUsd)} · ${fmtTokens(acct.todayTokens)} · 命中 ${(acct.todayCacheHitRate || 0).toFixed(0)}%`;
      const headTip = [acct.displayName, acct.planName || '', subText, todayDetail, acct.cachedQuota ? '离线快照' : ''].filter(Boolean).join(' · ');

      const activeBuckets = sortQuotaBuckets(acct.buckets || []).filter((b) => !b.disabled);
      const ctx = acct.context;
      const rings = activeBuckets.slice(0, 4).map((b) => {
        const pct = Math.max(0, Math.min(100, b.remainingPct || 0));
        const exhaustSoon = Boolean(b.exhaustsBeforeReset && b.hoursUntilEmpty > 0 && (pct <= 50 || b.hoursUntilEmpty <= 6));
        const tone = pct <= 15 ? 'danger' : (pct <= 35 || exhaustSoon) ? 'warn' : '';
        const reset = fmtResetLeft(b.resetUnix);
        const resetShort = fmtResetShort(b.resetUnix);
        const resetText = reset ? (reset === '即将重置' ? reset : `${reset}后重置`) : (acct.cachedQuota ? '离线快照' : '');
        const exhaustText = exhaustSoon ? `预计 ${b.hoursUntilEmpty.toFixed(1)}h 耗尽` : '';
        const grp = localizeQuotaGroupShort(b.groupName);
        const win = localizeQuotaWindow(b);
        const ringLbl = grp ? `${grp} ${win}` : win;
        const ringSub = exhaustSoon
          ? `~${b.hoursUntilEmpty < 10 ? b.hoursUntilEmpty.toFixed(1) : Math.round(b.hoursUntilEmpty)}h`
          : resetShort;
        const qName = localizeQuotaName(b);
        const qTip = [resetText, exhaustText].filter(Boolean).join(' · ') || '配额正常';
        return renderRingItem({
          pct,
          label: ringLbl,
          sub: ringSub,
          subWarn: exhaustSoon,
          tone,
          tipTitle: qName,
          tip: qTip,
        });
      });

      if (ctx) {
        const cpct = Math.max(0, Math.min(100, ctx.usagePct || 0));
        const cTone = cpct >= 80 ? 'danger' : cpct >= 60 ? 'warn' : 'ctx';
        const ctxTitle = ctx.title || ctx.cascadeId || '当前会话';
        rings.push(renderRingItem({
          pct: cpct,
          label: '上下文',
          sub: fmtTokens(ctx.estimatedTokensUsed),
          tone: cTone,
          tipTitle: ctxTitle,
          tip: `${ctx.model ? `${ctx.model} · ` : ''}${fmtTokens(ctx.estimatedTokensUsed)} / ${fmtTokens(ctx.maxContextTokens)}`,
        }));
      }

      const hasUsage = Number(acct.todayUsd || 0) > 0 || Number(acct.todayTokens || 0) > 0;
      const usageSpan = hasUsage
        ? `<span data-tip="吞吐 ${fmtTokens(acct.todayTokens)} · 命中 ${(acct.todayCacheHitRate || 0).toFixed(0)}%">今日 ${fmtMoney(acct.todayUsd)}</span>`
        : '';

      const slotsHTML = slots.length > 1
        ? `<details class="acct-slots-fold" data-acct-fold="${esc(acct.key)}"${openFolds.has(acct.key) ? ' open' : ''}>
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
                s.cdpPort ? `端口 ${s.cdpPort}` : (s.running ? '未开 CDP（点击「开启浮窗」重启启用）' : ''),
                slotKindText(s),
              ].filter(Boolean).join(' · ');
              const sWarnBadge = s.accountMismatch
                ? '<span class="badge pill err">账号串号</span>'
                : s.hostKeychainLinked
                  ? '<span class="badge pill warn">共享钥匙串</span>'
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
        ? `<div class="subscription-foot">
            ${usageSpan || '<span></span>'}
            ${singleActs ? `<div class="acts">${singleActs}</div>` : ''}
          </div>`
        : '';

      const cardCls = `subscription-card ${isOnline ? 'is-online' : 'is-offline'}${isWait ? ' waiting' : ''}`;
      return `
        <article class="${cardCls}">
          <div class="subscription-head" data-tip-title="${esc(acct.displayName)}" data-tip="${esc(headTip)}">
            <b>${esc(shortAcctLabel(acct.displayName))}</b>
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
    }).join('') : `<div class="list" style="grid-column:1/-1">${renderEmptyState(
      '暂无账号',
      '启动 Antigravity 或新建隔离实例',
      '<button type="button" class="text primary" data-open-create="1">+ 新建实例</button>',
    )}</div>`;
    syncActiveTipAfterRender();
  }

  function renderColabRadar(colab) {
    const host = $('colab-radar-host');
    if (!host) return;
    if (!colab || !colab.enabled) {
      host.innerHTML = '';
      return;
    }

    const cards = Array.isArray(colab.accounts) && colab.accounts.length > 0
      ? colab.accounts
      : (colab.status === 'empty' || (!colab.ok && colab.status === 'missing_cli'))
        ? []
        : [colab];

    const poolBal = Number(colab.currentBalance || 0);
    const poolRate = Number(colab.consumptionRateHourly || 0);
    const poolBurning = Number(colab.assignmentsCount || 0) > 0 || poolRate > 0.01;
    const poolOrphan = Number(colab.orphanCount || 0) > 0;

    const poolMetaHtml = cards.length
      ? `<span class="badge mono" data-tip="${poolBurning ? `${poolRate.toFixed(2)} CCU/h` : '当前空闲'}">${poolBal.toFixed(1)} CCU</span>`
      : '';

    const renderColabCard = (ca) => {
      const bal = Number(ca.currentBalance || 0);
      const allowance = Number(ca.monthlyAllowance || colab.monthlyAllowance || 2000);
      const rate = Number(ca.consumptionRateHourly || 0);
      const activeCount = Number(ca.assignmentsCount || 0);
      const orphanCount = Number(ca.orphanCount || 0);
      const burning = activeCount > 0 || rate > 0.01;
      const hasOrphan = orphanCount > 0;
      const email = ca.account || '';

      const checkedTime = ca.checkedAt ? new Date(ca.checkedAt * 1000).toLocaleTimeString(activeLocale(), { hour12: false }) : '--';
      const subMsg = ca.ok ? `${checkedTime} · 运行 ${activeCount} 台` : (ca.lastError || '需重新授权');

      let statusBadge = `<span class="badge pill ok" data-tip="${esc(subMsg)}"><i class="b-dot"></i>空闲</span>`;
      if (!ca.ok) {
        const label = ca.status === 'unauthenticated' ? '需重连' : ca.status === 'missing_cli' ? '待配置' : '异常';
        statusBadge = `<span class="badge pill ${ca.status === 'unauthenticated' ? 'warn' : 'err'}" data-tip="${esc(subMsg)}">${label}</span>`;
      } else if (hasOrphan) {
        statusBadge = `<span class="badge pill err" data-tip="${esc(subMsg)}"><i class="b-dot"></i>孤儿 ${orphanCount}</span>`;
      } else if (burning) {
        statusBadge = `<span class="badge pill warn" data-tip="${esc(subMsg)}"><i class="b-dot"></i>运行 ${activeCount || 1} · ${ca.activeMinutes || 0}m</span>`;
      }

      const pct = allowance > 0 ? Math.max(0, Math.min(100, (bal / allowance) * 100)) : 0;
      const fillCls = ca.ok ? (pct <= 10 ? 'danger' : pct <= 25 ? 'warn' : '') : '';

      const gpuPills = (ca.eligibleGpus || []).map((g) => `<span class="badge accent">${esc(g)}</span>`).join('');
      const tpuPills = (ca.eligibleTpus || []).map((t) => `<span class="badge">TPU ${esc(t)}</span>`).join('');

      const sessions = ca.sessions || [];
      const sessHTML = sessions.length
        ? `<div class="colab-sess">${sessions.map((s) => `
            <div class="colab-sess-item">
              <span><b>${s.orphan ? '孤儿实例' : esc(s.name || '节点')}</b> <span class="badge ${s.orphan ? 'err' : 'warn'}">${esc(s.accelerator || 'GPU')}</span></span>
              <span class="mono" style="color:var(--muted)">${esc(s.endpoint)}</span>
            </div>`).join('')}</div>`
        : '';

      const reloginBtn = (ca.source === 'oauth' || ca.status === 'unauthenticated')
        ? `<button type="button" class="text ghost" data-colab-act="relogin" data-email="${esc(email)}">重连</button>`
        : '';
      const nukeBtn = ca.ok
        ? `<button type="button" class="text ${burning || hasOrphan ? 'danger' : 'ghost'}" data-colab-act="nuke" data-email="${esc(email)}" data-active="${activeCount}" data-orphan="${orphanCount}">清场</button>`
        : '';
      const removeBtn = (ca.removable && email)
        ? `<button type="button" class="text ghost" data-colab-act="remove" data-email="${esc(email)}" data-source="${esc(ca.source || '')}">${ca.source === 'colab-safe' ? '隐藏' : '解绑'}</button>`
        : '';
      const hasActs = Boolean(reloginBtn || nukeBtn || removeBtn);
      const balTip = ca.ok ? `估值 ${fmtMoney(ca.estimatedValueUsd)} / 基准 ${Math.round(allowance)}` : '';
      const rateTip = !ca.ok ? '' : burning ? `${fmtMoney(ca.burnUsdPerHour)}/h${ca.hoursUntilEmpty > 0 ? ` · 约 ${ca.hoursUntilEmpty.toFixed(1)}h` : ''}` : '空闲';

      return `
        <article class="subscription-card is-online${hasOrphan ? ' orphan' : burning ? ' burning' : ''}">
          <div class="subscription-head">
            <b data-tip="${esc(email || 'Colab')}">${esc(email || 'Colab')}</b>
            <div class="subscription-head-right">
              ${statusBadge}
            </div>
          </div>
          <div class="colab-cols">
            <div class="colab-col"${balTip ? ` data-tip="${esc(balTip)}"` : ''}>
              <span class="k">余额</span>
              <span class="v">${ca.ok ? `${bal.toFixed(1)}` : '--'}</span>
              <div class="quota-track"><i class="${fillCls}" style="width:${pct}%"></i></div>
            </div>
            <div class="colab-col"${rateTip ? ` data-tip="${esc(rateTip)}"` : ''}>
              <span class="k">速率</span>
              <span class="v" style="${burning ? 'color:var(--amber)' : ''}">${ca.ok ? `${rate.toFixed(2)}/h` : '--'}</span>
            </div>
            <div class="colab-col">
              <span class="k">算力</span>
              <div class="colab-chips">${gpuPills || tpuPills || '<span class="mono" style="color:var(--muted)">--</span>'}</div>
            </div>
          </div>
          ${sessHTML}
          ${hasActs ? `<div class="subscription-foot"><span></span><div class="acts">${reloginBtn}${nukeBtn}${removeBtn}</div></div>` : ''}
        </article>`;
    };

    const bodyHTML = cards.length > 0
      ? cards.map(renderColabCard).join('')
      : `<div class="list">${renderEmptyState(
          '未绑定 Colab 账号',
          '',
          '<button type="button" class="text primary" data-colab-act="bind-menu">+ 绑定</button>',
        )}</div>`;

    host.innerHTML = `
      <div class="section-block">
        <div class="row-head">
          <div class="head-with-tip">
            <span class="label">Colab 算力</span>
            ${poolMetaHtml}
          </div>
          <div class="acts colab-head-tools">
            <button type="button" class="text ghost" data-colab-act="refresh">巡检</button>
            <button type="button" class="text" data-colab-act="bind-menu" id="btn-colab-bind">+ 绑定</button>
            ${(poolBurning || poolOrphan) ? `<button type="button" class="text danger-outline" data-colab-act="nuke" data-email="" data-active="${colab.assignmentsCount || 0}" data-orphan="${colab.orphanCount || 0}">清场</button>` : ''}
          </div>
        </div>
        <div class="subscription-usage${cards.length <= 1 ? ' single' : ''}">
          ${bodyHTML}
        </div>
      </div>
    `;
  }

  // ---- 视图 2：账单与趋势 ----
  async function loadTelemetry() {
    try {
      const qsStr = new URLSearchParams({
        preset: state.preset,
        mode: state.mode,
        instance: state.telInst,
        workspace: state.telWs || 'all',
      }).toString();
      const [res, hm] = await Promise.all([
        api('/api/telemetry?' + qsStr),
        api('/api/telemetry/heatmap?' + new URLSearchParams({ instance: state.telInst, mode: state.mode, weeks: '26' }).toString()).catch(() => null),
      ]);
      state.telemetry = res;
      if (hm && hm.ok) state.heatmap = hm;
      if (res.pricing) state.usdToCny = res.pricing.usdToCny || state.usdToCny;
      renderTelemetry();
      syncSegThumb($('telemetry-presets'), true);
    } catch (e) {
      showStatus('加载账单失败：' + humanizeError(e), 'err');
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
      <span style="font-size:12px;color:var(--tone-ink-muted)">点击任意调用或会话查看详情</span>
    `;
    el.hidden = false;
  }

  function renderTelemetry() {
    const data = state.telemetry;
    if (!data || !data.report) return;
    const rep = data.report;
    const sum = rep.summary || {};
    syncWorkspaceSelectOptions(rep.byWorkspace || []);

    const pLabel = localizePresetLabel(rep.presetLabel, state.preset);
    const gLabel = localizeGranularity(rep.granularity);
    state.defaultChartMeta = [pLabel, gLabel].filter(Boolean).join(' · ');
    const chartTipEl = $('chart-tooltip');
    if (chartTipEl) {
      chartTipEl.textContent = state.defaultChartMeta;
      chartTipEl.dataset.tip = `扫描耗时 ${(rep.scanMs || 0).toFixed(1)}ms`;
    }

    const TEL_ICONS = {
      card: '<svg class="kpi-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="2" y="5" width="20" height="14" rx="2"/><path d="M2 10h20"/></svg>',
      layers: '<svg class="kpi-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 2 2 7l10 5 10-5-10-5Z"/><path d="m2 17 10 5 10-5"/><path d="m2 12 10 5 10-5"/></svg>',
      zap: '<svg class="kpi-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polygon points="13 2 3 14 12 14 11 22 21 10 12 10 13 2"/></svg>',
      gauge: '<svg class="kpi-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m12 14 4-4"/><path d="M3.34 19a10 10 0 1 1 17.32 0"/></svg>',
    };

    $('tel-kpis').innerHTML = `
      <div class="kpi" data-tip="共 ${sum.calls || 0} 次调用${sum.imageCalls ? ` · ${sum.imageCalls} 次生图` : ''}">
        <div class="kpi-head"><span class="kpi-label">${esc(pLabel)}消费</span>${TEL_ICONS.card}</div>
        <div class="kpi-val"><b>${fmtMoney(sum.totalUsd)}</b></div>
        <span class="kpi-sub">${(sum.calls || 0).toLocaleString()} 次调用</span>
      </div>
      <div class="kpi" data-tip="输入 ${fmtTokens(sum.inputTokens)} · 输出 ${fmtTokens(sum.outputTokens)}">
        <div class="kpi-head"><span class="kpi-label">总 Tokens</span>${TEL_ICONS.layers}</div>
        <div class="kpi-val"><b>${fmtTokens(sum.totalTokens)}</b></div>
        <span class="kpi-sub">入 ${fmtTokens(sum.inputTokens)} · 出 ${fmtTokens(sum.outputTokens)}</span>
      </div>
      <div class="kpi" data-tip="读取 ${fmtTokens(sum.cacheTokens)} · 已省 ${fmtMoney(sum.savedByCacheUsd)}">
        <div class="kpi-head"><span class="kpi-label">缓存命中</span>${TEL_ICONS.zap}</div>
        <div class="kpi-val"><b>${(sum.cacheHitRate || 0).toFixed(1)}%</b></div>
        <span class="kpi-sub">省 ${fmtMoney(sum.savedByCacheUsd)}</span>
      </div>
      <div class="kpi" data-tip="${fmtTokens(rep.burnRate15m?.tokensPerMin)}/m · ${rep.burnRate15m?.calls15m || 0} 次调用">
        <div class="kpi-head"><span class="kpi-label">15m 速率</span>${TEL_ICONS.gauge}</div>
        <div class="kpi-val"><b>${fmtMoney(rep.burnRate15m?.usdPerHour)}/h</b></div>
        <span class="kpi-sub">${fmtTokens(rep.burnRate15m?.tokensPerMin)}/m</span>
      </div>
    `;

    renderTelemetryHealthStrip(sum);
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
          const subParts = [
            `${w.sessions || 0} 会话`,
            w.subagentCalls ? `含子代理 ${w.subagentCalls} 次` : '',
            `缓存 ${(w.cacheRate || 0).toFixed(0)}%`,
            w.topModel || '',
          ].filter(Boolean).join(' · ');
          const wTip = [w.workspace || '未关联工作区', `${w.calls || 0} 次调用`, `已省 ${fmtMoney(w.savedUsd)}`].join(' · ');
          return `
            <div class="row stat clickable${isActive ? ' is-active' : ''}" data-ws-filter="${esc(val)}" data-tip-title="${esc(dispName)}" data-tip="${esc(wTip)}">
              <div class="who">
                <div class="name">${esc(dispName)}</div>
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
        <td class="clip" data-tip="${esc(rc.account || rc.instanceId)}">${esc(rc.account || rc.instanceId)}</td>
        <td class="clip" data-tip="${esc([rc.title || rc.cascadeId || '未命名', rc.workspace || ''].filter(Boolean).join(' · '))}">${esc(rc.title || rc.cascadeId || '未命名')}</td>
        <td class="clip">${esc(rc.modelName)}</td>
        <td class="num">${fmtTokens(rc.inputTokens)}</td>
        <td class="num">${fmtTokens(rc.cacheTokens)}</td>
        <td class="num">${fmtTokens(rc.outputTokens)}</td>
        <td class="num mono">${rc.tps > 0 ? `${rc.tps.toFixed(1)}` : '--'}${rc.ttftMs > 0 ? ` · ${fmtMsShort(rc.ttftMs)}` : ''}</td>
        <td class="num" style="color:var(--green);font-weight:500">${fmtMoney(rc.usd)}</td>
      </tr>
    `).join('') : '<tr><td colspan="9" style="padding:26px 12px;color:var(--muted);text-align:center">暂无调用记录</td></tr>';
    syncActiveTipAfterRender();
  }

  function renderHeatmapCard(hm) {
    const card = $('tel-heatmap-card');
    const host = $('tel-heatmap-host');
    if (!card || !host) return;
    const days = hm?.days || [];
    if (!days.length) {
      card.hidden = true;
      return;
    }
    card.hidden = false;
    let cols = '';
    for (let i = 0; i < days.length; i += 7) {
      const colDays = days.slice(i, i + 7);
      cols += `<div class="hm-col-7">${colDays.map((d) => {
        const tip = `${d.date} · ${d.calls} 次调用 · ${fmtTokens(d.tokens)} tok · ${fmtMoney(d.costUsd)}`;
        return `<span class="hm-dot" data-l="${d.level || 0}" data-tip="${esc(tip)}"></span>`;
      }).join('')}</div>`;
    }
    host.innerHTML = cols;
    host.onmouseover = (e) => {
      const cell = e.target.closest?.('.hm-dot[data-tip]');
      if (cell && $('hm-tooltip')) $('hm-tooltip').textContent = cell.getAttribute('data-tip') || '';
    };
    host.onmouseleave = () => {
      if ($('hm-tooltip')) $('hm-tooltip').textContent = '';
    };
  }

  function renderTrendSVG(trend) {
    const host = $('tel-chart-host');
    const pop = $('chart-hover-pop');
    if (pop) pop.hidden = true;
    if (!trend.length) {
      host.innerHTML = renderEmptyState('暂无趋势数据', '可切换顶部时间区间（如「近7天」或「本月」）查看用量分布');
      return;
    }

    const availW = Math.max(320, (host.clientWidth || 640));
    const maxTok = Math.max(1, ...trend.map((b) => (b.inputTokens || 0) + (b.cacheTokens || 0) + (b.outputTokens || 0)));
    const H = 186;
    const padL = 62;
    const padR = 12;
    const padB = 24;
    const padT = 10;
    const chartH = H - padB - padT;
    const plotW = Math.max(220, availW - padL - padR);
    const n = trend.length;
    const minSlot = n > 24 ? 14 : 24;
    const innerW = Math.max(plotW, n * minSlot);
    const W = padL + innerW + padR;
    const slotW = innerW / Math.max(1, n);
    const barW = Math.max(9, Math.min(36, Math.round(slotW * 0.56)));

    const gridYs = [
      { y: padT, lbl: fmtTokens(maxTok) },
      { y: padT + chartH * 0.5, lbl: fmtTokens(maxTok * 0.5) },
      { y: padT + chartH, lbl: '0' },
    ];
    const gridHtml = gridYs.map((g, idx) => `
      <line x1="${padL}" y1="${g.y.toFixed(1)}" x2="${W - padR}" y2="${g.y.toFixed(1)}" stroke="${idx === 2 ? 'var(--tone-border)' : 'var(--tone-border-subtle)'}" stroke-width="1"></line>
      <text x="${padL - 8}" y="${(g.y + 3.5).toFixed(1)}" text-anchor="end" font-size="10.5" font-family="var(--tone-font-sans)" fill="var(--tone-ink-faint)" style="font-variant-numeric:tabular-nums">${esc(g.lbl)}</text>
    `).join('');

    const clipDefs = [];
    const bars = trend.map((b, i) => {
      const slotX = padL + i * slotW;
      const x = slotX + (slotW - barW) / 2;
      const tot = (b.inputTokens || 0) + (b.cacheTokens || 0) + (b.outputTokens || 0);
      const rawCache = Math.round(((b.cacheTokens || 0) / maxTok) * chartH);
      const rawIn = Math.round(((b.inputTokens || 0) / maxTok) * chartH);
      const rawOut = Math.round(((b.outputTokens || 0) / maxTok) * chartH);
      const hCache = (b.cacheTokens || 0) > 0 ? Math.max(2, rawCache) : 0;
      const hIn = (b.inputTokens || 0) > 0 ? Math.max(2, rawIn) : 0;
      const hOut = (b.outputTokens || 0) > 0 ? Math.max(2, rawOut) : 0;
      const totalH = Math.min(chartH, hCache + hIn + hOut);
      const scale = (hCache + hIn + hOut) > chartH ? chartH / (hCache + hIn + hOut) : 1;
      const sCache = hCache * scale;
      const sIn = hIn * scale;
      const sOut = hOut * scale;
      const yBase = H - padB;
      const yTop = yBase - totalH;
      const yCache = yBase - sCache;
      const yIn = yCache - sIn;
      const yOut = yIn - sOut;
      const clipId = `tb-clip-${i}`;
      if (totalH > 0) {
        clipDefs.push(`<clipPath id="${clipId}"><rect x="${x.toFixed(1)}" y="${yTop.toFixed(1)}" width="${barW}" height="${(totalH + 6).toFixed(1)}" rx="4"></rect></clipPath>`);
      }
      const maxLabels = availW < 420 ? 6 : 12;
      const showLbl = n <= maxLabels || i % Math.ceil(n / maxLabels) === 0;
      return `
        <g class="tbar" data-tbar-idx="${i}" data-x="${(x + barW / 2).toFixed(1)}">
          <rect x="${slotX.toFixed(1)}" y="${padT}" width="${slotW.toFixed(1)}" height="${chartH}" rx="4" fill="transparent"></rect>
          ${tot > 0 ? `
          <g clip-path="url(#${clipId})">
            <rect x="${x.toFixed(1)}" y="${yCache.toFixed(1)}" width="${barW}" height="${sCache.toFixed(1)}" fill="var(--c3)"></rect>
            <rect x="${x.toFixed(1)}" y="${yIn.toFixed(1)}" width="${barW}" height="${sIn.toFixed(1)}" fill="var(--c2)"></rect>
            <rect x="${x.toFixed(1)}" y="${yOut.toFixed(1)}" width="${barW}" height="${sOut.toFixed(1)}" fill="var(--c4)"></rect>
          </g>` : ''}
          ${showLbl ? `<text x="${(x + barW / 2).toFixed(1)}" y="${H - 6}" text-anchor="middle" font-size="10.5" font-family="var(--tone-font-sans)" fill="var(--tone-ink-faint)" style="font-variant-numeric:tabular-nums">${esc(b.label)}</text>` : ''}
        </g>`;
    }).join('');

    host.innerHTML = `<svg viewBox="0 0 ${W} ${H}" width="${W}" height="${H}" style="display:block;min-width:100%"><defs>${clipDefs.join('')}</defs>${gridHtml}${bars}</svg>`;

    const showBarTip = (g) => {
      const idx = Number(g.dataset.tbarIdx);
      const b = trend[idx];
      if (!b) return;
      const tot = (b.inputTokens || 0) + (b.cacheTokens || 0) + (b.outputTokens || 0);
      $('chart-tooltip').textContent = `${b.label} · ${b.calls || 0} 次调用 · ${fmtMoney(b.totalUsd)} · 共 ${fmtTokens(tot)}`;
      if (!pop) return;
      pop.innerHTML = `
        <div class="chart-pop-head">
          <span>${esc(b.label)}（${b.calls || 0} 次调用）</span>
          <em>${fmtMoney(b.totalUsd)}</em>
        </div>
        <div class="chart-pop-row"><span><i style="background:var(--c3)"></i>缓存命中</span><b>${fmtTokens(b.cacheTokens)}</b></div>
        <div class="chart-pop-row"><span><i style="background:var(--c2)"></i>输入</span><b>${fmtTokens(b.inputTokens)}</b></div>
        <div class="chart-pop-row"><span><i style="background:var(--c4)"></i>输出</span><b>${fmtTokens(b.outputTokens)}</b></div>
      `;
      pop.hidden = false;
      const stageW = host.parentElement ? host.parentElement.clientWidth : availW;
      const popW = pop.offsetWidth || 184;
      const barCenter = Number(g.dataset.x || 0) - (host.scrollLeft || 0);
      const left = Math.max(6, Math.min(stageW - popW - 6, Math.round(barCenter - popW / 2)));
      pop.style.left = left + 'px';
    };

    host.querySelectorAll('.tbar').forEach((g) => {
      g.addEventListener('mouseenter', () => showBarTip(g));
      g.addEventListener('click', () => showBarTip(g));
    });
    host.addEventListener('mouseleave', () => {
      if (pop) pop.hidden = true;
      $('chart-tooltip').textContent = state.defaultChartMeta;
    });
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
  const MIN_SSE_REFRESH_MS = 1200;
  const VISIBLE_STALE_MS = 15000;

  function isPageHidden() {
    return Boolean(document.hidden || document.documentElement.classList.contains('magpie-out-of-sight'));
  }

  async function loadSessions() {
    if (sessionsInFlight) return sessionsInFlight;
    const run = (async () => {
      try {
        const q = $('session-search-input').value.trim();
        const data = await api('/api/sessions?' + new URLSearchParams({
          q,
          instance: state.searchInst,
          workspace: state.searchWs || 'all',
          limit: '30',
        }).toString());
        lastSessionsFetchAt = Date.now();
        pendingSessionsRefresh = false;
        state.sessions = data;
        const wsFromHits = (data.hits || [])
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
            <div class="name">${esc(s.title || s.conversationId || '活跃会话')}</div>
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
    }).join('') : `<div class="list" style="grid-column:1/-1">${renderEmptyState('暂无活跃上下文')}</div>`;

    const hits = data.hits || [];
    const hasQuery = $('session-search-input').value.trim().length > 0;
    $('session-hits').innerHTML = hits.length ? hits.map((h, idx) => {
      const hitTip = `${h.workspace || '无工作区'} · ${h.stepCount || 0} 步${h.modifiedAt ? ` · ${h.modifiedAt}` : ''}`;
      return `
        <div class="row clickable" data-hit-idx="${idx}" data-tip="${esc(hitTip)}">
          <div class="who">
            <div class="name">${esc(h.title || h.cascadeId || '未命名')}</div>
            ${hasQuery && h.snippet ? `<div class="sub hit-snippet">${esc(h.snippet)}</div>` : ''}
          </div>
          <span class="badge">${esc(h.account || h.instanceId)}</span>
        </div>`;
    }).join('') : renderEmptyState(hasQuery ? '未找到匹配会话' : '暂无历史会话');
    syncActiveTipAfterRender();
  }

  // ---- 视图 4：体检与窗口注入 ----
  async function loadDoctor() {
    try {
      state.doctor = await api('/api/doctor');
      renderDoctor();
    } catch (e) {
      showStatus('执行体检失败：' + humanizeError(e), 'err');
    }
  }

  function renderDoctor() {
    const rep = state.doctor;
    if (!rep) return;
    const verParts = [`版本 ${rep.mainVersion || '--'}`];
    if (rep.ideVersion) verParts.push(`内核 ${rep.ideVersion}`);
    const warnErr = (rep.warnCount || 0) + (rep.errorCount || 0);
    const total = (rep.okCount || 0) + warnErr;
    const docVerEl = $('doctor-versions-sub');
    if (docVerEl) {
      docVerEl.textContent = `${rep.mainVersion || '--'} · ${rep.okCount || 0}/${total}`;
      docVerEl.dataset.tip = verParts.join(' · ');
    }

    const docGrid = $('doctor-grid');
    const openDocs = new Set(
      Array.from(docGrid.querySelectorAll('details.doc-item[open][data-doc-key]'))
        .map((d) => d.dataset.docKey),
    );
    const statusTextMap = { ok: '正常', warn: '警告', error: '异常' };
    docGrid.innerHTML = (rep.checks || []).length ? (rep.checks || []).map((c) => {
      const cls = c.status === 'ok' ? 'ok' : c.status === 'error' ? 'err' : 'warn';
      const label = statusTextMap[c.status] || '提示';
      const detailText = [c.summary, c.detail].filter(Boolean).join(' · ');
      const docKey = String(c.id || c.title || '');
      return `
        <details class="doc-item" data-doc-key="${esc(docKey)}"${openDocs.has(docKey) ? ' open' : ''}>
          <summary class="row">
            <span class="ci-dot ${cls}"></span>
            <div class="who"><div class="name">${esc(c.title)}</div></div>
            <span class="badge pill ${cls}">${label}</span>
          </summary>
          ${detailText ? `<div class="doc-detail">${esc(detailText)}</div>` : ''}
        </details>`;
    }).join('') : renderEmptyState('暂无体检项');

    const targets = state.overview?.cdpTargets || [];
    const zhEnabled = !!state.overview?.cdpZhEnabled;
    const missingCDP = (state.overview?.instances || []).filter((inst) => inst.running && !inst.cdpPort);
    const targetRows = targets.map((t, idx) => `
      <tr class="clickable" data-cdp-idx="${idx}">
        <td class="mono">${esc(t.instanceId)}</td>
        <td class="mono">${t.port}</td>
        <td class="clip" data-tip="${esc(t.title)}">${esc(t.title || '客户端窗口')}</td>
        <td>${t.zhInjected ? '<span class="badge pill ok">已加载</span>' : zhEnabled ? '<span class="badge pill warn">待注入</span>' : '<span class="badge pill">未开启</span>'}</td>
        <td>${t.hudActive ? '<span class="badge pill ok">已就绪</span>' : '<span class="badge pill">未挂载</span>'}</td>
        <td class="num">
          <button type="button" class="text ${t.lastError ? 'danger' : 'ghost'}" data-cdp-idx="${idx}" style="height:24px;padding:0 8px;font-size:12px">
            ${t.lastError ? '异常' : '详情'}
          </button>
        </td>
      </tr>
    `);
    const missingRows = missingCDP.map((inst) => {
      const hint = inst.readOnlyLifecycle
        ? '退出客户端 (⌘Q) 后通过 agymate launch 或 Antigravity (AgyMate).app 启动即可开启 CDP'
        : '停止并重新启动该隔离实例即可自动附加 --remote-debugging-port=0';
      return `
      <tr>
        <td class="mono">${esc(inst.id)}</td>
        <td class="mono" style="color:var(--muted)">—</td>
        <td class="clip" data-tip="${esc(hint)}">${esc(inst.label || inst.id)}</td>
        <td><span class="badge pill warn" data-tip="${esc(hint)}">未开 CDP</span></td>
        <td><span class="badge pill warn" data-tip="${esc(hint)}">未开 CDP</span></td>
        <td class="num"><span class="badge" data-tip="${esc(hint)}">需重启</span></td>
      </tr>
    `;
    });
    const allCdpRows = targetRows.concat(missingRows);
    $('cdp-table-body').innerHTML = allCdpRows.length
      ? allCdpRows.join('')
      : '<tr><td colspan="6" style="padding:26px 12px;color:var(--muted);text-align:center">暂无 CDP 注入窗口</td></tr>';
    syncActiveTipAfterRender();
  }

  // ---- 视图 5：本地缓存管理 ----
  async function loadCache() {
    try {
      const keep = Number($('cache-keep-input').value || 20);
      state.cache = await api(`/api/cache?keep=${keep}`);
      renderCache();
    } catch (e) {
      showStatus('扫描缓存失败：' + humanizeError(e), 'err');
    }
  }

  function getFilteredCacheItems(allItems) {
    return (allItems || []).filter((it) => {
      if (state.cacheInst === 'all') return true;
      if (state.cacheInst.startsWith('acct:')) {
        const target = state.cacheInst.slice(5).toLowerCase();
        return (it.account || '').toLowerCase() === target;
      }
      return it.instanceId === state.cacheInst;
    });
  }

  function renderCache() {
    const sum = state.cache;
    if (!sum) return;
    $('cache-kpis').innerHTML = `
      <div class="kpi"><div class="kpi-head"><span class="kpi-label">总占用</span><svg class="kpi-ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><ellipse cx="8" cy="4" rx="5.25" ry="2"/><path d="M2.75 4v8c0 1.1 2.35 2 5.25 2s5.25-.9 5.25-2V4"/><path d="M2.75 8c0 1.1 2.35 2 5.25 2s5.25-.9 5.25-2"/></svg></div><div class="kpi-val"><b>${fmtBytes(sum.totalBytes)}</b></div></div>
      <div class="kpi"><div class="kpi-head"><span class="kpi-label">可释放</span><svg class="kpi-ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2.75 4.5h10.5M6 4.5V3a.75.75 0 0 1 .75-.75h2.5A.75.75 0 0 1 10 3v1.5M4.25 4.5l.6 8.1a1.25 1.25 0 0 0 1.25 1.15h3.8a1.25 1.25 0 0 0 1.25-1.15l.6-8.1"/></svg></div><div class="kpi-val"><b style="color:var(--accent)">${fmtBytes(sum.reclaimableBytes)}</b></div></div>
      <div class="kpi"><div class="kpi-head"><span class="kpi-label">保留条数</span><svg class="kpi-ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M8 2.25 13 4.2v3.7c0 3.15-2.1 5.15-5 5.85-2.9-.7-5-2.7-5-5.85V4.2L8 2.25Z"/></svg></div><div class="kpi-val"><b>${sum.keepCount}</b></div></div>
      <div class="kpi"><div class="kpi-head"><span class="kpi-label">已扫描</span><svg class="kpi-ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2.5 5.5V4a1.5 1.5 0 0 1 1.5-1.5h1.5M10.5 2.5H12A1.5 1.5 0 0 1 13.5 4v1.5M13.5 10.5V12a1.5 1.5 0 0 1-1.5 1.5h-1.5M5.5 13.5H4A1.5 1.5 0 0 1 2.5 12v-1.5M4.5 8h7"/></svg></div><div class="kpi-val"><b>${(sum.items || []).length}</b></div></div>
    `;

    const items = getFilteredCacheItems(sum.items).slice(0, 120);
    $('cache-body').innerHTML = items.length ? items.map((it) => `
      <tr>
        <td class="clip" data-tip="${esc(it.instanceId)}">${esc(it.account || it.instanceId)}</td>
        <td class="clip" data-tip="${esc(it.uuid)}">${esc(it.title || it.uuid)}</td>
        <td class="num">${fmtBytes(it.brainBytes)}</td>
        <td class="num">${fmtBytes(it.convBytes)}</td>
        <td class="num"><b>${fmtBytes(it.totalBytes)}</b></td>
        <td>${it.protected ? '<span class="badge pill ok">保留</span>' : '<span class="badge pill warn">可清理</span>'}</td>
      </tr>
    `).join('') : '<tr><td colspan="6" style="padding:26px 12px;color:var(--muted);text-align:center">暂无缓存记录</td></tr>';
    syncActiveTipAfterRender();
  }

  // ---- 视图 6：系统设置 ----
  async function loadConfig(notifyLoaded = false) {
    try {
      const cfg = await api('/api/config?masked=1');
      state.config = cfg;
      state.cfgLang = cfg.language || 'auto';
      if (window.AgyI18n && cfg.language && cfg.language !== 'auto') {
        window.AgyI18n.setPreference(cfg.language, { persist: false });
      }
      setSwitch('cfg-cdp-enabled', !!cfg.cdp?.enabled);
      setSwitch('cfg-cdp-zh', !!cfg.cdp?.zhInject);
      setSwitch('cfg-cdp-hud', !!cfg.cdp?.windowHud);
      state.cdpPos = cfg.cdp?.hudPosition || 'top-right';
      $('cfg-cdp-path').value = cfg.cdp?.zhScriptPath || '';
      $('cfg-cdp-insts').value = (cfg.cdp?.hudInstances || []).join(',');

      setSwitch('cfg-tg-enabled', !!cfg.telegram?.enabled);
      $('cfg-tg-token').value = cfg.telegram?.botToken || '';
      $('cfg-tg-chatid').value = cfg.telegram?.chatId || '';
      $('cfg-tg-mindur').value = cfg.telegram?.notifyMinDurationSec ?? 60;
      $('cfg-tg-stuck').value = cfg.telegram?.notifyOnStuckSec ?? 45;
      setSwitch('cfg-tg-stop', !!cfg.telegram?.notifyOnStop);
      setSwitch('cfg-tg-err', !!cfg.telegram?.notifyOnError);
      setSwitch('cfg-tg-lowq', !!cfg.telegram?.notifyLowQuota);
      setSwitch('cfg-tg-refill', cfg.telegram?.notifyQuotaRefill !== false);

      setSwitch('cfg-wh-enabled', !!cfg.webhook?.enabled);
      if ($('cfg-wh-url')) $('cfg-wh-url').value = cfg.webhook?.url || '';
      state.cfgWhFormat = cfg.webhook?.format || 'auto';
      if ($('cfg-wh-secret')) $('cfg-wh-secret').value = cfg.webhook?.secret || '';

      state.cfgPriceMode = cfg.pricing?.mode || 'std';
      state.cfgPriceCur = cfg.pricing?.currency || 'USD';
      $('cfg-price-rate').value = cfg.pricing?.usdToCny ?? 7.20;
      $('cfg-price-sub').value = cfg.pricing?.ultraMonthlyUsd ?? 0;
      $('cfg-warn-quota').value = cfg.quotaWarnPct ?? 20;
      $('cfg-warn-ctx').value = cfg.contextWarnPct ?? 80;

      setSwitch('cfg-colab-enabled', !!cfg.colab?.enabled);
      $('cfg-colab-poll').value = cfg.colab?.pollIntervalSec ?? 60;
      $('cfg-colab-allowance').value = cfg.colab?.monthlyAllowance ?? 2000;
      $('cfg-colab-warnmin').value = cfg.colab?.warnActiveMinutes ?? 30;
      $('cfg-colab-lowccu').value = cfg.colab?.lowBalanceCcu ?? 200;
      $('cfg-colab-cli').value = cfg.colab?.cliPath || '';
      syncAllSelectLabels();
      if (notifyLoaded) showStatus('已重新读取当前配置', 'ok');
    } catch (e) {
      showStatus('读取配置失败：' + humanizeError(e), 'err');
    }
  }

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
    }, delay);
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
  function render100DotGridHTML(groups, maxTok) {
    if (!Array.isArray(groups) || !groups.length || !maxTok) return '';
    const colors = {
      system: 'var(--c7)',
      custom: 'var(--c6)',
      user: 'var(--c2)',
      agent: 'var(--c1)',
      tool: 'var(--c4)',
    };
    const buckets = { system: 0, custom: 0, user: 0, agent: 0, tool: 0 };
    for (const g of groups) {
      const key = String(g.key || '').toLowerCase();
      const name = String(g.name || '').toLowerCase();
      const tok = Number(g.numTokens || 0);
      if (key === 'mcp' || key === 'skills' || key === 'rules' || key === 'subagents' || key === 'workflows' || key === 'plugins' || /mcp|技能|规则|子代理|插件/i.test(name)) buckets.custom += tok;
      else if (key === 'user' || key === 'chat' || /用户输入|对话/i.test(name)) buckets.user += tok;
      else if (key === 'agent' || key === 'thinking' || /模型|思考/i.test(name)) buckets.agent += tok;
      else if (key === 'tool_output' || /工具结果|工具输出/i.test(name)) buckets.tool += tok;
      else buckets.system += tok;
    }
    const order = [
      ['system', '系统与工具'],
      ['custom', '规则/技能/MCP'],
      ['user', '用户与对话'],
      ['agent', '模型与思考'],
      ['tool', '工具输出'],
    ];
    let counts = order.map(([k]) => (buckets[k] > 0 ? Math.max(1, Math.floor((buckets[k] / maxTok) * 100)) : 0));
    const sum = counts.reduce((a, b) => a + b, 0);
    if (sum > 100) counts = counts.map((c) => Math.floor((c * 100) / sum));
    const free = Math.max(0, 100 - counts.reduce((a, b) => a + b, 0));
    let html = '<div class="dot-grid-100">';
    counts.forEach((n, idx) => {
      const [k, label] = order[idx];
      for (let i = 0; i < n; i++) html += `<span class="dg-dot" style="background:${colors[k]}" data-tip="${esc(label)}: ${fmtTokens(buckets[k])}"></span>`;
    });
    for (let i = 0; i < free; i++) html += '<span class="dg-dot" data-tip="空闲"></span>';
    html += '</div>';
    return html;
  }

  // 原始 transcript 被客户端修剪后，正文仍留在 conversation_summaries.db 的
  // conversations_fts 索引里。这里按分块顺序还原成可读对话稿。
  function renderRestoredTranscriptHTML(detail) {
    if (!detail?.restored) return '';
    const chunks = detail.restoredChunks || [];
    if (!chunks.length) {
      return '<div style="font-size:11.5px;color:var(--muted);padding:6px 0">该会话正文未进入全文索引，仅保留标题与元数据。</div>';
    }
    const blocks = chunks.map((c) => `
      ${c.user ? `<div style="margin:6px 0;padding:8px 10px;border-radius:8px;background:color-mix(in srgb, var(--accent) 7%, transparent);border:1px solid color-mix(in srgb, var(--accent) 18%, transparent)">
        <div style="font-size:10.5px;color:var(--muted);margin-bottom:3px">用户 · 分块 ${c.index}</div>
        <pre style="margin:0;white-space:pre-wrap;word-break:break-word;font-family:inherit;font-size:12px;line-height:1.55">${esc(c.user)}</pre>
      </div>` : ''}
      ${c.agent ? `<div style="margin:6px 0;padding:8px 10px;border-radius:8px;background:color-mix(in srgb, var(--fg) 4%, transparent);border:1px solid color-mix(in srgb, var(--fg) 10%, transparent)">
        <div style="font-size:10.5px;color:var(--muted);margin-bottom:3px">助手 · 分块 ${c.index}</div>
        <pre style="margin:0;white-space:pre-wrap;word-break:break-word;font-family:inherit;font-size:12px;line-height:1.55">${esc(c.agent)}</pre>
      </div>` : ''}
    `).join('');
    return `<div class="dtl-section-title">已从全文索引还原（原始 transcript 已不在本地 · ${chunks.length} 个分块）</div>
      <div style="max-height:360px;overflow:auto;padding-right:4px">${blocks}</div>`;
  }

  function localizeBustReason(reason) {
    switch (String(reason || '').toLowerCase()) {
      case 'model_switch': return '切换模型';
      case 'idle_ttl': return '缓存超时过期';
      case 'compaction': return '上下文压缩';
      case 'prefix_change': return '系统前缀变动';
      default: return reason || '缓存失效';
    }
  }

  function localizeCompactAdvice(reason) {
    switch (String(reason || '').toLowerCase()) {
      case 'cache_drop': return '最近轮次出现缓存命中断崖，建议尽快执行 /compact 止损。';
      case 'high_usage': return '当前上下文体量偏高，建议执行 /compact 释放窗口并降低每轮边际费用。';
      case 'long_uncompacted': return '连续多轮未压缩且上下文较长，建议执行 /compact 保持响应轻盈。';
      default: return '建议适时执行 /compact 保持上下文轻盈。';
    }
  }

  function renderForensicsHTML(detail) {
    const f = detail?.forensics;
    if (!f) return '';
    const gradeMap = {
      healthy: ['健康', 'ok'],
      watch: ['关注', 'warn'],
      critical: ['偏高', 'err'],
    };
    const [gradeLabel, gradeCls] = gradeMap[f.healthGrade] || gradeMap.healthy;
    const topTools = Array.isArray(f.topTools) ? f.topTools.slice(0, 5) : [];
    const maxToolTok = Math.max(1, ...topTools.map((tl) => tl.totalTokens || 0));
    const toolsSection = topTools.length ? `
      <div>
        <div class="dtl-section-title" style="margin-top:2px">最吃上下文的工具排行</div>
        <div class="forensics-tools">
          ${topTools.map((tl) => {
            const w = Math.max(4, Math.round(((tl.totalTokens || 0) / maxToolTok) * 100));
            return `
              <div class="ftool-row" title="${esc(tl.sample || tl.name)}">
                <span class="mono clip" style="color:var(--fg)">${esc(tl.name)} ×${tl.calls || 0}</span>
                <span class="ftool-bar"><i style="width:${w}%"></i></span>
                <span class="mono" style="text-align:right;color:var(--muted)">${fmtTokens(tl.totalTokens)}</span>
              </div>`;
          }).join('')}
        </div>
      </div>` : '';

    return `
      <div class="forensics-card">
        <div class="forensics-head">
          <span class="dtl-section-title" style="margin:0">上下文法医诊断</span>
          <span class="badge pill ${gradeCls}">${gradeLabel}</span>
        </div>
        <div class="forensics-metrics">
          <div class="forensics-metric">
            <span class="k">峰值上下文</span>
            <span class="v">${fmtTokens(f.peakPromptTokens)}</span>
          </div>
          <div class="forensics-metric">
            <span class="k">膨胀拐点</span>
            <span class="v${f.spikeCount > 0 ? ' warn' : ''}">${f.spikeCount || 0} 次</span>
          </div>
          <div class="forensics-metric">
            <span class="k">缓存断崖</span>
            <span class="v${f.cacheBustCount > 0 ? ' err' : ''}">${f.cacheBustCount || 0} 次</span>
          </div>
          <div class="forensics-metric">
            <span class="k">估算缓存浪费</span>
            <span class="v${f.estimatedWastedUsd >= 0.05 ? ' err' : ''}">${fmtMoney(f.estimatedWastedUsd || 0)}</span>
          </div>
        </div>
        ${f.compactRecommended ? `<div class="forensics-advice">${esc(localizeCompactAdvice(f.compactReason))}</div>` : ''}
        ${toolsSection}
      </div>`;
  }

  function renderExportToolbarHTML(cascadeId, instId) {
    if (!cascadeId) return '';
    return `
      <div class="export-toolbar" data-exp-cid="${esc(cascadeId)}" data-exp-inst="${esc(instId || 'all')}">
        <div class="export-toolbar-left">
          <label class="redact-toggle">
            <input type="checkbox" data-exp-redact="1" checked>
            <span>脱敏路径与密钥</span>
          </label>
        </div>
        <div class="export-toolbar-right">
          <button type="button" class="text" data-exp-act="digest">精简 Markdown</button>
          <button type="button" class="text" data-exp-act="full">完整 Markdown</button>
          <button type="button" class="text primary" data-exp-act="handoff">复制交接简报</button>
        </div>
      </div>`;
  }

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

  function renderTurnCurveAndListHTML(detail, maxTok) {
    const exportBar = renderExportToolbarHTML(detail?.cascadeId, detail?.instanceId);
    const restoredHtml = renderRestoredTranscriptHTML(detail);
    if (restoredHtml) return exportBar + restoredHtml;
    const turns = detail?.turns || [];
    if (!turns.length) return exportBar;
    const forensicsHtml = renderForensicsHTML(detail);
    const W = 440;
    const H = 92;
    const padL = 6;
    const padR = 8;
    const padT = 8;
    const padB = 16;
    const maxY = Math.max(maxTok ? maxTok * 0.25 : 0, ...turns.map((t) => t.promptTokens || 0), 1000);
    const pts = turns.map((t, i) => {
      const x = padL + (i / Math.max(1, turns.length - 1)) * (W - padL - padR);
      const y = padT + (H - padT - padB) - (Math.min(maxY, t.promptTokens || 0) / maxY) * (H - padT - padB);
      return { x, y, t };
    });
    const poly = pts.map((p) => `${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ');
    const area = `${padL},${H - padB} ${poly} ${pts[pts.length - 1].x.toFixed(1)},${H - padB}`;
    const markers = pts.filter((p) => p.t.compacted).map((p) => `<line x1="${p.x.toFixed(1)}" y1="${padT}" x2="${p.x.toFixed(1)}" y2="${H - padB}" stroke="var(--tone-ai)" stroke-dasharray="3 2" stroke-width="1"></line>`).join('');
    const dots = pts.map((p) => {
      const isBust = p.t.cacheBust && p.t.cacheBustReason !== 'compaction';
      const fill = isBust ? 'var(--tone-danger)' : p.t.compacted ? 'var(--tone-ai)' : p.t.spike ? 'var(--tone-warning)' : 'var(--accent)';
      const r = (isBust || p.t.spike) ? 3.2 : 2.1;
      const flags = [
        p.t.spike ? `膨胀 +${fmtTokens(p.t.contextDelta)}` : '',
        isBust ? `缓存断崖(${localizeBustReason(p.t.cacheBustReason)})` : '',
        p.t.compacted ? '已压缩' : '',
      ].filter(Boolean).join(' · ');
      return `<circle cx="${p.x.toFixed(1)}" cy="${p.y.toFixed(1)}" r="${r}" fill="${fill}"><title>Turn #${p.t.turn} · ${fmtTokens(p.t.promptTokens)}${p.t.tps ? ` · ${p.t.tps} t/s` : ''}${flags ? ` · ${flags}` : ''}</title></circle>`;
    }).join('');
    const curveHtml = turns.length >= 2 ? `
      <div class="dtl-section-title">上下文增长曲线（轮次 × Prompt）</div>
      <div class="curve-box">
        <svg viewBox="0 0 ${W} ${H}">
          ${markers}
          <polygon points="${area}" fill="color-mix(in srgb, var(--accent) 16%, transparent)"></polygon>
          <polyline fill="none" stroke="var(--accent)" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" points="${poly}"></polyline>
          ${dots}
          <text x="${padL}" y="${H - 3}" font-size="9.5" fill="var(--muted)">Turn ${turns[0].turn}</text>
          <text x="${W - padR}" y="${H - 3}" font-size="9.5" text-anchor="end" fill="var(--muted)">Turn ${turns[turns.length - 1].turn} · 均速 ${detail.avgTps || '--'} t/s · 峰值 ${detail.peakTps || '--'} t/s</text>
        </svg>
      </div>` : '';

    const spikeCnt = turns.filter((t) => t.spike).length;
    const bustCnt = turns.filter((t) => t.cacheBust && t.cacheBustReason !== 'compaction').length;
    const cmpCnt = turns.filter((t) => t.compacted).length;
    const filterBar = (spikeCnt + bustCnt + cmpCnt > 0) ? `
      <div class="turn-filter-bar" role="group" aria-label="轮次筛选">
        <button type="button" class="turn-pill on" data-turn-filter="all">全部 (${turns.length})</button>
        ${spikeCnt > 0 ? `<button type="button" class="turn-pill" data-turn-filter="spike">膨胀拐点 (${spikeCnt})</button>` : ''}
        ${bustCnt > 0 ? `<button type="button" class="turn-pill" data-turn-filter="bust">缓存断崖 (${bustCnt})</button>` : ''}
        ${cmpCnt > 0 ? `<button type="button" class="turn-pill" data-turn-filter="compact">压缩点 (${cmpCnt})</button>` : ''}
      </div>` : '';

    const listHtml = `
      <div class="dtl-section-title">每轮调用与速度审计（共 ${turns.length} 轮）</div>
      ${filterBar}
      <div class="turn-acc-list">
        ${turns.slice().reverse().slice(0, 24).map((t) => {
          const delta = t.contextDelta > 0 ? `+${fmtTokens(t.contextDelta)}` : (t.contextDelta < 0 ? fmtTokens(t.contextDelta) : '0');
          const isBust = t.cacheBust && t.cacheBustReason !== 'compaction';
          const tagsHtml = [
            t.spike ? '<span class="turn-tag spike">膨胀</span>' : '',
            isBust ? `<span class="turn-tag bust">断崖 · ${esc(localizeBustReason(t.cacheBustReason))}</span>` : '',
            t.compacted ? '<span class="turn-tag compact">压缩</span>' : '',
          ].filter(Boolean).join('');
          const toolsHtml = (t.tools || []).map((tl) => `<div style="display:flex;justify-content:space-between;gap:8px;font-size:11px;color:var(--muted)"><span class="mono" style="color:var(--fg)">${esc(tl.name)}</span><span style="flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${esc(tl.summary || '')}</span><span class="mono">${tl.tokens ? fmtTokens(tl.tokens) : ''}</span></div>`).join('');
          return `
            <details class="turn-acc" data-t-spike="${t.spike ? '1' : '0'}" data-t-bust="${isBust ? '1' : '0'}" data-t-compact="${t.compacted ? '1' : '0'}">
              <summary>
                <span class="mono" style="color:var(--muted)">#${t.turn}</span>
                <span style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${esc(t.userSnippet || t.modelName || '模型生成')}${tagsHtml}</span>
                <span class="mono" style="color:${t.spike ? 'var(--tone-warning-ink)' : 'var(--muted)'}">${esc(delta)}</span>
                <span class="mono" style="color:var(--accent);font-weight:600">${t.tps > 0 ? `${t.tps.toFixed(1)} t/s` : '--'}</span>
                <span class="mono" style="color:var(--muted)">${fmtMsShort(t.ttftMs)}</span>
              </summary>
              <div class="t-body">
                <div style="display:flex;justify-content:space-between;flex-wrap:wrap;gap:6px;color:var(--muted)">
                  <span>输入/缓存：<b style="color:var(--fg)">${fmtTokens(t.inputTokens)} / ${fmtTokens(t.cacheTokens)}</b>（命中 ${Math.round(t.cacheHitPct || 0)}%）</span>
                  <span>输出(思/答)：<b style="color:var(--fg)">${fmtTokens(t.thinkingTokens)} / ${fmtTokens(t.responseTokens)}</b></span>
                  <span>TTFT/流式：<b style="color:var(--fg)">${fmtMsShort(t.ttftMs)} / ${fmtMsShort(t.streamMs)}</b></span>
                  <span>费用：<b style="color:var(--green)">${fmtMoney(t.costUsd)}</b>${t.wastedUsd >= 0.01 ? ` · 浪费 <b style="color:var(--tone-danger)">${fmtMoney(t.wastedUsd)}</b>` : ''}</span>
                </div>
                ${toolsHtml}
              </div>
            </details>`;
        }).join('')}
      </div>`;
    return exportBar + forensicsHtml + curveHtml + listHtml;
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
        <div id="dtl-turns-slot"><div style="font-size:11.5px;color:var(--muted);padding:4px 0">加载中…</div></div>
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
          slot.innerHTML = renderTurnCurveAndListHTML(res.detail, res.context?.maxContextTokens || maxTok) || '<div style="font-size:11px;color:var(--muted)">暂无多轮记录</div>';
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
        <div id="dtl-hit-turns-slot"><div style="font-size:11.5px;color:var(--muted);padding:4px 0">加载中…</div></div>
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

  function showCDPTargetDetailModal(t) {
    if (!t) return;
    const hasErr = !!t.lastError;
    openDetailModal({
      title: '窗口注入诊断详情',
      sub: `实例 ${t.instanceId} · 调试端口 ${t.port}`,
      tone: hasErr ? 'danger' : 'ok',
      bodyHtml: `
        <div class="dtl-grid">
          <div class="dtl-row"><span class="dtl-k">窗口标题</span><span class="dtl-val">${esc(t.title || '客户端窗口')}</span></div>
          <div class="dtl-row"><span class="dtl-k">所属实例</span><span class="dtl-val mono">${esc(t.instanceId)}</span></div>
          <div class="dtl-row"><span class="dtl-k">远程端口</span><span class="dtl-val mono">${t.port}</span></div>
          <div class="dtl-row"><span class="dtl-k">监控浮窗</span><span class="dtl-val">${t.hudActive ? '已挂载就绪' : '未挂载'}</span></div>
          <div class="dtl-row"><span class="dtl-k">中文汉化</span><span class="dtl-val">${t.zhInjected ? '已成功注入' : '未注入'}</span></div>
        </div>
        ${hasErr ? `
          <div class="dtl-codebox" style="border-color:color-mix(in srgb, var(--red) 35%, var(--line))">
            <div class="dtl-codebox-head">
              <span style="color:var(--red)">最近异常信息</span>
              <button type="button" class="text" data-copy-text="${esc(t.lastError)}" data-copy-label="异常信息">复制</button>
            </div>
            <code style="color:var(--red)">${esc(t.lastError)}</code>
          </div>` : ''}
        ${t.url ? `
          <div class="dtl-codebox">
            <div class="dtl-codebox-head">
              <span>宿主页面地址</span>
              <button type="button" class="text" data-copy-text="${esc(t.url)}" data-copy-label="页面地址">复制</button>
            </div>
            <code>${esc(t.url)}</code>
          </div>` : ''}
      `,
      actions: [
        {
          label: '立即重新注入',
          cls: 'primary',
          closeOnDone: true,
          onClick: async () => {
            const res = await syncCDPNow();
            if (state.overview) state.overview.cdpTargets = res.targets;
            renderDoctor();
            showStatus(`窗口浮窗已同步（共 ${(res.targets || []).length} 个窗口）`, 'ok');
          },
        },
      ],
    });
  }

  async function syncCDPNow() {
    try {
      return await api('/api/cdp/sync', { method: 'POST', body: '{}' });
    } catch {
      return api('/api/cdp/inject-now', { method: 'POST', body: '{}' });
    }
  }

  // ---- ⌘K 快速跳转 ----
  let qfItems = [];
  let qfFocusIdx = 0;

  function buildQuickFindItems(rawQuery) {
    const q = String(rawQuery || '').trim().toLowerCase();
    const groups = [];
    const views = [
      { id: 'overview', label: '总览', meta: '视图', run: () => switchView('overview') },
      { id: 'telemetry', label: '账单', meta: '视图', run: () => switchView('telemetry') },
      { id: 'sessions', label: '会话', meta: '视图', run: () => switchView('sessions') },
      { id: 'doctor', label: '体检', meta: '视图', run: () => switchView('doctor') },
      { id: 'storage', label: '缓存', meta: '视图', run: () => switchView('storage') },
      { id: 'settings', label: '设置', meta: '视图', run: () => switchView('settings') },
    ].filter((it) => !q || it.label.toLowerCase().includes(q) || it.id.includes(q));
    if (views.length) groups.push({ title: '页面', items: views });

    const accts = (state.overview?.accounts || [])
      .map((a) => ({
        label: a.displayName || a.email || a.key,
        meta: (a.onlineCount || 0) > 0 ? '在线 · 账单' : '离线 · 账单',
        run: () => {
          state.telInst = a.key;
          syncFieldLabel('tel-inst-filter');
          switchView('telemetry');
        },
      }))
      .filter((it) => !q || it.label.toLowerCase().includes(q));
    if (accts.length) groups.push({ title: '账号', items: accts });

    const actions = [
      { label: '新建实例', meta: '操作', run: () => openCreateModal() },
      { label: '同步窗口浮窗', meta: '操作', run: () => $('btn-cdp-now')?.click() },
      { label: '刷新数据', meta: '操作', run: () => loadOverview(true) },
      { label: '切换深浅外观', meta: '外观', run: () => $('btn-theme')?.click() },
      { label: '切换中 / EN 语言', meta: '语言', run: () => $('btn-lang')?.click() },
    ].filter((it) => !q || it.label.toLowerCase().includes(q));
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

  // ---- 全局交互事件绑定 ----
  function wireEvents() {
    document.querySelectorAll('#main-nav .opt, #mobile-nav .mnav-btn').forEach((btn) => {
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

    // 设置页分组切换
    document.querySelectorAll('#settings-nav .settings-tab[data-stab]').forEach((btn) => {
      btn.addEventListener('click', () => {
        const target = btn.dataset.stab;
        document.querySelectorAll('#settings-nav .settings-tab').forEach((t) => {
          const on = t.dataset.stab === target;
          t.classList.toggle('on', on);
          t.setAttribute('aria-selected', on ? 'true' : 'false');
        });
        document.querySelectorAll('#settings-form .settings-pane[data-spane]').forEach((p) => {
          p.hidden = p.dataset.spane !== target;
        });
      });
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
        state.currency = btn.dataset.currency;
        state.curOverridden = true;
        syncCurrencyButtons();
        renderOverview();
        renderTelemetry();
      });
    });

    $('btn-refresh').addEventListener('click', () => loadOverview(true));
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
    $('btn-open-create-top').addEventListener('click', openCreateModal);
    $('btn-open-create').addEventListener('click', openCreateModal);
    $('cp-close-btn').addEventListener('click', closeCreateModal);
    $('cp-cancel-btn').addEventListener('click', closeCreateModal);

    $('cfm-close-btn').addEventListener('click', () => closeModal($('confirm-modal')));
    $('cfm-cancel-btn').addEventListener('click', () => closeModal($('confirm-modal')));
    $('cfm-ok-btn').addEventListener('click', () => {
      if (activeConfirmAction) activeConfirmAction();
    });

    $('dtl-close-btn').addEventListener('click', () => closeModal($('detail-modal')));

    // 点击遮罩关闭模态框
    ['create-modal', 'confirm-modal', 'detail-modal', 'quick-find-modal'].forEach((mid) => {
      const mEl = $(mid);
      if (!mEl) return;
      mEl.addEventListener('click', (e) => {
        if (e.target === mEl && !modalBusy) closeModal(mEl);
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
        if (target !== activeTipTarget) showTip(target);
      } else if (activeTipTarget) {
        hideTip(false);
      }
    });
    document.addEventListener('mouseout', (e) => {
      if (!activeTipTarget) return;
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
        if (activeTipTarget === helpBtn && !$('tip-host').hidden) {
          hideTip(true);
        } else {
          showTip(helpBtn, true);
        }
        return;
      }

      if (activeTipTarget && !e.target.closest('[data-tip]')) {
        hideTip(true);
      }

      const copyBtn = e.target.closest('button[data-copy-text]');
      if (copyBtn) {
        e.stopPropagation();
        const ok = await copyText(copyBtn.dataset.copyText, copyBtn.dataset.copyLabel || '内容');
        if (ok) {
          const orig = copyBtn.textContent;
          copyBtn.textContent = '已复制';
          setTimeout(() => { if (copyBtn.isConnected) copyBtn.textContent = orig; }, 1600);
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

      const bindMenuBtn = e.target.closest('button[data-colab-act="bind-menu"]');
      if (bindMenuBtn) {
        e.stopPropagation();
        openColabBindPop(bindMenuBtn);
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

      const hitRow = e.target.closest('[data-hit-idx]');
      if (hitRow && !e.target.closest('button')) {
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

      // Colab 云算力操作
      const colabBtn = e.target.closest('button[data-colab-act]');
      if (colabBtn) {
        const cact = colabBtn.dataset.colabAct;
        const email = colabBtn.dataset.email || '';
        if (cact === 'relogin') {
          colabBtn.disabled = true;
          try {
            await triggerColabLogin(email);
          } finally {
            colabBtn.disabled = false;
          }
          return;
        }
        if (cact === 'refresh') {
          colabBtn.disabled = true;
          try {
            const snap = await api('/api/colab?refresh=1');
            if (state.overview) {
              state.overview.colab = snap;
              state.overview.colabAccounts = snap.accounts || [];
              renderOverview();
            } else {
              await loadOverview(false);
            }
            showStatus('云算力状态已更新', 'ok');
          } catch (err) {
            showStatus('巡检失败：' + humanizeError(err), 'err');
          } finally {
            colabBtn.disabled = false;
          }
          return;
        }
        if (cact === 'nuke') {
          const activeCnt = Number(colabBtn.dataset.active || 0);
          const orphanCnt = Number(colabBtn.dataset.orphan || 0);
          const isAll = !email;
          openConfirmModal({
            title: isAll ? '全池清场' : '终止云端实例',
            sub: isAll ? '全部已绑定账号' : email,
            desc: '将终止所有运行中与孤儿虚拟机，未保存的内存数据将丢失。',
            tone: 'danger',
            danger: true,
            okLabel: '确认清场',
            busyLabel: '清场中…',
            meta: [
              { k: '范围', v: isAll ? '全部账号' : email },
              { k: '运行中', v: `${activeCnt} 台`, cls: activeCnt > 0 ? 'warn' : '' },
              { k: '孤儿', v: `${orphanCnt} 台`, cls: orphanCnt > 0 ? 'danger' : '' },
            ],
            onConfirm: async () => {
              const res = await api('/api/colab/nuke', { method: 'POST', body: JSON.stringify({ account: email }) });
              if (state.overview && res.colab) {
                state.overview.colab = res.colab;
                state.overview.colabAccounts = res.colab.accounts || [];
                renderOverview();
              } else {
                await loadOverview(false);
              }
              showStatus(`已终止 ${res.nuke?.terminatedCount || 0} 台虚拟机`, 'ok');
            },
          });
          return;
        }
        if (cact === 'remove') {
          const isKeychain = colabBtn.dataset.source === 'colab-safe';
          openConfirmModal({
            title: isKeychain ? '隐藏账号' : '解绑账号',
            sub: email,
            desc: isKeychain ? '隐藏该钥匙串账号的 Colab 卡片。' : '移除本地授权凭据，后续可重新绑定。',
            tone: isKeychain ? 'warn' : 'danger',
            danger: !isKeychain,
            okLabel: isKeychain ? '隐藏' : '解绑',
            busyLabel: '处理中…',
            meta: [
              { k: '账号', v: email },
              { k: '来源', v: isKeychain ? '钥匙串' : '网页授权' },
            ],
            onConfirm: async () => {
              const res = await api('/api/colab/accounts/remove', { method: 'POST', body: JSON.stringify({ email }) });
              if (state.overview && res.colab) {
                state.overview.colab = res.colab;
                state.overview.colabAccounts = res.colab.accounts || [];
                renderOverview();
              } else {
                await loadOverview(false);
              }
              showStatus(`${res.removed ? '已解绑' : '已隐藏'} ${email}`, 'ok');
            },
          });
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
            setTimeout(() => loadOverview(true), 600);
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
            : '将优雅退出并重新打开该窗口以启用悬浮窗与中文汉化，不会影响其他实例窗口与登录态。',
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
            setTimeout(() => loadOverview(true), 1600);
            setTimeout(() => loadOverview(true), 4200);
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
            setTimeout(() => loadOverview(true), 300);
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
          setTimeout(() => loadOverview(true), 1200);
        } else if (act === 'heal') {
          await api(`/api/instances/${encodeURIComponent(id)}/heal`, { method: 'POST', body: '{}' });
          showStatus(`实例 ${id} 自愈修复完成`, 'ok');
          flashEl(card);
          setTimeout(() => loadOverview(true), 400);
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
      const popHost = $('pop-host');
      if (popHost && !popHost.hidden && activePopOptions.length > 0) {
        if (e.key === 'Escape') {
          e.preventDefault();
          closePop(true);
          return;
        }
        if (e.key === 'ArrowDown') {
          e.preventDefault();
          activePopFocusIdx = (activePopFocusIdx + 1) % activePopOptions.length;
          updatePopFocusVisual();
          return;
        }
        if (e.key === 'ArrowUp') {
          e.preventDefault();
          activePopFocusIdx = (activePopFocusIdx - 1 + activePopOptions.length) % activePopOptions.length;
          updatePopFocusVisual();
          return;
        }
        if (e.key === 'Home') {
          e.preventDefault();
          activePopFocusIdx = 0;
          updatePopFocusVisual();
          return;
        }
        if (e.key === 'End') {
          e.preventDefault();
          activePopFocusIdx = activePopOptions.length - 1;
          updatePopFocusVisual();
          return;
        }
        if (e.key === 'Enter' || e.key === ' ') {
          if (activePopFocusIdx >= 0 && activePopFocusIdx < activePopOptions.length) {
            e.preventDefault();
            const picked = activePopOptions[activePopFocusIdx];
            const cb = activePopOnPick;
            closePop(true);
            if (picked && cb) cb(picked);
            return;
          }
        }
      }

      if (modalStack.length > 0) {
        const topModal = modalStack[modalStack.length - 1].el;
        if (e.key === 'Escape') {
          e.preventDefault();
          if (!modalBusy) closeModal(topModal);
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

    $('btn-export-csv').addEventListener('click', async () => {
      const btn = $('btn-export-csv');
      btn.disabled = true;
      try {
        const res = await api('/api/telemetry/save-csv', {
          method: 'POST',
          body: JSON.stringify({
            preset: state.preset,
            mode: state.mode,
            instance: state.telInst,
            workspace: state.telWs || 'all',
          }),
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

    // Tone UI (TN-BRAND-111, v12.0) 账单分享卡片模态框
    const buildRecapSVG = () => {
      const rep = state.telemetry?.report || {};
      const sum = rep.summary || {};
      const roi = rep.monthRoi || {};
      const dark = state.recapTheme === 'dark';
      const hideProj = !!state.recapRedact;
      const en = isEnglishUI();

      const bg = dark ? '#09090b' : '#ffffff';
      const cardBg = dark ? '#121215' : '#ffffff';
      const recessed = dark ? '#242429' : '#f4f4f5';
      const border = dark ? 'rgba(255,255,255,0.1)' : 'rgba(9,9,11,0.095)';
      const ink = dark ? '#fafafa' : '#09090b';
      const inkSub = dark ? '#d4d4d8' : '#3f3f46';
      const inkMuted = dark ? '#a1a1aa' : '#52525b';
      const accent = dark ? '#4099ff' : '#0b7fff';
      const success = dark ? '#6ee7b7' : '#15803d';
      const fontSans = 'Geist, -apple-system, BlinkMacSystemFont, PingFang SC, HarmonyOS Sans SC, sans-serif';
      const fontMono = 'Geist Mono, ui-monospace, SFMono-Regular, Menlo, monospace';
      const heat = dark
        ? ['#242429', 'rgba(64,153,255,0.22)', 'rgba(64,153,255,0.46)', 'rgba(64,153,255,0.72)', '#4099ff']
        : ['#f4f4f5', '#dbeafe', '#93c5fd', '#3b82f6', '#0b7fff'];

      const W = 800;
      const H = 460;
      const pLabelRaw = localizePresetLabel(rep.presetLabel, state.preset);
      const pLabel = en && window.AgyI18n?.t ? window.AgyI18n.t(pLabelRaw) : pLabelRaw;
      const titleTxt = en ? 'Antigravity Usage Recap' : 'Antigravity 用量复盘';
      const subTxt = `${pLabel} · ${en ? 'Local Read-Only Telemetry' : '100% 本地只读遥测'}`;

      const roiTxt = roi.subUsd > 0 && roi.roiMultiple > 0
        ? `${roi.roiMultiple.toFixed(1)}×`
        : fmtMoney(roi.allMonthUsd || sum.totalUsd || 0);
      const roiLbl = roi.subUsd > 0
        ? (en ? 'Monthly ROI' : '本月回本倍率')
        : (en ? 'This Month' : '本月累计');

      const kpis = [
        { k: en ? 'Equivalent Value' : `${pLabel}等效费用`, v: fmtMoney(sum.totalUsd || 0), sub: `${(sum.calls || 0).toLocaleString()} ${en ? 'calls' : '次调用'}`, accent: ink },
        { k: en ? 'Saved by Cache' : '缓存省下', v: fmtMoney(sum.savedByCacheUsd || 0), sub: `${(sum.cacheHitRate || 0).toFixed(1)}% ${en ? 'hit rate' : '命中率'}`, accent: success },
        { k: en ? 'Total Tokens' : '总 Tokens', v: fmtTokens(sum.totalTokens || 0), sub: `${fmtTokens(sum.inputTokens || 0)} in · ${fmtTokens(sum.outputTokens || 0)} out`, accent: ink },
        { k: roiLbl, v: roiTxt, sub: roi.subUsd > 0 ? `${fmtMoney(roi.allMonthUsd || 0)} / ${fmtMoney(roi.subUsd)}` : (en ? 'All accounts' : '月度汇总'), accent },
      ];

      const kpiCards = kpis.map((item, idx) => {
        const x = 36 + idx * 184;
        return `
          <rect x="${x}" y="96" width="172" height="92" rx="12" fill="${cardBg}" stroke="${border}" stroke-width="1"/>
          <text x="${x + 14}" y="118" font-family="${fontSans}" font-size="11" font-weight="500" fill="${inkMuted}">${esc(item.k)}</text>
          <text x="${x + 14}" y="152" font-family="${fontSans}" font-size="24" font-weight="600" letter-spacing="-0.025em" fill="${item.accent}">${esc(item.v)}</text>
          <text x="${x + 14}" y="174" font-family="${fontSans}" font-size="11" fill="${inkSub}">${esc(item.sub)}</text>`;
      }).join('');

      const days = (state.heatmap?.days || []).slice(-182);
      let hmCells = '';
      const cellSize = 10;
      const cellGap = 3;
      const hmX0 = 36;
      const hmY0 = 228;
      for (let i = 0; i < days.length; i++) {
        const col = Math.floor(i / 7);
        const row = i % 7;
        const lv = Math.max(0, Math.min(4, Number(days[i].level || 0)));
        hmCells += `<rect x="${hmX0 + col * (cellSize + cellGap)}" y="${hmY0 + row * (cellSize + cellGap)}" width="${cellSize}" height="${cellSize}" rx="2.5" fill="${heat[lv]}"/>`;
      }

      const topModels = (rep.byModel || []).slice(0, 3);
      const modelRows = topModels.map((m, idx) => {
        const y = 236 + idx * 34;
        const pct = Math.max(4, Math.min(100, Math.round(m.sharePct || 0)));
        const name = (m.modelName || '--').slice(0, 26);
        return `
          <text x="412" y="${y}" font-family="${fontSans}" font-size="11.5" font-weight="500" fill="${ink}">${esc(name)}</text>
          <text x="762" y="${y}" text-anchor="end" font-family="${fontMono}" font-size="11.5" fill="${inkSub}">${esc(fmtMoney(m.totalUsd || 0))}</text>
          <rect x="412" y="${y + 7}" width="350" height="5" rx="2.5" fill="${recessed}"/>
          <rect x="412" y="${y + 7}" width="${Math.round(350 * pct / 100)}" height="5" rx="2.5" fill="${idx === 0 ? accent : ink}"/>`;
      }).join('');

      const topProj = (!hideProj ? (rep.byWorkspace || []).filter((w) => w.workspace).slice(0, 3) : []);
      const projLine = topProj.length
        ? `${en ? 'Top Projects' : '活跃项目'}: ${topProj.map((w) => `${w.name} (${fmtMoney(w.totalUsd || 0)})`).join(' · ')}`
        : (en ? 'Privacy-safe summary · No account emails or local paths included' : '隐私脱敏摘要 · 不含账号邮箱与本机路径');

      return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${W} ${H}" width="${W}" height="${H}">
        <rect width="${W}" height="${H}" rx="16" fill="${bg}" stroke="${border}" stroke-width="1"/>
        <rect x="36" y="30" width="28" height="28" rx="8" fill="${ink}"/>
        <g transform="translate(38, 32)" stroke="${bg}" stroke-width="2" stroke-linecap="round">
          <line x1="12" y1="3" x2="12" y2="7.5"/>
          <line x1="12" y1="16.5" x2="12" y2="21"/>
          <line x1="4.2" y1="7.5" x2="8.1" y2="9.75"/>
          <line x1="15.9" y1="14.25" x2="19.8" y2="16.5"/>
          <line x1="19.8" y1="7.5" x2="15.9" y2="9.75"/>
          <line x1="8.1" y1="14.25" x2="4.2" y2="16.5"/>
          <circle cx="12" cy="12" r="1.65" fill="${accent}" stroke="none"/>
        </g>
        <text x="74" y="48" font-family="${fontSans}" font-size="20" font-weight="600" letter-spacing="-0.025em" fill="${ink}">${esc(titleTxt)}</text>
        <text x="74" y="68" font-family="${fontSans}" font-size="12" fill="${inkMuted}">${esc(subTxt)}</text>
        <text x="764" y="48" text-anchor="end" font-family="${fontSans}" font-size="14" font-weight="600" letter-spacing="-0.015em" fill="${inkSub}">AgyMate</text>
        <text x="764" y="66" text-anchor="end" font-family="${fontMono}" font-size="11" fill="${inkMuted}">${esc(new Date().toISOString().slice(0, 10))}</text>
        ${kpiCards}
        <text x="36" y="216" font-family="${fontSans}" font-size="11.5" font-weight="600" fill="${inkMuted}">${en ? '26-WEEK ACTIVITY' : '26 周活跃热力'}</text>
        ${hmCells || `<text x="36" y="264" font-family="${fontSans}" font-size="12" fill="${inkMuted}">${en ? 'No activity data yet' : '暂无热力数据'}</text>`}
        <text x="412" y="216" font-family="${fontSans}" font-size="11.5" font-weight="600" fill="${inkMuted}">${en ? 'TOP MODELS' : '主力模型'}</text>
        ${modelRows || `<text x="412" y="252" font-family="${fontSans}" font-size="12" fill="${inkMuted}">${en ? 'No model usage in this period' : '当前区间暂无模型记录'}</text>`}
        <line x1="36" y1="398" x2="764" y2="398" stroke="${border}" stroke-width="1"/>
        <text x="36" y="426" font-family="${fontSans}" font-size="11.5" fill="${inkSub}">${esc(projLine.slice(0, 86))}</text>
        <text x="764" y="426" text-anchor="end" font-family="${fontMono}" font-size="11" fill="${inkMuted}">github.com/realchendahuang/AgyMate</text>
      </svg>`;
    };

    const renderRecapPreview = () => {
      const host = $('recap-preview');
      if (!host) return;
      host.innerHTML = buildRecapSVG();
    };

    const svgToPngBlob = (svgStr) => new Promise((resolve, reject) => {
      const svgBlob = new Blob([svgStr], { type: 'image/svg+xml;charset=utf-8' });
      const url = URL.createObjectURL(svgBlob);
      const img = new Image();
      img.onload = () => {
        try {
          const canvas = document.createElement('canvas');
          canvas.width = 1600;
          canvas.height = 920;
          const ctx = canvas.getContext('2d');
          ctx.scale(2, 2);
          ctx.drawImage(img, 0, 0, 800, 460);
          URL.revokeObjectURL(url);
          canvas.toBlob((blob) => (blob ? resolve(blob) : reject(new Error('PNG encode failed'))), 'image/png');
        } catch (err) {
          URL.revokeObjectURL(url);
          reject(err);
        }
      };
      img.onerror = (err) => {
        URL.revokeObjectURL(url);
        reject(err);
      };
      img.src = url;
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
    $('recap-modal')?.addEventListener('click', (e) => {
      if (e.target === $('recap-modal')) closeModal($('recap-modal'));
    });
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

    // 会话检索提交
    $('session-search-form').addEventListener('submit', (e) => {
      e.preventDefault();
      loadSessions();
    });

    // 体检页操作
    $('btn-doctor-fix').addEventListener('click', async () => {
      const btn = $('btn-doctor-fix');
      btn.disabled = true;
      showStatus('正在执行安全修复…', 'busy');
      try {
        const res = await api('/api/doctor/fix', { method: 'POST', body: '{}' });
        state.doctor = res.doctor;
        renderDoctor();
        const fixedList = res.fix?.fixed || [];
        showStatus(fixedList.length ? `修复完成：${fixedList.join('、')}` : '环境检查无异常，无需变更', 'ok');
      } catch (e) {
        showStatus('修复失败：' + humanizeError(e), 'err');
      } finally {
        btn.disabled = false;
      }
    });

    $('btn-doctor-cdp').addEventListener('click', async () => {
      const btn = $('btn-doctor-cdp');
      btn.disabled = true;
      try {
        const res = await syncCDPNow();
        if (state.overview) state.overview.cdpTargets = res.targets;
        renderDoctor();
        showStatus(`窗口浮窗重注完成（共 ${(res.targets || []).length} 个窗口）`, 'ok');
      } catch (e) {
        showStatus('重注浮窗失败：' + humanizeError(e), 'err');
      } finally {
        btn.disabled = false;
      }
    });

    // 本地缓存扫描与中文确认清理弹窗
    $('btn-cache-scan').addEventListener('click', async () => {
      await loadCache();
      showStatus('缓存目录扫描完成', 'ok');
    });

    $('btn-cache-clean').addEventListener('click', async () => {
      const keepCount = Math.max(1, Number($('cache-keep-input').value || 20));
      if (!state.cache || state.cache.keepCount !== keepCount) {
        await loadCache();
      }
      const sum = state.cache;
      const filtered = getFilteredCacheItems(sum?.items || []);
      const reclaimable = filtered.filter((it) => !it.protected);
      if (reclaimable.length === 0) {
        showStatus('暂无可清理的缓存', 'ok', 3000);
        return;
      }
      const estBytes = reclaimable.reduce((acc, it) => acc + Number(it.totalBytes || 0), 0);
      const scopeOpt = SELECT_DEFS['cache-inst-filter'].options.find((o) => o.value === state.cacheInst);
      const scopeLabel = (scopeOpt?.label || '全部账号').trim();

      openConfirmModal({
        title: '清理历史缓存',
        sub: scopeLabel,
        desc: '保留活跃及最近会话，仅移除早期闲置缓存，清理后不可恢复。',
        tone: 'danger',
        danger: true,
        okLabel: '清理',
        busyLabel: '清理中…',
        meta: [
          { k: '范围', v: scopeLabel },
          { k: '保留', v: `最近 ${keepCount} 条` },
          { k: '将清理', v: `${reclaimable.length} 条`, cls: 'warn' },
          { k: '释放空间', v: fmtBytes(estBytes), cls: 'danger' },
        ],
        onConfirm: async () => {
          const res = await api('/api/cache/clean', {
            method: 'POST',
            body: JSON.stringify({ keepCount, instance: state.cacheInst }),
          });
          state.cache = res.scan;
          renderCache();
          showStatus(`清理完成 · 已移除 ${res.cleaned?.deletedCount || 0} 条缓存，释放 ${fmtBytes(res.cleaned?.freedBytes || 0)}`, 'ok', 4000);
        },
      });
    });

    // 系统设置页测试推送与保存
    $('btn-tg-test').addEventListener('click', async () => {
      const btn = $('btn-tg-test');
      btn.disabled = true;
      try {
        await api('/api/notify/test', {
          method: 'POST',
          body: JSON.stringify({
            channel: 'telegram',
            botToken: $('cfg-tg-token').value.trim(),
            chatId: $('cfg-tg-chatid').value.trim(),
          }),
        });
        showStatus('测试通知已发送，请检查接收会话', 'ok');
      } catch (e) {
        showStatus('发送测试通知失败：' + humanizeError(e), 'err');
      } finally {
        btn.disabled = false;
      }
    });

    $('btn-wh-test')?.addEventListener('click', async () => {
      const btn = $('btn-wh-test');
      btn.disabled = true;
      try {
        await api('/api/notify/test', {
          method: 'POST',
          body: JSON.stringify({
            channel: 'webhook',
            webhookUrl: $('cfg-wh-url').value.trim(),
            webhookFormat: state.cfgWhFormat || 'auto',
            webhookSecret: $('cfg-wh-secret').value.trim(),
          }),
        });
        showStatus('Webhook 测试推送已发送', 'ok');
      } catch (e) {
        showStatus('Webhook 测试失败：' + humanizeError(e), 'err');
      } finally {
        btn.disabled = false;
      }
    });

    $('btn-cfg-reset')?.addEventListener('click', () => loadConfig(true));

    $('settings-form').addEventListener('submit', async (e) => {
      e.preventDefault();
      const saveBtn = $('btn-cfg-save');
      setBtnBusy(saveBtn, true, '保存中…');
      const base = state.config || {};
      const next = {
        ...base,
        language: state.cfgLang || 'auto',
        contextWarnPct: Number($('cfg-warn-ctx').value || 80),
        quotaWarnPct: Number($('cfg-warn-quota').value || 20),
        cdp: {
          enabled: getSwitch('cfg-cdp-enabled'),
          zhInject: getSwitch('cfg-cdp-zh'),
          windowHud: getSwitch('cfg-cdp-hud'),
          hudPosition: state.cdpPos || 'top-right',
          zhScriptPath: $('cfg-cdp-path').value.trim(),
          hudInstances: $('cfg-cdp-insts').value.split(',').map((s) => s.trim()).filter(Boolean),
        },
        telegram: {
          enabled: getSwitch('cfg-tg-enabled'),
          botToken: $('cfg-tg-token').value.trim(),
          chatId: $('cfg-tg-chatid').value.trim(),
          notifyOnStop: getSwitch('cfg-tg-stop'),
          notifyOnError: getSwitch('cfg-tg-err'),
          notifyMinDurationSec: Number($('cfg-tg-mindur').value || 60),
          notifyOnStuckSec: Number($('cfg-tg-stuck').value || 45),
          notifyLowQuota: getSwitch('cfg-tg-lowq'),
          notifyQuotaRefill: getSwitch('cfg-tg-refill'),
        },
        webhook: {
          enabled: getSwitch('cfg-wh-enabled'),
          url: $('cfg-wh-url')?.value.trim() || '',
          format: state.cfgWhFormat || 'auto',
          secret: $('cfg-wh-secret')?.value.trim() || '',
        },
        pricing: {
          mode: state.cfgPriceMode,
          currency: state.cfgPriceCur,
          usdToCny: Number($('cfg-price-rate').value || 7.20),
          ultraMonthlyUsd: $('cfg-price-sub').value.trim() === '' ? 0 : Math.max(0, Number($('cfg-price-sub').value)),
        },
        paths: base.paths || {},
        colab: {
          enabled: getSwitch('cfg-colab-enabled'),
          cliPath: $('cfg-colab-cli').value.trim(),
          pollIntervalSec: Number($('cfg-colab-poll').value || 60),
          monthlyAllowance: Number($('cfg-colab-allowance').value || 2000),
          warnActiveMinutes: Number($('cfg-colab-warnmin').value || 30),
          lowBalanceCcu: Number($('cfg-colab-lowccu').value ?? 200),
        },
      };
      try {
        state.config = await api('/api/config', { method: 'PUT', body: JSON.stringify(next) });
        if (window.AgyI18n) {
          window.AgyI18n.setPreference(next.language || 'auto', { persist: true });
        }
        showStatus('系统设置已保存生效', 'ok');
        document.querySelectorAll('#view-settings .list').forEach(flashEl);
        loadOverview(false);
      } catch (err) {
        showStatus('保存设置失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(saveBtn, false);
      }
    });

    // 新建隔离实例模态框提交（带防重复提交与内联中文错误反馈）
    $('create-profile-form').addEventListener('submit', async (e) => {
      e.preventDefault();
      if (modalBusy) return;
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

      modalBusy = true;
      cancelBtn.disabled = true;
      closeBtn.disabled = true;
      setBtnBusy(submitBtn, true, '正在创建…');
      try {
        await api('/api/profiles/create', { method: 'POST', body: JSON.stringify(body) });
        modalBusy = false;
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
        modalBusy = false;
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
        if (sseRefreshTimer) {
          clearTimeout(sseRefreshTimer);
          sseRefreshTimer = null;
        }
        return;
      }
      flushPendingOnVisible(false);
    });
  }

  initThemeAndBridge();
  syncAllSelectLabels();
  wireEvents();
  requestAnimationFrame(() => syncAllSegs(true));
  connectSSE();
  loadOverview(false);
  const initialRoute = parseHashRoute();
  if (initialRoute) {
    if (initialRoute.view === 'telemetry' && initialRoute.workspace) {
      state.telWs = initialRoute.workspace;
      syncFieldLabel('tel-ws-filter');
    } else if (initialRoute.view === 'sessions' && initialRoute.workspace) {
      state.searchWs = initialRoute.workspace;
      syncFieldLabel('session-search-ws');
    }
    switchView(initialRoute.view, { fromHash: true });
  } else if (qs.get('mode') === 'sidecar' && qs.get('conversationId')) {
    switchView('sessions');
  }
})();
