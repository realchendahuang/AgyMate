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
    colabWB: null,
    colabInspect: null,
    perks: null,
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
    cwGpu: 'L4',
    nbGpu: 'T4',
    csGpu: 'L4',
    perksTier: 'auto',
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
    colabRadar: '',
    dockRadar: '',
    fleetOverview: '',
    recommendStrip: '',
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
    'cw-gpu': {
      get: () => state.cwGpu || 'L4',
      set: (v) => { state.cwGpu = v || 'L4'; },
      options: [
        { value: 'L4', label: 'L4 (24GB)' },
        { value: 'A100', label: 'A100 (40/80GB)' },
        { value: 'H100', label: 'H100 (80GB)' },
        { value: 'T4', label: 'T4 (16GB)' },
        { value: 'G4', label: 'G4' },
      ],
    },
    'nb-gpu': {
      get: () => state.nbGpu || 'T4',
      set: (v) => { state.nbGpu = v || 'T4'; },
      options: [
        { value: 'T4', label: 'T4' },
        { value: 'L4', label: 'L4' },
        { value: 'A100', label: 'A100' },
        { value: 'CPU', label: 'CPU' },
      ],
    },
    'cs-gpu': {
      get: () => state.csGpu || 'L4',
      set: (v) => { state.csGpu = v || 'L4'; },
      options: [
        { value: 'L4', label: 'L4 (24GB)' },
        { value: 'A100', label: 'A100 (40/80GB)' },
        { value: 'H100', label: 'H100 (80GB)' },
        { value: 'T4', label: 'T4 (16GB)' },
        { value: 'G4', label: 'G4' },
        { value: 'CPU', label: 'CPU 仅计算' },
      ],
    },
    'perks-tier-select': {
      get: () => state.perksTier || 'auto',
      set: (v) => { state.perksTier = v || 'auto'; },
      options: [
        { value: 'auto', label: '自动识别套餐' },
        { value: 'ultra_20x', label: 'Ultra 20x ($200/月)' },
        { value: 'ultra_5x', label: 'Ultra 5x ($100/月)' },
        { value: 'pro', label: 'Pro ($20/月)' },
      ],
      onChange: async (val) => {
        try {
          const res = await api('/api/perks/checkin', {
            method: 'POST',
            body: JSON.stringify({ planTier: val }),
          });
          state.perks = res.perks || state.perks;
          renderPerks();
          showStatus('已更新订阅套餐核算口径', 'ok');
        } catch (err) {
          showStatus('切换套餐失败：' + humanizeError(err), 'err');
        }
      },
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

  function shellQuote(str) {
    return "'" + String(str ?? '').replace(/'/g, "'\\''") + "'";
  }

  function numOr(id, def) {
    const raw = $(id)?.value;
    if (raw === undefined || raw === null) return def;
    const trimmed = String(raw).trim();
    if (trimmed === '') return def;
    const n = Number(trimmed);
    return Number.isFinite(n) ? n : def;
  }

  function localizeColabState(st) {
    const map = {
      provisioning: '配置中',
      deploying: '部署中',
      starting: '启动中',
      running: '运行中',
      ready: '已就绪',
      done: '已完成',
      open: '已打开',
      queued: '排队中',
      failed: '已失败',
      stopped: '已停止',
    };
    const key = String(st || '').toLowerCase();
    return map[key] || st || '--';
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
    if (days > 0) return `${days}d↻`;
    if (hrs > 0) return `${hrs}h↻`;
    return `${Math.max(1, mins)}m↻`;
  }

  function fmtExhaustShort(b) {
    if (!b) return '';
    const mins = Number(b.minutesUntilEmpty || 0);
    if (mins > 0 && mins < 90) {
      return `余 ~${Math.max(1, Math.round(mins))}m`;
    }
    const hrs = Number(b.hoursUntilEmpty || 0);
    if (hrs > 0) {
      if (hrs < 1.5) return `余 ~${Math.max(1, Math.round(hrs * 60))}m`;
      return `余 ~${hrs < 10 ? hrs.toFixed(1) : Math.round(hrs)}h`;
    }
    return '';
  }

  function fmtExhaustTip(b) {
    if (!b) return '';
    const mins = Number(b.minutesUntilEmpty || 0);
    const hrs = Number(b.hoursUntilEmpty || 0);
    const etaUnix = Number(b.exhaustAtUnix || 0);
    const pace = Number(b.paceRatio || 0);
    let dur = '';
    if (mins > 0 && mins < 90) {
      dur = `${Math.max(1, Math.round(mins))}m`;
    } else if (hrs > 0) {
      dur = hrs < 1.5 ? `${Math.max(1, Math.round(hrs * 60))}m` : `${hrs.toFixed(1)}h`;
    }
    if (!dur) return '';
    let clock = '';
    if (etaUnix > 0) {
      try {
        clock = new Date(etaUnix * 1000).toLocaleTimeString(activeLocale(), { hour: '2-digit', minute: '2-digit', hour12: false });
      } catch {}
    }
    const parts = [`预计 ${dur} 后耗尽${clock ? ` (${clock})` : ''}`];
    if (pace >= 1.15) parts.push(`速率 ${pace.toFixed(1)}×`);
    return parts.join(' · ');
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
  function renderRingItem({ ringKey = '', pct, label, sub = '', subWarn = false, tone = '', tipTitle = '', tip = '' }) {
    const p = Math.max(0, Math.min(100, Number(pct || 0)));
    const offset = (RING_C * (1 - p / 100)).toFixed(2);
    const arcCls = [tone, p <= 0.1 ? 'empty' : ''].filter(Boolean).join(' ');
    const pctCls = (tone === 'danger' || tone === 'warn') ? tone : '';
    return `
      <div class="ring-item"${ringKey ? ` data-ring-key="${esc(ringKey)}"` : ''}${tipTitle ? ` data-tip-title="${esc(tipTitle)}"` : ''}${tip ? ` data-tip="${esc(tip)}"` : ''}>
        <div class="ring-wrap">
          <svg class="ring-svg" viewBox="0 0 56 56" aria-hidden="true">
            <circle class="ring-track" cx="28" cy="28" r="23"></circle>
            <circle class="ring-arc ${arcCls}" cx="28" cy="28" r="23" stroke-dasharray="${RING_C.toFixed(2)}" stroke-dashoffset="${offset}"></circle>
          </svg>
          <span class="ring-pct ${pctCls}">${p.toFixed(0)}%</span>
        </div>
        <div class="ring-meta">
          <span class="ring-lbl">${esc(label)}</span>
          <span class="ring-sub${subWarn ? ' warn' : ''}"${sub ? '' : ' hidden'}>${esc(sub)}</span>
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
      const cmp = ga.localeCompare(gb);
      if (cmp !== 0) return cmp;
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
      <div class="empty-state tone-empty-state">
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
    el.className = 'status lift tone-glass-floating' + (toneCls ? ' ' + toneCls : '');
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
        } else {
          clearDelayedOverviewTimers();
          if (sseRefreshTimer) {
            clearTimeout(sseRefreshTimer);
            sseRefreshTimer = null;
          }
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
  let openFocusTimer = null;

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
    modalEl.__modalGen = (modalEl.__modalGen || 0) + 1;
    const prevFocus = document.activeElement;
    modalEl.classList.remove('closing');
    modalEl.hidden = false;
    document.body.classList.add('scroll-locked');

    const existingIdx = modalStack.findIndex((m) => m.el === modalEl);
    if (existingIdx >= 0) modalStack.splice(existingIdx, 1);
    modalStack.push({ el: modalEl, prevFocus });

    if (openFocusTimer) {
      clearTimeout(openFocusTimer);
      openFocusTimer = null;
    }
    const openGen = modalEl.__modalGen;
    openFocusTimer = setTimeout(() => {
      openFocusTimer = null;
      if (modalEl.hidden || modalEl.__modalGen !== openGen) return;
      const target = focusEl || getFocusableElements(modalEl)[0];
      if (target && typeof target.focus === 'function') {
        target.focus({ preventScroll: true });
      }
    }, 30);
  }

  function closeModal(modalEl, immediate = false) {
    if (!modalEl || modalEl.hidden) return;
    if (modalBusy) return;
    if (!immediate && modalEl.classList.contains('closing')) return;
    const gen = (modalEl.__modalGen = (modalEl.__modalGen || 0) + 1);
    if (openFocusTimer) {
      clearTimeout(openFocusTimer);
      openFocusTimer = null;
    }
    closePop();

    const idx = modalStack.findIndex((m) => m.el === modalEl);
    const entry = idx >= 0 ? modalStack.splice(idx, 1)[0] : null;

    let finished = false;
    const finish = () => {
      if (finished || modalEl.__modalGen !== gen) return;
      finished = true;
      modalEl.classList.remove('closing');
      modalEl.hidden = true;
      if (modalStack.length === 0) {
        document.body.classList.remove('scroll-locked');
      }
      if (entry && entry.prevFocus && typeof entry.prevFocus.focus === 'function' && entry.prevFocus.isConnected) {
        try { entry.prevFocus.focus({ preventScroll: true }); } catch {}
      }
    };

    const reduceMotion = (window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches)
      || document.documentElement.dataset.toneMotion === 'instant';
    if (immediate || reduceMotion) {
      finish();
    } else {
      modalEl.classList.add('closing');
      const anims = typeof modalEl.getAnimations === 'function'
        ? modalEl.getAnimations({ subtree: true }).filter((a) => {
            if (a.playState !== 'running' && a.playState !== 'pending') return false;
            const timing = a.effect && typeof a.effect.getTiming === 'function' ? a.effect.getTiming() : null;
            return !timing || timing.iterations !== Infinity;
          })
        : [];
      if (anims.length > 0) {
        Promise.all(anims.map((a) => a.finished.catch(() => {}))).then(finish);
        if (document.hidden) {
          const checkStall = () => {
            if (finished || modalEl.__modalGen !== gen) return;
            const advancing = anims.some((a) => a.playState === 'running' && (Number(a.currentTime) || 0) > 0);
            if (!advancing) finish();
            else setTimeout(checkStall, 250);
          };
          setTimeout(checkStall, 300);
        }
      } else {
        finish();
      }
    }
  }

  function setBtnBusy(btn, busy, busyLabel = '处理中…') {
    if (!btn) return;
    if (busy) {
      if (!btn.dataset.origHtml) {
        btn.dataset.origHtml = btn.innerHTML;
        btn.dataset.origMinW = btn.style.minWidth || '';
        const w = btn.offsetWidth;
        if (w > 0) btn.style.minWidth = `${w}px`;
      }
      btn.disabled = true;
      btn.innerHTML = `<span class="btn-spin" aria-hidden="true"></span><span>${esc(busyLabel)}</span>`;
    } else {
      btn.disabled = false;
      if (btn.dataset.origHtml) {
        btn.innerHTML = btn.dataset.origHtml;
        btn.style.minWidth = btn.dataset.origMinW || '';
        delete btn.dataset.origHtml;
        delete btn.dataset.origMinW;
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
          const ret = await actDef.onClick();
          if (actDef.closeOnDone && ret !== false) closeModal(modal);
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
              onClick: () => { openExternalLink(res.authUrl); },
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
    dock: '子代理',
    colab: '算力',
    perks: '权益',
    doctor: '体检',
    storage: '缓存',
    settings: '设置',
  };

  const VALID_VIEWS = new Set(['overview', 'telemetry', 'sessions', 'dock', 'colab', 'perks', 'doctor', 'storage', 'settings']);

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
    clearDelayedOverviewTimers();
    requestAnimationFrame(() => syncAllSegs(true));
    if (view === 'telemetry') loadTelemetry();
    if (view === 'sessions') loadSessions();
    if (view === 'dock') loadDock(false);
    if (view === 'colab') loadColabWorkbench(false);
    if (view === 'perks') loadPerks(false);
    if (view === 'doctor') loadDoctor();
    if (view === 'storage') loadCache();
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
    renderColabRadar(ov.colab);
    renderDockRadar(ov.dock, accounts);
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
        ? `<div class="subscription-foot">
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

  function renderColabRadar(colab) {
    const idleHost = $('colab-radar-host');
    const urgentHost = $('colab-radar-urgent-host');
    if (!idleHost && !urgentHost) return;
    if (!colab || !colab.enabled) {
      if (renderFp.colabRadar !== 'off') {
        renderFp.colabRadar = 'off';
        if (idleHost) idleHost.innerHTML = '';
        if (urgentHost) urgentHost.innerHTML = '';
      }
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
    const isUrgent = poolBurning || poolOrphan;

    const colabFp = JSON.stringify([
      isUrgent ? 1 : 0,
      Math.round(poolBal * 10),
      Math.round(poolRate * 100),
      colab.assignmentsCount || 0,
      colab.orphanCount || 0,
      colab.status || '',
      colab.ok ? 1 : 0,
      cards.map((c) => [c.account, c.ok ? 1 : 0, c.status, Math.round((c.currentBalance || 0) * 10), c.assignmentsCount || 0, c.orphanCount || 0, c.activeMinutes || 0]),
    ]);
    if (renderFp.colabRadar === colabFp) return;
    renderFp.colabRadar = colabFp;

    // Essential First (Tone UI P0-03): When Colab is idle or needs re-auth, collapse into a quiet
    // 38px hairline bar below accounts so quota rings stay above the fold.
    if (!isUrgent) {
      if (urgentHost) urgentHost.innerHTML = '';
      if (!idleHost) return;
      const needReauth = cards.find((c) => !c.ok && (c.status === 'unauthenticated' || c.source === 'oauth'));
      const anyOk = cards.some((c) => c.ok);
      const statusBadge = needReauth
        ? '<span class="badge pill warn">需重连</span>'
        : anyOk
          ? `<span class="badge pill ok"><i class="b-dot"></i>空闲</span>`
          : '<span class="badge pill">未绑定</span>';
      const metaText = anyOk
        ? `${poolBal.toFixed(1)} CCU · ${cards.length} 账号`
        : (needReauth ? (needReauth.account || '需重新授权') : '未绑定 Colab 账号');
      const primaryAct = needReauth
        ? `<button type="button" class="text ghost" data-colab-act="relogin" data-email="${esc(needReauth.account || '')}">重连</button>`
        : `<button type="button" class="text ghost" data-colab-act="bind-menu" id="btn-colab-bind">+ 绑定</button>`;
      idleHost.innerHTML = `
        <div class="colab-idle-bar">
          <div class="colab-idle-main">
            <span class="colab-idle-title">Colab 算力</span>
            ${statusBadge}
            <span class="colab-idle-meta">${esc(metaText)}</span>
          </div>
          <div class="acts">
            <button type="button" class="text ghost" data-colab-act="workbench">工作台</button>
            <button type="button" class="text ghost" data-colab-act="refresh">巡检</button>
            ${primaryAct}
          </div>
        </div>
      `;
      return;
    }

    if (idleHost) idleHost.innerHTML = '';
    const host = urgentHost || idleHost;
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
              <span class="mono muted-text">${esc(s.endpoint)}</span>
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
              <span class="v${burning ? ' warn-text' : ''}">${ca.ok ? `${rate.toFixed(2)}/h` : '--'}</span>
            </div>
            <div class="colab-col">
              <span class="k">算力</span>
              <div class="colab-chips">${gpuPills || tpuPills || '<span class="mono muted-text">--</span>'}</div>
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
            <button type="button" class="text ghost" data-colab-act="workbench">工作台</button>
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
  let telReqSeq = 0;
  async function loadTelemetry() {
    const seq = ++telReqSeq;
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
      if (seq !== telReqSeq) return;
      state.telemetry = res;
      if (hm && hm.ok) state.heatmap = hm;
      if (res.pricing) state.usdToCny = res.pricing.usdToCny || state.usdToCny;
      renderTelemetry();
      syncSegThumb($('telemetry-presets'), true);
    } catch (e) {
      if (seq === telReqSeq) showStatus('加载账单失败：' + humanizeError(e), 'err');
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
    const H = 192;
    const padL = 68;
    const padR = 12;
    const padB = 26;
    const padT = 12;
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
      <text x="${padL - 8}" y="${(g.y + 4).toFixed(1)}" text-anchor="end" font-size="12" font-family="var(--tone-font-sans)" fill="var(--tone-ink-faint)" style="font-variant-numeric:tabular-nums">${esc(g.lbl)}</text>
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
          ${showLbl ? `<text x="${(x + barW / 2).toFixed(1)}" y="${H - 6}" text-anchor="middle" font-size="12" font-family="var(--tone-font-sans)" fill="var(--tone-ink-faint)" style="font-variant-numeric:tabular-nums">${esc(b.label)}</text>` : ''}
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
        <div class="chart-pop-row"><span><i class="chart-swatch-cache"></i>缓存命中</span><b>${fmtTokens(b.cacheTokens)}</b></div>
        <div class="chart-pop-row"><span><i class="chart-swatch-in"></i>输入</span><b>${fmtTokens(b.inputTokens)}</b></div>
        <div class="chart-pop-row"><span><i class="chart-swatch-out"></i>输出</span><b>${fmtTokens(b.outputTokens)}</b></div>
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
  let dockInFlight = null;
  let fleetInFlight = null;
  let updaterInFlight = null;
  let updaterCheckedAt = 0;
  let updaterBusy = false;
  let dockGuardianInFlight = null;
  let dockConversationsInFlight = null;
  let dockSkillsInFlight = null;
  let colabInFlight = null;
  let perksInFlight = null;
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
    return Boolean(document.hidden || document.documentElement.classList.contains('magpie-out-of-sight'));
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
    }).join('') : `<div class="list grid-span-full">${renderEmptyState('暂无活跃上下文')}</div>`;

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
            <div class="who"><div class="name" data-no-i18n>${esc(c.title)}</div></div>
            <span class="badge pill ${cls}">${label}</span>
          </summary>
          ${detailText ? `<div class="doc-detail" data-no-i18n>${esc(detailText)}</div>` : ''}
        </details>`;
    }).join('') : renderEmptyState('暂无体检项');

    const targets = state.overview?.cdpTargets || [];
    const missingCDP = (state.overview?.instances || []).filter((inst) => inst.running && !inst.cdpPort);
    const targetRows = targets.map((t, idx) => `
      <tr class="clickable" data-cdp-idx="${idx}">
        <td class="mono">${esc(t.instanceId)}</td>
        <td class="mono">${t.port}</td>
        <td class="clip" data-tip="${esc(t.title)}">${esc(t.title || '客户端窗口')}</td>
        <td>${t.hudActive ? '<span class="badge pill ok">已就绪</span>' : '<span class="badge pill">未挂载</span>'}</td>
        <td class="num">
          <button type="button" class="text cdp-act-btn ${t.lastError ? 'danger' : 'ghost'}" data-cdp-idx="${idx}">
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
        <td class="mono muted-text">—</td>
        <td class="clip" data-tip="${esc(hint)}">${esc(inst.label || inst.id)}</td>
        <td><span class="badge pill warn" data-tip="${esc(hint)}">未开 CDP</span></td>
        <td class="num"><span class="badge" data-tip="${esc(hint)}">需重启</span></td>
      </tr>
    `;
    });
    const allCdpRows = targetRows.concat(missingRows);
    $('cdp-table-body').innerHTML = allCdpRows.length
      ? allCdpRows.join('')
      : '<tr><td colspan="5" class="td-empty">暂无 CDP 注入窗口</td></tr>';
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
      <div class="kpi"><div class="kpi-head"><span class="kpi-label">总占用</span></div><div class="kpi-val"><b>${fmtBytes(sum.totalBytes)}</b></div></div>
      <div class="kpi"><div class="kpi-head"><span class="kpi-label">可释放</span></div><div class="kpi-val"><b class="accent-text">${fmtBytes(sum.reclaimableBytes)}</b></div></div>
      <div class="kpi"><div class="kpi-head"><span class="kpi-label">保留条数</span></div><div class="kpi-val"><b>${sum.keepCount}</b></div></div>
      <div class="kpi"><div class="kpi-head"><span class="kpi-label">已扫描</span></div><div class="kpi-val"><b>${(sum.items || []).length}</b></div></div>
    `;

    const items = getFilteredCacheItems(sum.items).slice(0, 120);
    $('cache-body').innerHTML = items.length ? items.map((it) => `
      <tr>
        <td class="clip" data-no-i18n data-tip="${esc(it.instanceId)}">${esc(it.account || it.instanceId)}</td>
        <td class="clip" data-no-i18n data-tip="${esc(it.uuid)}">${esc(it.title || it.uuid)}</td>
        <td class="num">${fmtBytes(it.brainBytes)}</td>
        <td class="num">${fmtBytes(it.convBytes)}</td>
        <td class="num"><b>${fmtBytes(it.totalBytes)}</b></td>
        <td>${it.protected ? '<span class="badge pill ok">保留</span>' : '<span class="badge pill warn">可清理</span>'}</td>
      </tr>
    `).join('') : '<tr><td colspan="6" class="td-empty">暂无缓存记录</td></tr>';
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
      setSwitch('cfg-cdp-hud', !!cfg.cdp?.windowHud);
      state.cdpPos = cfg.cdp?.hudPosition || 'top-right';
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

      setSwitch('cfg-dock-enabled', !!cfg.dock?.enabled);
      if ($('cfg-dock-statedir')) $('cfg-dock-statedir').value = cfg.dock?.stateDir || '';
      if ($('cfg-dock-maxidle')) $('cfg-dock-maxidle').value = cfg.dock?.maxIdlePerMount ?? 3;
      if ($('cfg-dock-timeout')) $('cfg-dock-timeout').value = cfg.dock?.defaultTimeoutMin ?? 15;
      setSwitch('cfg-dock-autorestart', cfg.dock?.autoRestart !== false);
      setSwitch('cfg-dock-ndone', cfg.dock?.notifyOnDone !== false);
      setSwitch('cfg-dock-nattn', cfg.dock?.notifyOnAttention !== false);
      setSwitch('cfg-dock-nfail', cfg.dock?.notifyOnFailure !== false);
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
    if (!updaterBusy && (force || Date.now() - updaterCheckedAt > 60000)) loadUpdaterStatus(force);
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

  // ---- AGY 更新助手卡片 (Overview & Settings) ----
  async function loadUpdaterStatus(refresh = false) {
    if (updaterInFlight) return updaterInFlight;
    const run = (async () => {
      try {
        const res = await api('/api/updater/status' + (refresh ? '?refresh=1' : ''));
        state.updater = res?.updater || null;
        updaterCheckedAt = Date.now();
        state.updaterError = '';
        renderUpdaterCards();
        if (refresh) showStatus('已完成 AGY 更新状态检测', 'ok');
      } catch (err) {
        state.updaterError = humanizeError(err);
        renderUpdaterCards();
        if (refresh) showStatus('检测 AGY 更新状态失败：' + state.updaterError, 'err');
      } finally {
        updaterInFlight = null;
      }
    })();
    updaterInFlight = run;
    return run;
  }

  function buildUpdaterCardHtml(mode) {
    const u = state.updater;
    const isSettings = mode === 'settings';
    if (!u) {
      if (!isSettings || !state.updaterError) return '';
      return `
        <div class="updater-card is-ok">
          <div class="updater-head">
            <div class="updater-head-left">
              <b>AGY 更新助手</b>
              <span class="badge">暂不可用</span>
              <span class="updater-meta">${esc(state.updaterError)}</span>
            </div>
            <div class="updater-acts">
              <button type="button" class="text ghost" data-updater-act="refresh">重新检测</button>
            </div>
          </div>
        </div>
      `;
    }
    if (u.supported === false) {
      if (!isSettings) return '';
      return `
        <div class="updater-card is-ok">
          <div class="updater-head">
            <div class="updater-head-left">
              <b>AGY 更新助手</b>
              <span class="badge">当前环境不支持</span>
            </div>
            <div class="updater-acts">
              <button type="button" class="text ghost" data-updater-act="refresh">重新检测</button>
            </div>
          </div>
        </div>
      `;
    }

    const issues = Array.isArray(u.issues) ? u.issues : [];
    const hasMismatch = !!u.ownershipMismatch;
    const hasUpdate = !!u.updateAvailable && u.sha512Valid && u.state !== 'corrupted_pending';
    const hasErrorIssue = issues.some((it) => it && (it.severity === 'error' || it.severity === 'critical'));
    const needsAttention = hasMismatch || hasUpdate || issues.length > 0;
    const toneCls = (hasMismatch || hasErrorIssue) ? 'is-err' : (needsAttention ? 'is-warn' : 'is-ok');

    let statusBadge = '<span class="badge ok">已是最新</span>';
    if (hasMismatch) statusBadge = '<span class="badge err">目录属主异常</span>';
    else if (hasUpdate) statusBadge = '<span class="badge warn">发现新版本</span>';
    else if (issues.length > 0) statusBadge = `<span class="badge warn">待处理 (${issues.length})</span>`;

    const verParts = [];
    if (u.installedVersion) verParts.push(`当前 v${u.installedVersion}`);
    else if (u.appExists === false) verParts.push('未检测到 Antigravity.app');
    if (u.pendingExists && u.pendingVersion) {
      const sizeTxt = Number(u.pendingSizeBytes || 0) > 0 ? ` (${fmtBytes(u.pendingSizeBytes)})` : '';
      verParts.push(`待装 v${u.pendingVersion}${sizeTxt}`);
    }
    if (u.ownerName) {
      verParts.push(hasMismatch && u.currentUser ? `属主 ${u.ownerName} ≠ ${u.currentUser}` : `属主 ${u.ownerName}`);
    }
    const shaBadge = u.pendingExists
      ? (u.sha512Valid === false
        ? '<span class="badge err">校验失败</span>'
        : (u.sha512Valid === true ? '<span class="badge ok">SHA-512 已校验</span>' : ''))
      : '';

    const issueItems = [];
    if (hasMismatch) {
      const ownerTxt = u.ownerName || 'root:wheel';
      const userTxt = u.currentUser || '当前用户';
      issueItems.push(`
        <div class="updater-issue-item">
          <strong>应用归属 ${esc(ownerTxt)}，可能影响自动更新</strong>
          <span>可直接更新或单独修复属主为 ${esc(userTxt)}，原应用将保留备份。</span>
        </div>
      `);
    }
    issues.forEach((it) => {
      if (!it || (!it.summary && !it.hint)) return;
      issueItems.push(`
        <div class="updater-issue-item">
          ${it.summary ? `<strong>${esc(it.summary)}</strong>` : ''}
          ${it.hint ? `<span>${esc(it.hint)}</span>` : ''}
        </div>
      `);
    });

    const cmdHtml = (needsAttention && u.fixCommand)
      ? `<div class="updater-cmd-row">
          <pre class="dock-alert-cmd mono" data-no-i18n><code>${esc(u.fixCommand)}</code></pre>
          <button type="button" class="text ghost" data-updater-act="copy-cmd">复制命令</button>
        </div>`
      : '';

    const acts = [];
    if (hasMismatch) {
      acts.push(`<button type="button" class="text ${hasUpdate ? '' : 'primary'}" data-updater-act="fix-permissions">修复目录权限</button>`);
    }
    if (hasUpdate) {
      acts.push('<button type="button" class="text primary" data-updater-act="apply">一键安全更新</button>');
    }
    acts.push('<button type="button" class="text ghost" data-updater-act="refresh">重新检测</button>');

    return `
      <div class="updater-card ${toneCls}">
        <div class="updater-head">
          <div class="updater-head-left">
            <b>AGY 更新助手</b>
            ${statusBadge}
            ${shaBadge}
            ${verParts.length ? `<span class="updater-meta mono" data-no-i18n>${esc(verParts.join(' · '))}</span>` : ''}
          </div>
          <div class="updater-acts">${acts.join('')}</div>
        </div>
        ${issueItems.length ? `<div class="updater-issues">${issueItems.join('')}</div>` : ''}
        ${cmdHtml}
      </div>
    `;
  }

  function renderUpdaterCards() {
    const ovHost = $('updater-card-overview-host');
    if (ovHost) ovHost.innerHTML = buildUpdaterCardHtml('overview');
    const setHost = $('updater-card-settings-host');
    if (setHost) setHost.innerHTML = buildUpdaterCardHtml('settings');
  }

  function handleUpdaterCardClick(e) {
    const btn = e.target.closest('button[data-updater-act]');
    if (!btn) return;
    const act = btn.dataset.updaterAct;
    if (act === 'refresh') {
      loadUpdaterStatus(true);
      return;
    }
    if (act === 'copy-cmd') {
      const cmd = state.updater?.fixCommand || '';
      if (cmd) copyText(cmd, '权限修复命令');
      return;
    }
    if (updaterBusy || !['fix-permissions', 'apply'].includes(act)) return;
    const apply = act === 'apply';
    openConfirmModal({
      title: apply ? '一键安全更新 Antigravity' : '修复 Antigravity 目录权限',
      sub: apply ? `目标版本 ${state.updater?.pendingVersion || ''}` : state.updater?.appPath,
      desc: apply
        ? '请先保存工作。将校验安装包和 Google 签名，正常退出应用后更新并重新打开。退出失败时会停止更新。'
        : '请先退出 Antigravity。将验证应用副本的签名并替换原应用，保留原版备份。',
      okLabel: apply ? '立即更新' : '确认修复',
      busyLabel: apply ? '更新中…' : '修复中…',
      onConfirm: async () => {
        updaterBusy = true;
        try {
          const result = await runUpdaterAction(act);
          // Let any pre-action read finish before publishing the final status.
          await updaterInFlight;
          await loadUpdaterStatus();
          if (state.updaterError) throw new Error(state.updaterError);
          const current = state.updater;
          if (!current?.appExists || current.ownershipMismatch ||
              (apply && (!result.newVersion || current.installedVersion !== result.newVersion))) {
            throw new Error('尚未确认安装结果，请重新检测版本和属主');
          }
          showStatus(result.summary + (result.backupPath ? ' · '+result.backupPath : ''), 'ok', 6500);
        } finally {
          updaterBusy = false;
        }
      },
    });
  }

  async function runUpdaterAction(act) {
    const opts = act === 'apply'
      ? { dryRun: false, quitRunning: true, relaunch: true, allowPrivilegePrompt: true }
      : { interactive: true };
    const request = (path, options = {}) => api('/api/updater/' + path, {
      ...options, signal: AbortSignal.timeout(10000),
    });
    // Never retry a mutation after a lost response. Only poll its job ID.
    const ack = await request(act, { method: 'POST', body: JSON.stringify({ ...opts, async: true }) });
    const id = ack?.job?.id;
    if (!id) throw new Error('未收到更新任务编号，请重新检测版本并检查 Hub 版本');
    const deadline = Date.now() + 130000;
    while (Date.now() < deadline) {
      await new Promise(resolve => setTimeout(resolve, 700));
      const job = await request('job?id=' + encodeURIComponent(id));
      if (job.running) continue;
      if (!job.result?.ok || job.error) throw new Error(job.error || job.result?.summary || '更新失败');
      return job.result;
    }
    throw new Error('尚未确认安装结果，请重新检测版本和属主');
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
      if (state.view === 'colab' && activeKind !== 'cdp') {
        loadColabWorkbench(false);
      }
      if (state.view === 'perks' && activeKind !== 'cdp') {
        loadPerks(false);
      }
    }, delay);
  }

  // ---- 视图 3.5：子代理 (Pure Go GeminiDock) ----
  function syncDockNavBadge(dockSnap) {
    const badge = $('badge-dock');
    if (!badge) return;
    if (!dockSnap) {
      badge.hidden = true;
      return;
    }
    const active = (dockSnap.runningTasks || []).length + (dockSnap.queuedTasks || []).length;
    const attn = (dockSnap.runningTasks || []).filter((t) => t.app_state === 'needs_attention').length;
    const paused = !!dockSnap.health?.paused;
    if (paused) {
      badge.textContent = '!';
      badge.className = 'opt-badge warn';
      badge.hidden = false;
    } else if (attn > 0) {
      badge.textContent = String(attn);
      badge.className = 'opt-badge warn';
      badge.hidden = false;
    } else if (active > 0) {
      badge.textContent = String(active);
      badge.className = 'opt-badge';
      badge.hidden = false;
    } else {
      badge.hidden = true;
    }
  }

  function renderDockRadar(dockSnap, accounts) {
    syncDockNavBadge(dockSnap);
    const host = $('dock-radar-host');
    if (!host) return;
    if (!dockSnap || !dockSnap.platform?.supported) {
      host.innerHTML = '';
      return;
    }
    const running = (dockSnap.runningTasks || []).length;
    const queued = (dockSnap.queuedTasks || []).length;
    const attn = (dockSnap.runningTasks || []).filter((t) => t.app_state === 'needs_attention').length;
    const paused = !!dockSnap.health?.paused;
    const idleSlots = Number(dockSnap.pool?.idle || 0);
    const warnPct = Number(state.config?.quotaWarnPct || 20);
    let hasLowQuota = false;
    for (const a of accounts || []) {
      for (const b of a.buckets || []) {
        if (!b.disabled && Number(b.remainingPct) <= warnPct) {
          hasLowQuota = true;
          break;
        }
      }
      if (hasLowQuota) break;
    }

    if (!paused && running === 0 && queued === 0 && !(hasLowQuota && idleSlots > 0)) {
      if (renderFp.dockRadar !== 'off') {
        renderFp.dockRadar = 'off';
        host.innerHTML = '';
      }
      return;
    }

    const dockFp = [paused ? 1 : 0, running, queued, attn, idleSlots, dockSnap.pool?.total || 0, hasLowQuota ? 1 : 0, dockSnap.health?.pause?.reason || ''].join('|');
    if (renderFp.dockRadar === dockFp) return;
    renderFp.dockRadar = dockFp;

    let cls = '';
    let pill = `<span class="badge pill ok"><i class="b-dot"></i>空闲 ${idleSlots} 槽</span>`;
    let msg = `主配额偏低，可将单测/文档/局部修改卸载至 Gemini.app 后台执行`;
    if (paused) {
      cls = ' err';
      pill = `<span class="badge pill err"><i class="b-dot"></i>停工熔断</span>`;
      msg = `连续同类失败触发保护（${dockSnap.health?.pause?.reason || 'paused'}）`;
    } else if (attn > 0) {
      cls = ' warn';
      pill = `<span class="badge pill warn"><i class="b-dot"></i>等待确认 ${attn}</span>`;
      msg = `有 ${attn} 个后台任务正等待人工确认，请检查 Gemini.app`;
    } else if (running > 0 || queued > 0) {
      pill = `<span class="badge pill ok"><i class="b-dot"></i>运行 ${running}${queued ? ` · 排队 ${queued}` : ''}</span>`;
      msg = `槽位池空闲 ${idleSlots} / 总计 ${dockSnap.pool?.total || 0}`;
    }

    host.innerHTML = `
      <div class="dock-radar-card${cls}">
        <div class="dock-radar-left">
          <b>子代理</b>
          ${pill}
          <span class="dock-radar-meta">${esc(msg)}</span>
        </div>
        <div class="acts">
          ${paused ? '<button type="button" class="text" data-dock-radar-act="resume">恢复派发</button>' : ''}
          <button type="button" class="text ghost" data-dock-radar-act="open">进入子代理</button>
        </div>
      </div>
    `;
  }

  function fmtDockSec(sec) {
    const s = Math.max(0, Math.floor(Number(sec || 0)));
    const h = Math.floor(s / 3600);
    const m = Math.floor((s % 3600) / 60);
    const r = s % 60;
    if (h > 0) return `${h}h ${m}m`;
    if (m > 0) return `${m}m ${r}s`;
    return `${r}s`;
  }

  function fmtFleetDir(dir) {
    const s = String(dir || '').trim();
    if (!s) return '-';
    const parts = s.replace(/\/+$/, '').split('/');
    return parts[parts.length - 1] || s;
  }

  function fleetModelBadge(model) {
    const m = String(model || '').trim();
    if (!m) return '';
    let cls = 'badge';
    if (m === 'Helium') cls = 'badge ok';
    else if (m === 'Neon') cls = 'badge accent';
    return `<span class="${cls}" data-no-i18n>${esc(m)}</span>`;
  }

  function fleetStatusBadge(status, exitCode) {
    const s = String(status || '').toLowerCase();
    if (s === 'running' || s === 'dispatching') return '<span class="badge pill accent"><i class="b-dot"></i>运行中</span>';
    if (s === 'queued') return '<span class="badge pill">排队中</span>';
    if (s === 'done') return '<span class="badge pill ok"><i class="b-dot"></i>已完成</span>';
    if (s === 'timeout') return '<span class="badge pill warn">超时</span>';
    if (s === 'cancelled') return '<span class="badge">已取消</span>';
    return `<span class="badge pill err">失败${exitCode ? ` (${exitCode})` : ''}</span>`;
  }

  function renderFleetModelSplit(dist, labelText) {
    const d = dist || {};
    const he = Number(d.Helium || 0);
    const ne = Number(d.Neon || 0);
    const ca = Number(d.Carbon || 0);
    const sum = he + ne + ca;
    const pct = (v) => (sum > 0 ? ((v * 100) / sum).toFixed(1) : '0');
    const barHtml = sum > 0
      ? `<div class="fleet-split-bar" role="img" aria-label="Helium ${he}, Neon ${ne}, Carbon ${ca}">
          ${he > 0 ? `<span class="fleet-seg-helium" style="width:${pct(he)}%"></span>` : ''}
          ${ne > 0 ? `<span class="fleet-seg-neon" style="width:${pct(ne)}%"></span>` : ''}
          ${ca > 0 ? `<span class="fleet-seg-carbon" style="width:${pct(ca)}%"></span>` : ''}
        </div>`
      : '<div class="fleet-split-bar" aria-hidden="true"></div>';

    return `
      <div class="fleet-split-wrap">
        <div class="fleet-split-head">
          <span>${esc(labelText || '模型分布 (24h)')}</span>
          <div class="fleet-split-legend">
            <span class="fleet-legend-item"><i class="fleet-legend-dot helium"></i><span data-no-i18n>Helium</span> ${he}</span>
            <span class="fleet-legend-item"><i class="fleet-legend-dot neon"></i><span data-no-i18n>Neon</span> ${ne}</span>
            <span class="fleet-legend-item"><i class="fleet-legend-dot carbon"></i><span data-no-i18n>Carbon</span> ${ca}</span>
          </div>
        </div>
        ${barHtml}
      </div>
    `;
  }

  function renderOverviewFleet(fleet) {
    const host = $('geminidock-fleet-host');
    if (!host) return;
    if (!fleet || !fleet.available || (Number(fleet.activeCount || 0) === 0 && Number(fleet.totalRuns24h || 0) === 0 && Number(fleet.totalRuns7d || 0) === 0)) {
      if (renderFp.fleetOverview !== 'off') {
        renderFp.fleetOverview = 'off';
        host.innerHTML = '';
      }
      return;
    }

    const dist = fleet.modelDistribution || {};
    const recent = (fleet.recentTasks || []).slice(0, 3);
    const fp = JSON.stringify([
      fleet.activeCount || 0,
      fleet.totalRuns24h || 0,
      fleet.totalRuns7d || 0,
      fleet.successRate || 0,
      fleet.avgLatencySec || 0,
      fleet.fallbackCount || 0,
      dist.Helium || 0,
      dist.Neon || 0,
      dist.Carbon || 0,
      (fleet.activeBatches || []).length,
      recent.map((t) => [t.taskId, t.status, t.actualModel, Math.round(t.elapsedSec || 0)]),
    ]);
    if (renderFp.fleetOverview === fp) return;
    renderFp.fleetOverview = fp;

    const active = Number(fleet.activeCount || 0);
    const runs24 = Number(fleet.totalRuns24h || 0);
    const runs7d = Number(fleet.totalRuns7d || 0);
    const rate = runs24 > 0 ? `${Number(fleet.successRate || 0).toFixed(1)}%` : '--';
    const lat = Number(fleet.avgLatencySec || 0) > 0 ? fmtDockSec(fleet.avgLatencySec) : '--';
    const fb = Number(fleet.fallbackCount || 0);
    const statusPill = active > 0
      ? `<span class="badge pill accent"><i class="b-dot"></i>运行 ${active}</span>`
      : '<span class="badge pill ok"><i class="b-dot"></i>空闲</span>';
    const fbBadge = fb > 0 ? `<span class="badge warn">回退 ${fb}</span>` : '';

    const miniRows = recent.length > 0
      ? `<div class="fleet-mini-list">${recent.map((t) => `
          <div class="fleet-mini-row">
            <div class="fleet-mini-left">
              ${fleetStatusBadge(t.status, t.exitCode)}
              ${fleetModelBadge(t.actualModel)}
              <span class="fleet-mini-dir" data-no-i18n title="${esc(t.dir || '')}">${esc(fmtFleetDir(t.dir))}</span>
              ${t.fallbackFrom ? `<span class="badge warn" data-no-i18n>← ${esc(t.fallbackFrom)}</span>` : ''}
            </div>
            <span class="mono">${esc(fmtDockSec(t.elapsedSec))}</span>
          </div>`).join('')}</div>`
      : '';

    host.innerHTML = `
      <div class="fleet-card">
        <div class="fleet-head">
          <div class="fleet-head-left">
            <b>Dock Fleet 遥测</b>
            ${statusPill}
            ${fbBadge}
          </div>
          <div class="acts">
            <button type="button" class="text ghost" data-fleet-act="open">查看详情</button>
          </div>
        </div>
        <div class="fleet-metrics">
          <div class="fleet-metric">
            <span class="fleet-metric-label">舰队负载</span>
            <span class="fleet-metric-val">${active}</span>
            <span class="fleet-metric-sub">${(fleet.activeBatches || []).length > 0 ? `活跃批次 ${(fleet.activeBatches || []).length}` : '当前并行'}</span>
          </div>
          <div class="fleet-metric">
            <span class="fleet-metric-label">24h 运行</span>
            <span class="fleet-metric-val">${runs24}</span>
            <span class="fleet-metric-sub">7d 累计 ${runs7d}</span>
          </div>
          <div class="fleet-metric">
            <span class="fleet-metric-label">成功率</span>
            <span class="fleet-metric-val">${rate}</span>
            <span class="fleet-metric-sub">完成 ${fleet.window24h?.doneCount || 0} / 失败 ${fleet.window24h?.failedCount || 0}</span>
          </div>
          <div class="fleet-metric">
            <span class="fleet-metric-label">平均耗时</span>
            <span class="fleet-metric-val">${lat}</span>
            <span class="fleet-metric-sub">${fb > 0 ? `模型回退 ${fb} 次` : '无降级回退'}</span>
          </div>
        </div>
        ${renderFleetModelSplit(dist, '模型分布 (24h)')}
        ${miniRows}
      </div>
    `;
  }

  async function loadGeminiDockFleet(refresh = false) {
    if (!refresh && fleetInFlight) return fleetInFlight;
    const run = (async () => {
      try {
        const snap = await api('/api/geminidock/fleet' + (refresh ? '?refresh=1' : ''));
        state.fleet = snap;
        renderDockFleet();
        renderDockGuardianPane();
      } catch (err) {
        if (refresh) showStatus('加载 Dock 舰队遥测失败：' + humanizeError(err), 'err');
      } finally {
        fleetInFlight = null;
      }
    })();
    fleetInFlight = run;
    return run;
  }

  function renderDockFleet() {
    const fl = state.fleet || state.overview?.geminiDockFleet;
    const metaHost = $('dock-fleet-meta');
    const summaryHost = $('dock-fleet-summary');
    const tasksHost = $('dock-fleet-tasks');
    if (!summaryHost || !tasksHost) return;

    if (!fl || !fl.available) {
      if (metaHost) {
        metaHost.innerHTML = `<span class="badge">空闲</span>${fl?.stateDir ? `<span class="badge mono" data-no-i18n>${esc(fl.stateDir)}</span>` : ''}<button type="button" class="text ghost" data-fleet-act="refresh">刷新遥测</button>`;
      }
      summaryHost.innerHTML = '';
      tasksHost.innerHTML = renderEmptyState('暂无 Dock 任务记录');
      return;
    }

    const active = Number(fl.activeCount || 0);
    const runs24 = Number(fl.totalRuns24h || 0);
    const runs7d = Number(fl.totalRuns7d || 0);
    const rate = runs24 > 0 ? `${Number(fl.successRate || 0).toFixed(1)}%` : '--';
    const lat = Number(fl.avgLatencySec || 0) > 0 ? fmtDockSec(fl.avgLatencySec) : '--';
    const fb = Number(fl.fallbackCount || 0);
    const dist = runs24 > 0 ? fl.modelDistribution : (fl.window7d?.modelDistribution || fl.modelDistribution || {});
    const splitLabel = runs24 > 0 ? '模型分布 (24h)' : '模型分布 (7d)';

    if (metaHost) {
      const pill = active > 0
        ? `<span class="badge pill accent"><i class="b-dot"></i>运行 ${active}</span>`
        : '<span class="badge pill ok"><i class="b-dot"></i>空闲</span>';
      metaHost.innerHTML = `${pill}${fl.stateDir ? `<span class="badge mono" data-no-i18n>${esc(fl.stateDir)}</span>` : ''}<button type="button" class="text ghost" data-fleet-act="refresh">刷新遥测</button>`;
    }

    const activeBatches = fl.activeBatches || [];
    const activeSwarms = (fl.activeSwarms || []).filter((sw) => sw.activeNodes > 0 || sw.status === 'running');
    const batchesHtml = (activeBatches.length > 0 || activeSwarms.length > 0)
      ? `<div class="fleet-batches-bar">
          ${activeBatches.map((b) => `<span class="badge accent mono" data-no-i18n>${esc(b.batchId)} · ${b.done}/${b.total}</span>`).join('')}
          ${activeSwarms.map((sw) => `<span class="badge accent mono" data-no-i18n>swarm:${esc(sw.runId)} · ${sw.doneNodes}/${sw.totalNodes}</span>`).join('')}
        </div>`
      : '';

    summaryHost.innerHTML = `
      <div class="fleet-summary-panel">
        <div class="fleet-metrics">
          <div class="fleet-metric">
            <span class="fleet-metric-label">舰队负载</span>
            <span class="fleet-metric-val">${active}</span>
            <span class="fleet-metric-sub">${activeBatches.length > 0 ? `活跃批次 ${activeBatches.length}` : '当前并行'}</span>
          </div>
          <div class="fleet-metric">
            <span class="fleet-metric-label">24h 运行</span>
            <span class="fleet-metric-val">${runs24}</span>
            <span class="fleet-metric-sub">7d 累计 ${runs7d}</span>
          </div>
          <div class="fleet-metric">
            <span class="fleet-metric-label">成功率</span>
            <span class="fleet-metric-val">${rate}</span>
            <span class="fleet-metric-sub">完成 ${fl.window24h?.doneCount || 0} / 失败 ${fl.window24h?.failedCount || 0}</span>
          </div>
          <div class="fleet-metric">
            <span class="fleet-metric-label">平均耗时</span>
            <span class="fleet-metric-val">${lat}</span>
            <span class="fleet-metric-sub">${fb > 0 ? `模型回退 ${fb} 次` : '无降级回退'}</span>
          </div>
        </div>
        ${renderFleetModelSplit(dist, splitLabel)}
        ${batchesHtml}
      </div>
    `;

    const recent = fl.recentTasks || [];
    if (recent.length === 0) {
      tasksHost.innerHTML = renderEmptyState('暂无 Dock 任务记录');
      return;
    }

    tasksHost.innerHTML = recent.map((t) => {
      const tsTxt = t.timestamp ? new Date(t.timestamp * 1000).toLocaleTimeString(activeLocale(), { hour12: false }) : '';
      const subParts = [];
      if (t.dir) subParts.push(`<span data-no-i18n>${esc(t.dir)}</span>`);
      subParts.push(`<span>耗时 ${esc(fmtDockSec(t.elapsedSec))}</span>`);
      if (t.profile) subParts.push(`<span data-no-i18n>${esc(t.profile)}</span>`);
      if (t.batchId) subParts.push(`<span data-no-i18n>${esc(t.batchId)}</span>`);
      if (tsTxt) subParts.push(`<span data-no-i18n>${esc(tsTxt)}</span>`);
      if (t.error) subParts.push(`<span data-no-i18n>${esc(t.error)}</span>`);

      return `
        <div class="row">
          <div class="who">
            <div class="name" data-no-i18n>${esc(fmtFleetDir(t.dir))} <span class="mono dock-task-id">${esc(t.taskId)}</span></div>
            <div class="sub mono">${subParts.join(' · ')}</div>
          </div>
          <div class="acts">
            ${t.fallbackFrom ? `<span class="badge warn" data-no-i18n>← ${esc(t.fallbackFrom)}</span>` : ''}
            ${fleetModelBadge(t.actualModel)}
            ${fleetStatusBadge(t.status, t.exitCode)}
          </div>
        </div>
      `;
    }).join('');
  }

  // ---- Dock 深度控制平面 (Guardian / 对话台账 / Skills 清单) ----
  function fmtCpTime(val) {
    if (val === null || val === undefined || val === '') return '--';
    let d = null;
    if (typeof val === 'number') {
      d = new Date(val > 1e12 ? val : val * 1000);
    } else if (/^\d+$/.test(String(val).trim())) {
      const n = Number(val);
      d = new Date(n > 1e12 ? n : n * 1000);
    } else {
      d = new Date(val);
    }
    if (!d || Number.isNaN(d.getTime())) return String(val);
    return d.toLocaleString(activeLocale(), {
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    });
  }

  function isActiveConvStatus(status) {
    const s = String(status || '').toLowerCase();
    return s === 'running' || s === 'queued' || s === 'starting' || s === 'active' || s === 'in_progress' || s === 'waiting_approval' || s === 'pending';
  }

  function setDockCpTab(tab) {
    const next = (tab === 'conversations' || tab === 'skills') ? tab : 'guardian';
    state.dockCpTab = next;
    document.querySelectorAll('#dock-cp-tabs .settings-tab[data-dcptab]').forEach((b) => {
      const on = b.dataset.dcptab === next;
      b.classList.toggle('on', on);
      b.setAttribute('aria-selected', on ? 'true' : 'false');
    });
    document.querySelectorAll('#dock-control-plane .dock-cp-pane[data-dcppane]').forEach((p) => {
      p.hidden = p.dataset.dcppane !== next;
    });
    if (next === 'guardian') {
      if (!state.dockGuardian) loadDockGuardian(false);
      else renderDockGuardianPane();
    } else if (next === 'conversations') {
      if (!state.dockConversations) loadDockConversations(false);
      else renderDockConversationsPane();
    } else if (next === 'skills') {
      if (!state.dockSkills) loadDockSkills(false);
      else renderDockSkillsPane();
    }
  }

  async function loadDockGuardian(refresh = false) {
    if (!refresh && dockGuardianInFlight) return dockGuardianInFlight;
    const run = (async () => {
      try {
        const res = await api('/api/geminidock/guardian' + (refresh ? '?refresh=1' : ''));
        state.dockGuardian = res?.guardian || res || null;
        state.dockGuardianErr = '';
        renderDockGuardianPane();
      } catch (err) {
        state.dockGuardianErr = humanizeError(err);
        renderDockGuardianPane();
        if (refresh) showStatus('加载 Guardian 状态失败：' + state.dockGuardianErr, 'err');
      } finally {
        dockGuardianInFlight = null;
      }
    })();
    dockGuardianInFlight = run;
    return run;
  }

  async function loadDockConversations(refresh = false) {
    if (!refresh && dockConversationsInFlight) return dockConversationsInFlight;
    const run = (async () => {
      try {
        const res = await api('/api/geminidock/conversations' + (refresh ? '?refresh=1' : ''));
        state.dockConversations = res || { total: 0, conversations: [] };
        state.dockConversationsErr = '';
        renderDockConversationsPane();
      } catch (err) {
        state.dockConversationsErr = humanizeError(err);
        renderDockConversationsPane();
        if (refresh) showStatus('加载对话台账失败：' + state.dockConversationsErr, 'err');
      } finally {
        dockConversationsInFlight = null;
      }
    })();
    dockConversationsInFlight = run;
    return run;
  }

  async function loadDockSkills(refresh = false) {
    if (!refresh && dockSkillsInFlight) return dockSkillsInFlight;
    const run = (async () => {
      try {
        const res = await api('/api/geminidock/skills' + (refresh ? '?refresh=1' : ''));
        state.dockSkills = res || { total: 0, visibleCount: 0, isolatedCount: 0, skills: [] };
        state.dockSkillsErr = '';
        renderDockSkillsPane();
      } catch (err) {
        state.dockSkillsErr = humanizeError(err);
        renderDockSkillsPane();
        if (refresh) showStatus('加载本机 Skills 清单失败：' + state.dockSkillsErr, 'err');
      } finally {
        dockSkillsInFlight = null;
      }
    })();
    dockSkillsInFlight = run;
    return run;
  }

  function loadDockControlPlane(refresh = false) {
    loadDockGuardian(refresh);
    if (state.dockCpTab === 'conversations' || refresh) loadDockConversations(refresh);
    if (state.dockCpTab === 'skills' || refresh) loadDockSkills(refresh);
  }

  function renderDockGuardianPane() {
    const host = $('dock-cp-guardian');
    if (!host) return;
    const fl = state.fleet || state.overview?.geminiDockFleet || {};
    const tc = fl.toolchain || state.dockGuardian?.toolchain || null;
    const gd = state.dockGuardian || fl.guardian || null;

    const tcInstalled = !!tc?.installed;
    const tcCmds = Array.isArray(tc?.commands) ? tc.commands : [];
    const tcHtml = `
      <div class="dock-cp-card">
        <div class="dock-cp-head">
          <div class="dock-cp-head-left">
            <b>工具链就绪度</b>
            ${tc ? (tcInstalled ? '<span class="badge pill ok"><i class="b-dot"></i>已就绪</span>' : '<span class="badge warn">未安装</span>') : '<span class="badge">未检测到</span>'}
            ${tc?.binDir ? `<span class="badge mono" data-no-i18n>${esc(tc.binDir)}</span>` : ''}
          </div>
          <div class="dock-cp-chips">
            ${tcCmds.length > 0 ? tcCmds.map((c) => `<span class="badge mono" data-no-i18n>${esc(c)}</span>`).join('') : '<span class="dock-cp-sub">暂无已注册 CLI 命令</span>'}
          </div>
        </div>
      </div>
    `;

    if (!gd && state.dockGuardianErr) {
      host.innerHTML = tcHtml + renderEmptyState('Guardian 接口暂不可用', state.dockGuardianErr);
      return;
    }
    const installed = !!gd?.installed;
    const running = !!gd?.running;
    const mode = String(gd?.mode || 'balanced').toLowerCase();
    const approved24 = Number(gd?.approvedCount24h || 0);
    const blocked24 = Number(gd?.blockedCount24h || 0);
    const approvals = Array.isArray(gd?.recentApprovals) ? gd.recentApprovals : [];

    let statusBadge = '<span class="badge">未安装</span>';
    if (installed && running) statusBadge = '<span class="badge pill ok"><i class="b-dot"></i>运行中</span>';
    else if (installed) statusBadge = '<span class="badge warn">已停止</span>';

    const modes = [
      { id: 'strict', label: '严格 (strict)' },
      { id: 'balanced', label: '均衡 (balanced)' },
      { id: 'auto', label: '自动 (auto)' },
    ];

    const gc = state.dockGcResult;
    let gcBoxHtml = '';
    if (gc) {
      const title = gc._dryRun ? 'GC 预览结果（未删除）' : 'GC 执行完成';
      const summary = gc.summary || gc.message || `扫描 ${Number(gc.scanned ?? gc.total ?? 0)} 项 · 候选/清理 ${Number(gc.removed ?? gc.deleted ?? gc.candidates ?? 0)} 项 · 保留 ${Number(gc.kept ?? gc.retained ?? 0)} 项`;
      gcBoxHtml = `
        <div class="dock-cp-gc-box">
          <strong>${esc(title)}</strong>
          <span class="mono" data-no-i18n>${esc(summary)}</span>
        </div>
      `;
    }

    const auditHtml = approvals.length > 0
      ? `<div class="list">${approvals.map((a) => {
          const dec = String(a.decision || a.action || a.status || 'approved').toLowerCase();
          const isBlocked = dec.includes('block') || dec.includes('deny') || dec.includes('reject');
          const badge = isBlocked ? '<span class="badge err">已拦截</span>' : '<span class="badge ok">已审批</span>';
          const title = a.title || a.cardTitle || a.tool || a.command || a.summary || a.reason || '审批事件';
          const subParts = [];
          if (a.reason && a.reason !== title) subParts.push(esc(a.reason));
          if (a.convId) subParts.push(`<span data-no-i18n>${esc(a.convId)}</span>`);
          if (a.mode) subParts.push(`<span data-no-i18n>${esc(a.mode)}</span>`);
          if (a.timestamp || a.at || a.createdAt) subParts.push(`<span data-no-i18n>${esc(fmtCpTime(a.timestamp || a.at || a.createdAt))}</span>`);
          return `
            <div class="row">
              <div class="who">
                <div class="name" data-no-i18n>${esc(title)}</div>
                ${subParts.length ? `<div class="sub mono">${subParts.join(' · ')}</div>` : ''}
              </div>
              <div class="acts">${badge}</div>
            </div>
          `;
        }).join('')}</div>`
      : renderEmptyState('暂无近期自动审批审计记录');

    host.innerHTML = `
      ${tcHtml}
      <div class="dock-cp-card">
        <div class="dock-cp-head">
          <div class="dock-cp-head-left">
            <b>Guardian 守护进程</b>
            ${statusBadge}
            <span class="badge mono" data-no-i18n>mode: ${esc(mode)}</span>
          </div>
          <div class="dock-cp-toolbar-right">
            <div class="dock-cp-mode-group" role="group" aria-label="Guardian 审批模式">
              ${modes.map((m) => `<button type="button" class="dock-cp-mode-btn ${mode === m.id ? 'on' : ''}" data-guardian-act="mode" data-mode="${m.id}">${m.label}</button>`).join('')}
            </div>
            ${installed
              ? '<button type="button" class="text danger-outline" data-guardian-act="uninstall">卸载 Guardian</button>'
              : '<button type="button" class="text primary" data-guardian-act="install">安装 Guardian</button>'}
          </div>
        </div>
        <div class="fleet-metrics">
          <div class="fleet-metric">
            <span class="fleet-metric-label">守护状态</span>
            <span class="fleet-metric-val">${running ? '运行中' : (installed ? '已停止' : '未安装')}</span>
            <span class="fleet-metric-sub">模式 ${esc(mode)}</span>
          </div>
          <div class="fleet-metric">
            <span class="fleet-metric-label">24h 自动审批</span>
            <span class="fleet-metric-val">${approved24}</span>
            <span class="fleet-metric-sub">放行安全操作</span>
          </div>
          <div class="fleet-metric">
            <span class="fleet-metric-label">24h 拦截次数</span>
            <span class="fleet-metric-val">${blocked24}</span>
            <span class="fleet-metric-sub">高危卡片阻断</span>
          </div>
          <div class="fleet-metric">
            <span class="fleet-metric-label">审计记录</span>
            <span class="fleet-metric-val">${approvals.length}</span>
            <span class="fleet-metric-sub">最近审批流水</span>
          </div>
        </div>
        <div class="dock-cp-toolbar">
          <div class="dock-cp-toolbar-left">
            <button type="button" class="text primary" data-guardian-act="approve-all">审批当前卡片</button>
            <button type="button" class="text" data-guardian-act="gc-preview">预览 GC</button>
            <button type="button" class="text danger-outline" data-guardian-act="gc-exec">执行 GC</button>
          </div>
          <span class="dock-cp-sub">默认策略：保留最近 15 条，清理超过 6 小时的旧归档</span>
        </div>
        ${gcBoxHtml}
      </div>
      <div class="section-block" style="margin-bottom:0">
        <div class="row-head">
          <span class="label">近期自动审批审计</span>
          <span class="badge mono" data-no-i18n>${approvals.length}</span>
        </div>
        ${auditHtml}
      </div>
    `;
  }

  function renderDockConversationsPane() {
    const host = $('dock-cp-conversations');
    if (!host) return;
    if (!state.dockConversations && state.dockConversationsErr) {
      host.innerHTML = renderEmptyState('对话台账暂不可用', state.dockConversationsErr);
      return;
    }
    const data = state.dockConversations || { total: 0, conversations: [] };
    const all = Array.isArray(data.conversations) ? data.conversations : [];
    const filter = state.dockConvFilter || 'all';
    const filtered = all.filter((c) => {
      if (filter === 'dock') return !!c.ownedByGeminiDock;
      if (filter === 'active') return isActiveConvStatus(c.status);
      return true;
    });
    const dockCount = all.filter((c) => c.ownedByGeminiDock).length;
    const activeCount = all.filter((c) => isActiveConvStatus(c.status)).length;

    const rowsHtml = filtered.length > 0
      ? `<div class="list">${filtered.map((c, idx) => {
          const key = c.convId || c.taskId || `conv-${idx}`;
          const actionId = c.taskId || c.convId || '';
          const active = isActiveConvStatus(c.status);
          const expanded = !!state.dockConvExpanded[key];
          const preview = String(c.resultPreview || '').trim();
          const subParts = [];
          if (c.dir) subParts.push(`<span data-no-i18n>${esc(c.dir)}</span>`);
          if (c.createdAt) subParts.push(`<span>创建 ${esc(fmtCpTime(c.createdAt))}</span>`);
          if (c.finishedAt) subParts.push(`<span>结束 ${esc(fmtCpTime(c.finishedAt))}</span>`);
          const previewHtml = preview
            ? (expanded
              ? `<button type="button" class="dock-conv-preview-btn" data-conv-act="toggle-preview" data-key="${esc(key)}">收起结果预览</button><div class="dock-conv-preview-full" data-no-i18n>${esc(preview)}</div>`
              : `<button type="button" class="dock-conv-preview-btn" data-conv-act="toggle-preview" data-key="${esc(key)}"><span class="dock-conv-preview-snippet" data-no-i18n>${esc(preview)}</span><span>展开</span></button>`)
            : '';
          const activeBtns = (active && actionId)
            ? `<button type="button" class="text" data-conv-act="steer" data-id="${esc(actionId)}">纠偏</button><button type="button" class="text danger-outline" data-conv-act="cancel" data-id="${esc(actionId)}">取消</button>`
            : '';
          return `
            <div class="row">
              <div class="who">
                <div class="name" data-no-i18n>
                  ${esc(fmtFleetDir(c.dir) || c.convId || '未命名会话')}
                  ${c.taskId ? `<span class="mono dock-task-id">${esc(c.taskId)}</span>` : ''}
                  ${c.convId && c.convId !== c.taskId ? `<span class="mono dock-task-id">${esc(c.convId)}</span>` : ''}
                </div>
                ${subParts.length ? `<div class="sub mono">${subParts.join(' · ')}</div>` : ''}
                ${previewHtml}
              </div>
              <div class="acts">
                ${c.ownedByGeminiDock ? '<span class="badge accent">AI 工单</span>' : '<span class="badge">普通对话</span>'}
                ${c.model ? fleetModelBadge(c.model) : ''}
                ${fleetStatusBadge(c.status)}
                ${activeBtns}
              </div>
            </div>
          `;
        }).join('')}</div>`
      : renderEmptyState('暂无符合条件的对话记录');

    host.innerHTML = `
      <div class="dock-cp-toolbar">
        <div class="dock-cp-toolbar-left">
          <div class="dock-cp-mode-group" role="group" aria-label="对话筛选">
            <button type="button" class="dock-cp-mode-btn ${filter === 'all' ? 'on' : ''}" data-conv-act="filter" data-filter="all">全部 (${data.total || all.length})</button>
            <button type="button" class="dock-cp-mode-btn ${filter === 'dock' ? 'on' : ''}" data-conv-act="filter" data-filter="dock">AI 工单 (${dockCount})</button>
            <button type="button" class="dock-cp-mode-btn ${filter === 'active' ? 'on' : ''}" data-conv-act="filter" data-filter="active">活跃中 (${activeCount})</button>
          </div>
        </div>
        <div class="dock-cp-toolbar-right">
          <button type="button" class="text ghost" data-conv-act="refresh">刷新台账</button>
        </div>
      </div>
      ${rowsHtml}
    `;
  }

  function renderDockSkillsListOnly() {
    const listHost = $('dock-skills-list');
    if (!listHost) return;
    const data = state.dockSkills || { skills: [] };
    const all = Array.isArray(data.skills) ? data.skills : [];
    const q = String(state.dockSkillsQuery || '').trim().toLowerCase();
    const filter = state.dockSkillsFilter || 'all';
    const filtered = all.filter((s) => {
      if (filter === 'visible' && !s.visibleInGeminiApp) return false;
      if (filter === 'isolated' && !s.isolatedAntiRecursion) return false;
      if (!q) return true;
      return String(s.name || '').toLowerCase().includes(q)
        || String(s.path || '').toLowerCase().includes(q)
        || String(s.targetPath || '').toLowerCase().includes(q);
    });
    if (filtered.length === 0) {
      listHost.innerHTML = renderEmptyState('未找到匹配的本机 Skill');
      return;
    }
    listHost.innerHTML = filtered.map((s) => {
      const tipParts = [];
      if (s.path) tipParts.push(`源路径: ${s.path}`);
      if (s.targetPath) tipParts.push(`目标路径: ${s.targetPath}`);
      const tipText = tipParts.join(' → ');
      return `
        <div class="row">
          <div class="who">
            <div class="name mono" data-no-i18n>${esc(s.name || 'unnamed')}</div>
            <div class="dock-skill-paths mono" data-no-i18n title="${esc(tipText)}">
              ${s.path ? `<span class="dock-skill-path-chip" data-tip="${esc(s.path)}">${esc(s.path)}</span>` : ''}
              ${s.targetPath ? `<span>→</span><span class="dock-skill-path-chip" data-tip="${esc(s.targetPath)}">${esc(s.targetPath)}</span>` : ''}
            </div>
          </div>
          <div class="acts">
            ${s.visibleInGeminiApp ? '<span class="badge ok">Gemini.app 可见</span>' : '<span class="badge">未暴露</span>'}
            ${s.inAgentsDir ? '<span class="badge mono" data-no-i18n>.agents</span>' : ''}
            ${s.isolatedAntiRecursion ? '<span class="badge warn">防递归隔离</span>' : ''}
            ${s.path ? `<button type="button" class="text ghost" data-skill-copy="${esc(s.path)}">复制路径</button>` : ''}
          </div>
        </div>
      `;
    }).join('');
  }

  function renderDockSkillsPane() {
    const host = $('dock-cp-skills');
    if (!host) return;
    if (!state.dockSkills && state.dockSkillsErr) {
      host.innerHTML = renderEmptyState('本机 Skills 清单暂不可用', state.dockSkillsErr);
      return;
    }
    const data = state.dockSkills || { total: 0, visibleCount: 0, isolatedCount: 0, skills: [] };
    const total = Number(data.total ?? (data.skills || []).length);
    const visible = Number(data.visibleCount ?? 0);
    const isolated = Number(data.isolatedCount ?? 0);
    const filter = state.dockSkillsFilter || 'all';

    host.innerHTML = `
      <div class="fleet-metrics" style="grid-template-columns:repeat(3,minmax(0,1fr))">
        <div class="fleet-metric">
          <span class="fleet-metric-label">本机 Skills 总数</span>
          <span class="fleet-metric-val">${total}</span>
          <span class="fleet-metric-sub">已扫描技能目录</span>
        </div>
        <div class="fleet-metric">
          <span class="fleet-metric-label">Gemini.app 可见</span>
          <span class="fleet-metric-val">${visible}</span>
          <span class="fleet-metric-sub">可直接调用</span>
        </div>
        <div class="fleet-metric">
          <span class="fleet-metric-label">防递归隔离</span>
          <span class="fleet-metric-val">${isolated}</span>
          <span class="fleet-metric-sub">子代理安全隔离</span>
        </div>
      </div>
      <div class="dock-cp-toolbar">
        <div class="dock-cp-toolbar-left">
          <input type="search" class="set-field dock-skills-search" id="dock-skills-search" placeholder="按名称或路径筛选 Skills…" value="${esc(state.dockSkillsQuery || '')}">
          <div class="dock-cp-mode-group" role="group" aria-label="Skills 筛选">
            <button type="button" class="dock-cp-mode-btn ${filter === 'all' ? 'on' : ''}" data-skill-filter="all">全部</button>
            <button type="button" class="dock-cp-mode-btn ${filter === 'visible' ? 'on' : ''}" data-skill-filter="visible">可见 (${visible})</button>
            <button type="button" class="dock-cp-mode-btn ${filter === 'isolated' ? 'on' : ''}" data-skill-filter="isolated">已隔离 (${isolated})</button>
          </div>
        </div>
        <div class="dock-cp-toolbar-right">
          <button type="button" class="text ghost" data-skill-act="refresh">刷新清单</button>
        </div>
      </div>
      <div class="list" id="dock-skills-list"></div>
    `;
    renderDockSkillsListOnly();
  }

  async function loadDock(refresh = false) {
    if (!refresh && dockInFlight) return dockInFlight;
    const btn = $('btn-dock-check');
    if (refresh && btn) setBtnBusy(btn, true, '检测中…');
    loadGeminiDockFleet(refresh);
    loadDockControlPlane(refresh);
    const run = (async () => {
      try {
        const snap = await api('/api/dock' + (refresh ? '?refresh=1' : ''));
        state.dock = snap;
        renderDock();
        renderDockFleet();
        if (refresh) showStatus('已完成子代理环境检测', 'ok');
      } catch (err) {
        showStatus('加载子代理状态失败：' + humanizeError(err), 'err');
      } finally {
        if (refresh && btn) setBtnBusy(btn, false);
        dockInFlight = null;
      }
    })();
    dockInFlight = run;
    return run;
  }

  function renderDock() {
    const snap = state.dock;
    if (!snap) return;
    syncDockNavBadge(snap);

    const plat = snap.platform || {};
    const pool = snap.pool || { slots: [] };
    const health = snap.health || {};
    const running = snap.runningTasks || [];
    const queued = snap.queuedTasks || [];
    const recent = snap.recentTasks || [];

    // 顶部告警/引导横幅
    const banner = $('dock-alert-banner');
    if (banner) {
      if (!plat.supported) {
        banner.hidden = false;
        banner.innerHTML = `
          <div class="dock-alert warn">
            <div class="dock-alert-text">
              <b>不支持本地 Gemini.app 驱动</b>
              <span>${esc(plat.unsupportedMsg || '需 Apple Silicon macOS 15+')}</span>
            </div>
          </div>`;
      } else if (!plat.appInstalled) {
        banner.hidden = false;
        banner.innerHTML = `
          <div class="dock-alert warn">
            <div class="dock-alert-text">
              <b>未安装 Gemini.app</b>
              <span>请先安装并登录 /Applications/Gemini.app。</span>
            </div>
          </div>`;
      } else if (health.paused) {
        banner.hidden = false;
        banner.innerHTML = `
          <div class="dock-alert err">
            <div class="dock-alert-text">
              <b>已触发停工熔断（${esc(health.pause?.reason || 'paused')}）</b>
              <span>排查权限或挂载后恢复派发。</span>
            </div>
            <div class="dock-alert-acts">
              <button type="button" class="text primary" data-dock-banner="resume">恢复派发</button>
            </div>
          </div>`;
      } else if (!plat.helperBuilt) {
        banner.hidden = false;
        banner.innerHTML = `
          <div class="dock-alert warn">
            <div class="dock-alert-text">
              <b>辅助助手未编译</b>
              <span>${plat.swiftcPath ? '点击右侧即可编译。' : '请先运行 xcode-select --install。'}</span>
            </div>
            <div class="dock-alert-acts">
              <button type="button" class="text primary" data-dock-banner="build-helper">编译助手</button>
            </div>
          </div>`;
      } else if (snap.trusted === false) {
        banner.hidden = false;
        banner.innerHTML = `
          <div class="dock-alert err">
            <div class="dock-alert-text">
              <b>缺少辅助功能权限</b>
              <span>在「系统设置 → 隐私与安全性 → 辅助功能」勾选 AgyMate 与助手。</span>
            </div>
            <div class="dock-alert-acts">
              <button type="button" class="text" data-dock-banner="recheck">重新检测</button>
            </div>
          </div>`;
      } else {
        banner.hidden = true;
        banner.innerHTML = '';
      }
    }

    // 4 KPI Cards
    const kpiHost = $('dock-kpis');
    if (kpiHost) {
      const appVal = !plat.supported ? '不支持' : !plat.appInstalled ? '未安装' : plat.appRunning ? '运行中' : '待唤醒';
      const appSub = plat.appRunning
        ? `<span>已运行 ${esc(fmtDockSec(plat.appUptimeSec))}</span>${snap.activeUserAlias ? ` · <span data-no-i18n>${esc(snap.activeUserAlias)}</span>` : ''}`
        : (snap.activeUserAlias ? `<span>账号</span> <span data-no-i18n>${esc(snap.activeUserAlias)}</span>` : '派活时纯后台拉起');
      const attnCount = running.filter((t) => t.app_state === 'needs_attention').length;
      const medSec = Number(health.convStatusMedianSec || 0);
      kpiHost.innerHTML = `
        <div class="kpi">
          <div class="kpi-head"><span class="kpi-label">Gemini.app</span></div>
          <div class="kpi-val"><b>${esc(appVal)}</b></div>
          <span class="kpi-sub">${appSub}</span>
        </div>
        <div class="kpi">
          <div class="kpi-head"><span class="kpi-label">复用槽位池</span></div>
          <div class="kpi-val"><b>${pool.idle || 0}</b><span class="u">/ ${pool.total || 0}</span></div>
          <span class="kpi-sub">运行 ${pool.busy || 0} · 保留 ${pool.reserved || 0} · 异常 ${pool.unhealthy || 0}</span>
        </div>
        <div class="kpi">
          <div class="kpi-head"><span class="kpi-label">活跃任务</span></div>
          <div class="kpi-val"><b>${running.length}</b>${queued.length ? `<span class="u">+${queued.length}</span>` : ''}</div>
          <span class="kpi-sub">${attnCount > 0 ? `等待确认 ${attnCount} 件` : `最近记录 ${recent.length} 件`}</span>
        </div>
        <div class="kpi">
          <div class="kpi-head"><span class="kpi-label">AX 健康度</span></div>
          <div class="kpi-val"><b>${medSec > 0 ? medSec.toFixed(1) + 's' : '--'}</b></div>
          <span class="kpi-sub">${health.slow ? '响应偏慢' : '状态正常'} · 自动重启 ${health.restartCount || 0} 次</span>
        </div>
      `;
    }

    // 已连接父目录列表
    const foldersHost = $('dock-folders-list');
    if (foldersHost) {
      const folders = snap.connectedFolders || [];
      if (folders.length === 0) {
        foldersHost.innerHTML = renderEmptyState('暂无已连接父目录');
      } else {
        foldersHost.innerHTML = folders.map((f) => `
          <div class="row">
            <div class="who">
              <div class="name mono" data-no-i18n>${esc(f)}</div>
              <div class="sub"><span>当前激活账号</span> ${snap.activeUserAlias ? `<span data-no-i18n>${esc(snap.activeUserAlias)}</span>` : '<span>默认</span>'} <span>已授权</span></div>
            </div>
            <div class="acts">
              <button type="button" class="text ghost" data-dock-folder-act="prepare" data-dir="${esc(f)}">预建 2 槽</button>
              <button type="button" class="text" data-dock-folder-act="dispatch" data-dir="${esc(f)}">派活</button>
            </div>
          </div>
        `).join('');
      }
    }

    // 槽位池
    const poolMeta = $('dock-pool-meta');
    if (poolMeta) {
      poolMeta.innerHTML = `<span class="badge mono">${esc(snap.stateDir || '')}</span>`;
    }
    const poolHost = $('dock-pool-list');
    if (poolHost) {
      const slots = pool.slots || [];
      if (slots.length === 0) {
        poolHost.innerHTML = renderEmptyState('暂无复用槽位');
      } else {
        poolHost.innerHTML = slots.map((sl) => {
          let pill = '<span class="badge pill ok"><i class="b-dot"></i>空闲</span>';
          if (sl.status === 'busy') pill = `<span class="badge pill accent"><i class="b-dot"></i>运行中 · PID ${sl.busyPid}</span>`;
          else if (sl.status === 'reserved') pill = `<span class="badge pill warn"><i class="b-dot"></i>保留 ${fmtDockSec(sl.reservedLeftSec)}</span>`;
          else if (sl.status === 'unhealthy') pill = `<span class="badge pill err"><i class="b-dot"></i>异常 (${esc(sl.lastOutcome || 'unfinished')})</span>`;

          const titleText = sl.convTitle ? `${sl.convTitle} (${sl.convId})` : sl.convId;
          return `
            <div class="row">
              <div class="who">
                <div class="name mono" data-no-i18n>${esc(titleText)}</div>
                <div class="sub"><span>挂载</span> <span data-no-i18n>${esc(sl.mountDir || '-')}</span> · <span>累计 ${sl.turns || 0} 轮</span>${sl.taskId ? ` · <span>任务</span> <span data-no-i18n>${esc(sl.taskId)}</span>` : ''}</div>
              </div>
              <div class="acts">
                ${pill}
                ${sl.status !== 'busy' ? `<button type="button" class="text ghost" data-dock-slot-act="followup" data-cid="${esc(sl.convId)}" data-dir="${esc(sl.mountDir || '')}">追问</button>` : ''}
                ${(sl.status === 'reserved' || sl.status === 'unhealthy') ? `<button type="button" class="text ghost" data-dock-slot-act="reset" data-cid="${esc(sl.convId)}">释放回池</button>` : ''}
                ${sl.status !== 'busy' ? `<button type="button" class="text ghost" data-dock-slot-act="remove" data-cid="${esc(sl.convId)}">移出池</button>` : ''}
              </div>
            </div>
          `;
        }).join('');
      }
    }

    // 任务列表（排队 + 运行中 + 最近历史）
    const tasksMeta = $('dock-tasks-meta');
    if (tasksMeta) {
      tasksMeta.innerHTML = `<span class="badge">共 ${queued.length + running.length + recent.length} 条</span>`;
    }
    const tasksHost = $('dock-tasks-list');
    if (tasksHost) {
      const combined = [
        ...queued.map((t) => ({ ...t, _group: 'queued' })),
        ...running.map((t) => ({ ...t, _group: 'running' })),
        ...recent.map((t) => ({ ...t, _group: 'recent' })),
      ];
      if (combined.length === 0) {
        tasksHost.innerHTML = renderEmptyState('暂无任务记录');
      } else {
        const nowSec = Date.now() / 1000;
        tasksHost.innerHTML = combined.map((t) => {
          const isRunning = t._group === 'running';
          const isQueued = t._group === 'queued';
          let badge = '<span class="badge">未知</span>';
          if (isQueued) badge = '<span class="badge pill">排队中</span>';
          else if (isRunning && t.app_state === 'needs_attention') badge = '<span class="badge pill warn"><i class="b-dot"></i>等待确认</span>';
          else if (isRunning) badge = '<span class="badge pill accent"><i class="b-dot"></i>运行中</span>';
          else if (t.status === 'done') badge = '<span class="badge pill ok"><i class="b-dot"></i>已完成</span>';
          else if (t.status === 'timeout') badge = '<span class="badge pill warn">超时</span>';
          else if (t.status === 'cancelled') badge = '<span class="badge">已取消</span>';
          else badge = `<span class="badge pill err">失败${t.exit_code ? ` (${t.exit_code})` : ''}</span>`;

          const durSec = t.elapsed_sec != null
            ? t.elapsed_sec
            : (isRunning || isQueued)
              ? Math.max(0, nowSec - Number(t.dispatched_at || t.started_ts || nowSec))
              : 0;
          const extras = [];
          if (t.conv_id) extras.push(`<span>会话</span> <span data-no-i18n>${esc(t.conv_id)}</span>`);
          if (t.continue_count > 0) extras.push(`<span>续跑 ${t.continue_count}</span>`);
          if (t.steered > 0) extras.push(`<span>插话 ${t.steered}</span>`);
          if (t.extended > 0) extras.push(`<span>延时 ${t.extended}</span>`);
          if (t.error) extras.push(`<span data-no-i18n>${esc(t.error)}</span>`);

          return `
            <div class="row">
              <div class="who">
                <div class="name" data-no-i18n>${esc(t.conv_title || t.task_id)} <span class="mono dock-task-id">${esc(t.task_id)}</span></div>
                <div class="sub mono">${t.dir ? `<span data-no-i18n>${esc(t.dir)}</span> · ` : ''}<span>耗时 ${esc(fmtDockSec(durSec))}</span>${extras.length ? ' · ' + extras.join(' · ') : ''}</div>
              </div>
              <div class="acts">
                ${badge}
                <button type="button" class="text ghost" data-dock-task-act="view" data-tid="${esc(t.task_id)}">查看结果</button>
                ${isRunning ? `<button type="button" class="text ghost" data-dock-task-act="steer" data-tid="${esc(t.task_id)}" data-cid="${esc(t.conv_id || '')}">插话</button>` : ''}
                ${(isRunning || isQueued) ? `<button type="button" class="text danger" data-dock-task-act="stop" data-tid="${esc(t.task_id)}" data-cid="${esc(t.conv_id || '')}">停止</button>` : ''}
                ${(!isRunning && !isQueued && t.conv_id) ? `<button type="button" class="text ghost" data-dock-task-act="followup" data-cid="${esc(t.conv_id)}" data-dir="${esc(t.dir || '')}">继续追问</button>` : ''}
              </div>
            </div>
          `;
        }).join('');
      }
    }
    syncActiveTipAfterRender();
  }

  function openDockDispatchModal(preset = {}) {
    const modal = $('dock-dispatch-modal');
    if (!modal) return;
    $('dd-error').hidden = true;
    $('dd-dir').value = preset.dir || (state.dock?.connectedFolders?.[0] || '');
    $('dd-conv-id').value = preset.convId || '';
    $('dd-conv-title').value = preset.convTitle || '';
    $('dd-timeout').value = state.config?.dock?.defaultTimeoutMin || 15;
    $('dd-brief').value = preset.briefText || '';
    const mountHint = $('dd-mount-hint');
    if (mountHint) {
      mountHint.textContent = '';
      mountHint.hidden = true;
    }
    $('dd-title').textContent = preset.convId ? `同一对话追问 (${preset.convId})` : '派发后台任务';
    setSwitch('dd-quality-gate', false);
    setSwitch('dd-allow-menu', false);
    openModal(modal, preset.dir ? $('dd-brief') : $('dd-dir'));
  }

  function openDockPrepareModal(defaultDir = '') {
    const modal = $('dock-prepare-modal');
    if (!modal) return;
    $('dp-error').hidden = true;
    $('dp-dir').value = defaultDir || (state.dock?.connectedFolders?.[0] || '');
    $('dp-count').value = 2;
    openModal(modal, $('dp-dir'));
  }

  async function openDockTaskResult(taskId) {
    try {
      const art = await api('/api/dock/tasks/' + encodeURIComponent(taskId));
      const t = art.task || {};
      const bodyHtml = `
        <div class="dtl-grid">
          <div class="dtl-row"><span class="dtl-k">任务 ID</span><span class="dtl-val mono">${esc(t.task_id || taskId)}</span></div>
          <div class="dtl-row"><span class="dtl-k">状态</span><span class="dtl-val">${esc(t.status || '-')} (${esc(t.app_state || '-')})</span></div>
          <div class="dtl-row"><span class="dtl-k">会话 ID</span><span class="dtl-val mono">${esc(t.conv_id || '-')}</span></div>
          <div class="dtl-row"><span class="dtl-k">目录</span><span class="dtl-val mono">${esc(t.dir || '-')}</span></div>
          <div class="dtl-row"><span class="dtl-k">结果状态</span><span class="dtl-val">${art.resultDone ? '已完成 (DONE)' : esc(art.resultNote || '尚未生成')}</span></div>
        </div>
        <div class="dtl-block-gap">
          <div class="dtl-section-title">result.md 输出</div>
          <pre class="dock-pre">${esc(art.resultText || '（暂无 result.md 输出）')}</pre>
        </div>
        ${art.briefText ? `
        <div class="dtl-block-gap">
          <div class="dtl-section-title">brief.md 任务书</div>
          <pre class="dock-pre">${esc(art.briefText)}</pre>
        </div>` : ''}
      `;
      const actions = [];
      if (art.resultText) {
        actions.push({ label: '复制结果', onClick: () => copyText(art.resultText, 'result.md') });
      }
      if (t.result_path) {
        actions.push({ label: '复制路径', onClick: () => copyText(t.result_path, '结果路径') });
      }
      if (t.conv_id) {
        actions.push({
          label: '继续追问',
          cls: 'primary',
          closeOnDone: true,
          onClick: () => openDockDispatchModal({ dir: t.dir, convId: t.conv_id }),
        });
      }
      openDetailModal({
        title: t.conv_title || `任务 ${taskId}`,
        sub: t.result_path || '',
        bodyHtml,
        actions,
      });
    } catch (err) {
      showStatus('读取任务结果失败：' + humanizeError(err), 'err');
    }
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

  // ---- 视图 3.6：算力 (Colab 云端模型工作台，吸收 colab-playground) ----
  function syncColabNavBadge(wbSnap) {
    const badge = $('badge-colab');
    if (!badge) return;
    if (!wbSnap) {
      badge.hidden = true;
      return;
    }
    const activeDeps = (wbSnap.deployments || []).filter((d) => ['provisioning', 'running', 'ready'].includes(d.state)).length;
    const activeVMs = Number(wbSnap.pool?.assignmentsCount || 0) || (wbSnap.sessions || []).filter((s) => s.status === 'ready').length;
    const n = Math.max(activeDeps, activeVMs);
    if (n > 0) {
      badge.textContent = String(n);
      badge.className = 'opt-badge';
      badge.hidden = false;
    } else {
      badge.hidden = true;
    }
  }

  async function loadColabWorkbench(refresh = false) {
    if (!refresh && colabInFlight) return colabInFlight;
    const run = (async () => {
      try {
        const data = await api(`/api/colab/workbench${refresh ? '?refresh=1' : ''}`);
        state.colabWB = data;
        renderColabWorkbench();
      } catch (err) {
        showStatus('加载 Colab 云算力工作台失败：' + humanizeError(err), 'err');
      } finally {
        colabInFlight = null;
      }
    })();
    colabInFlight = run;
    return run;
  }

  function fmtDeadlineCountdown(epoch) {
    if (!epoch || epoch <= 0) return '--';
    const sec = epoch - Math.floor(Date.now() / 1000);
    if (sec <= 0) return '已到期';
    const hrs = Math.floor(sec / 3600);
    const mins = Math.floor((sec % 3600) / 60);
    return hrs > 0 ? `${hrs}h ${mins}m` : `${Math.max(1, mins)}m`;
  }

  function renderColabInspectBox() {
    const box = $('cw-inspect-result');
    if (!box) return;
    const insp = state.colabInspect;
    if (!insp) {
      box.hidden = true;
      box.innerHTML = '';
      return;
    }
    box.hidden = false;
    const previews = (insp.previews || []).map((p) => {
      if (p.fits && p.choice) {
        const c = p.choice;
        return `<div class="cw-fit-pill ok">
          <div><b>${esc(p.profile)}</b> <span class="badge ok mono">${esc(c.quant)}</span></div>
          <div class="sub mono">Ctx ${c.ctx} · KV ${esc(c.kv)} · ~${(c.estimateMib / 1024).toFixed(1)} GiB</div>
        </div>`;
      }
      return `<div class="cw-fit-pill no">
        <div><b>${esc(p.profile)}</b> <span class="badge">显存不足</span></div>
        <div class="sub">建议换更大显存卡</div>
      </div>`;
    }).join('');
    const mmNote = (insp.mmproj || []).length ? ` · 含视觉编码器 (${esc(insp.mmproj[0].path)})` : '';
    box.innerHTML = `
      <div><b>${esc(insp.repo)}</b> · 发现 ${(insp.variants || []).length} 个 GGUF 量化档位${mmNote}</div>
      <div class="cw-inspect-grid">${previews}</div>`;
  }

  function renderColabWorkbench() {
    const wb = state.colabWB;
    if (!wb) return;
    syncColabNavBadge(wb);

    const cli = wb.cli || {};
    const pool = wb.pool || {};
    const sessions = wb.sessions || [];
    const deps = wb.deployments || [];
    const tunnels = wb.tunnels || [];
    const presets = wb.presets || [];

    const cliPill = $('colab-wb-cli-pill');
    if (cliPill) {
      if (cli.ready) {
        cliPill.textContent = `colab ${cli.colabVersion || 'ok'} · SSH 就绪`;
        cliPill.className = 'badge ok mono';
      } else {
        cliPill.textContent = cli.colabInstalled ? `colab ${cli.colabVersion || '?'} 待升级` : '未装 google-colab-cli';
        cliPill.className = 'badge warn mono';
      }
    }

    const banner = $('colab-cli-banner');
    if (banner) {
      if (!cli.ready) {
        const hint = cli.installHint || "uv tool install 'google-colab-cli>=0.8.1'";
        const rawErr = cli.error || '安装后执行 colab login 即可挂载云端模型。';
        const cleanErr = rawErr.replace(/\s*[（(]运行\s*`[^`]+`[）)]\s*$/, '').trim();
        const hintHashIdx = hint.indexOf(' # ');
        const hintCmd = hintHashIdx >= 0 ? hint.slice(0, hintHashIdx) : hint;
        const hintComment = hintHashIdx >= 0 ? hint.slice(hintHashIdx + 1) : '';
        banner.hidden = false;
        banner.innerHTML = `<div class="dock-alert warn">
          <div class="dock-alert-text">
            <b>需安装 google-colab-cli (&gt;=0.8.1) 与 SSH 客户端</b>
            <span>${esc(cleanErr)}</span>
            <span class="mono dock-alert-cmd"><code data-no-i18n>${esc(hintCmd)}</code>${hintComment ? ` <span>${esc(hintComment)}</span>` : ''}</span>
          </div>
          <div class="dock-alert-acts">
            <button type="button" class="text" data-copy-text="${esc(hint)}" data-copy-label="安装命令">复制安装命令</button>
            <button type="button" class="text primary" data-cw-recheck="1">重新检测</button>
          </div>
        </div>`;
      } else {
        banner.hidden = true;
        banner.innerHTML = '';
      }
    }

    const activeVMs = Number(pool.assignmentsCount || 0);
    const activeTunnels = tunnels.filter((t) => t.state === 'open' || t.state === 'starting').length;
    const readyDeps = deps.filter((d) => d.state === 'ready' || d.state === 'done').length;
    const kpiHost = $('colab-wb-kpis');
    if (kpiHost) {
      const balText = pool.ok ? `${Number(pool.currentBalance || 0).toFixed(1)} CCU` : '--';
      const valSub = pool.ok ? `约 ${fmtMoney(pool.estimatedValueUsd || 0)} · 月基 ${Math.round(pool.monthlyAllowance || 2000)} CCU` : '未绑定账号';
      const rateText = pool.ok ? `${Number(pool.consumptionRateHourly || 0).toFixed(2)}/h` : '--';
      const rateSub = pool.hoursUntilEmpty > 0 ? `预计续航 ${pool.hoursUntilEmpty.toFixed(1)}h` : '当前空闲';
      kpiHost.innerHTML = `
        <div class="kpi"><div class="kpi-head"><span class="kpi-label">总 CCU 余额</span></div><div class="kpi-val"><b>${esc(balText)}</b></div><span class="kpi-sub">${esc(valSub)}</span></div>
        <div class="kpi"><div class="kpi-head"><span class="kpi-label">实时燃速</span></div><div class="kpi-val"><b>${esc(rateText)}</b></div><span class="kpi-sub">${esc(rateSub)}</span></div>
        <div class="kpi"><div class="kpi-head"><span class="kpi-label">活跃云端 GPU</span></div><div class="kpi-val"><b>${activeVMs}</b><span class="u">台</span></div><span class="kpi-sub">受管 ${sessions.filter((s) => s.status === 'ready').length} 台 · 孤儿 ${Number(pool.orphanCount || 0)} 台</span></div>
        <div class="kpi"><div class="kpi-head"><span class="kpi-label">本地挂载端点</span></div><div class="kpi-val"><b>${activeTunnels}</b><span class="u">条</span></div><span class="kpi-sub">就绪部署 ${readyDeps} 个 · 127.0.0.1</span></div>`;
    }

    const presetBar = $('colab-presets-bar');
    if (presetBar) {
      presetBar.innerHTML = presets.map((p) => `
        <button type="button" class="cw-preset-chip"
          data-cw-preset-repo="${esc(p.repo)}"
          data-cw-preset-gpu="${esc(p.recommendedGpu)}"
          data-cw-preset-vram="${Number(p.minVramGib || 0)}"
          data-cw-preset-ctx="${Number(p.defaultCtx || 0)}"
          data-tip="${esc(p.description)}">
          <span>${esc(p.name)}</span>
          <span class="tag">${esc(p.recommendedGpu)} · ${esc(p.tag)}</span>
        </button>`).join('');
    }

    renderColabInspectBox();

    const depMeta = $('colab-deployments-meta');
    if (depMeta) depMeta.innerHTML = `<span class="badge mono">${deps.length} 条记录</span>`;
    const depList = $('colab-deployments-list');
    if (depList) {
      if (!deps.length) {
        depList.innerHTML = renderEmptyState('暂无模型部署');
      } else {
        depList.innerHTML = deps.map((d) => {
          const isReady = d.state === 'ready' || d.state === 'done';
          const isFail = d.state === 'failed';
          const isStop = d.state === 'stopped';
          const cls = isReady ? 'ok' : isFail ? 'err' : isStop ? '' : 'warn';
          const pct = Math.max(4, Math.min(100, Math.round(Number(d.progress || 0) * 100)));
          const title = d.kind === 'notebook-job' ? (d.notebookUrl || d.id) : (d.repo || d.id);
          const payloadJSON = JSON.stringify({ model: d.alias || 'colab-gguf', messages: [{ role: 'user', content: 'Hello' }] });
          const curlSnippet = d.openaiBaseUrl
            ? `curl ${shellQuote(d.openaiBaseUrl + '/chat/completions')} -H 'Content-Type: application/json' -d ${shellQuote(payloadJSON)}`
            : '';
          const envSnippet = d.openaiBaseUrl
            ? `export OPENAI_BASE_URL=${shellQuote(d.openaiBaseUrl)}\nexport OPENAI_API_KEY=${shellQuote(d.hasApiKey ? 'YOUR_KEY' : 'colab-local')}`
            : '';
          const endpointHtml = isReady ? `
            <div class="cw-endpoint-bar">
              ${d.openaiBaseUrl ? `<span class="cw-endpoint-code">${esc(d.openaiBaseUrl)}</span>
                <button type="button" class="text" data-copy-text="${esc(d.openaiBaseUrl)}" data-copy-label="OpenAI Base URL">复制 Base URL</button>
                <button type="button" class="text" data-copy-text="${esc(envSnippet)}" data-copy-label="接入环境变量">复制配置</button>
                <button type="button" class="text ghost" data-copy-text="${esc(curlSnippet)}" data-copy-label="curl 测试命令">复制 curl</button>` : ''}
              ${d.webUiUrl ? `<button type="button" class="text ghost" data-open-ext="${esc(d.webUiUrl)}">${d.kind === 'notebook-job' ? '打开产物目录' : '打开 Web 对话'}</button>` : ''}
            </div>` : '';
          const stopBtn = (!isStop && !isFail)
            ? `<button type="button" class="text danger-outline" data-cw-dep-stop="${esc(d.id)}">停止并释放 VM</button>`
            : '';
          const depSubParts = [
            `<span data-no-i18n>${esc(d.gpu || 'GPU')}</span>`,
            d.quant ? `<span data-no-i18n>${esc(d.quant)}</span>` : '',
            d.stage ? `<span data-no-i18n>${esc(d.stage)}</span>` : '',
            d.session ? `<span>会话</span> <span data-no-i18n>${esc(d.session)}</span>` : '',
            (d.message || d.lastError) ? `<span data-no-i18n>${esc(d.message || d.lastError)}</span>` : '',
          ].filter(Boolean);
          return `<div class="row">
            <div class="who">
              <div class="name">
                <span class="badge pill ${cls}">${esc(localizeColabState(d.state))}</span>
                <span class="mono" data-no-i18n>${esc(title)}</span>
              </div>
              <div class="sub mono">${depSubParts.join(' · ')}</div>
              ${!isStop ? `<div class="cw-prog-track"><div class="cw-prog-fill ${cls}" style="width:${pct}%"></div></div>` : ''}
              ${endpointHtml}
            </div>
            <div class="acts">${stopBtn}</div>
          </div>`;
        }).join('');
      }
    }

    const sessMeta = $('colab-sessions-meta');
    const unmanaged = (pool.sessions || []).filter((ps) => !sessions.some((ms) => ms.name === ps.name && ms.status === 'ready'));
    if (sessMeta) {
      sessMeta.innerHTML = `<span class="badge mono">受管 ${sessions.filter((s) => s.status === 'ready').length} · 外部/孤儿 ${unmanaged.length}</span>`;
    }
    const sessList = $('colab-sessions-list');
    if (sessList) {
      const rows = [];
      for (const s of sessions) {
        const cls = s.status === 'ready' ? 'ok' : s.status === 'failed' ? 'err' : s.status === 'stopped' ? '' : 'warn';
        const gpuLabel = s.actualGpu || s.requestedGpu || 'GPU';
        const vramTxt = s.vramGib > 0 ? `${s.vramGib.toFixed(0)} GiB` : '';
        const guardParts = [
          `<span data-no-i18n>${esc(gpuLabel + (vramTxt ? ` ${vramTxt}` : ''))}</span>`,
          s.region ? `<span data-no-i18n>${esc(s.region)}</span>` : '',
          s.deadlineEpoch ? `<span>看门狗余 ${esc(fmtDeadlineCountdown(s.deadlineEpoch))}</span>` : '',
          s.idleTimeoutMin ? `<span>空闲 ${esc(s.idleTimeoutMin)}m 释放</span>` : '',
          s.spendingCapCcu > 0 ? `<span>上限 ${esc(s.spendingCapCcu)} CCU</span>` : '',
          s.balanceFloorCcu > 0 ? `<span>底线 ${esc(s.balanceFloorCcu)} CCU</span>` : '',
        ].filter(Boolean);
        const sessSubHtml = guardParts.length
          ? guardParts.join(' · ')
          : (s.lastError ? `<span data-no-i18n>${esc(s.lastError)}</span>` : '<span>受管会话</span>');
        rows.push(`<div class="row">
          <div class="who">
            <div class="name">
              <span class="badge pill ${cls}">${esc(localizeColabState(s.status))}</span>
              <span class="mono" data-no-i18n>${esc(s.name)}</span>
            </div>
            <div class="sub">${sessSubHtml}</div>
          </div>
          <div class="acts">
            ${s.status === 'ready' ? `
              <button type="button" class="text" data-cw-sess-extend="${esc(s.name)}">+2h 续时</button>
              <button type="button" class="text" data-cw-sess-fwd="${esc(s.name)}">填转发</button>
              <button type="button" class="text danger-outline" data-cw-sess-stop="${esc(s.name)}">停止计费</button>` : ''}
          </div>
        </div>`);
      }
      for (const ps of unmanaged) {
        const extParts = [
          `<span data-no-i18n>${esc(ps.accelerator || 'GPU')}</span>`,
          ps.account ? `<span data-no-i18n>${esc(ps.account)}</span>` : '',
          '<span>非工作台托管实例 · 消耗 CCU 中</span>',
        ].filter(Boolean);
        rows.push(`<div class="row">
          <div class="who">
            <div class="name">
              <span class="badge pill ${ps.orphan ? 'err' : 'warn'}">${ps.orphan ? '孤儿 VM' : '外部运行中'}</span>
              <span class="mono" data-no-i18n>${esc(ps.name || ps.endpoint)}</span>
            </div>
            <div class="sub">${extParts.join(' · ')}</div>
          </div>
        </div>`);
      }
      sessList.innerHTML = rows.length ? rows.join('') : renderEmptyState('暂无运行中的 GPU');
    }

    const tunList = $('colab-tunnels-list');
    if (tunList) {
      if (!tunnels.length) {
        tunList.innerHTML = renderEmptyState('暂无端口转发');
      } else {
        tunList.innerHTML = tunnels.map((t) => {
          const cls = t.state === 'open' ? (t.healthy ? 'ok' : 'warn') : t.state === 'failed' ? 'err' : 'warn';
          const tunSubParts = [
            t.label ? `<span data-no-i18n>${esc(t.label)}</span>` : '<span>SSH 回环转发</span>',
            t.reconnects > 0 ? `<span>重连 ${t.reconnects} 次</span>` : '',
            t.lastError ? `<span data-no-i18n>${esc(t.lastError)}</span>` : '',
          ].filter(Boolean);
          return `<div class="row">
            <div class="who">
              <div class="name">
                <span class="badge pill ${cls}">${esc(localizeColabState(t.state))}${t.healthy ? ' · 健康' : ''}</span>
                <span class="mono" data-no-i18n>${esc(t.localUrl)} → ${esc(t.session)}:${t.remotePort}</span>
              </div>
              <div class="sub">${tunSubParts.join(' · ')}</div>
            </div>
            <div class="acts">
              <button type="button" class="text" data-copy-text="${esc(t.localUrl)}" data-copy-label="本地地址">复制地址</button>
              <button type="button" class="text ghost" data-open-ext="${esc(t.localUrl)}">打开</button>
              <button type="button" class="text danger-outline" data-cw-tun-stop="${esc(t.id)}">关闭隧道</button>
            </div>
          </div>`;
        }).join('');
      }
    }
  }

  function openColabStartModal() {
    const errBox = $('cs-error');
    if (errBox) errBox.hidden = true;
    openModal($('colab-start-modal'), $('cs-gpu'));
  }

  // ---- 视图 3.7：权益 (Google AI Ultra 全家桶权益宝库 + GCP/API 防反薅工作台) ----
  function syncPerksNavBadge(snap) {
    const badge = $('badge-perks');
    if (!badge) return;
    if (!snap || !snap.roi) {
      badge.hidden = true;
      return;
    }
    let todo = 0;
    if (!snap.roi.gcpClaimedThisMonth) todo++;
    if (!snap.gcloud?.hasBudgetGuard) todo++;
    if (todo > 0) {
      badge.textContent = String(todo);
      badge.className = 'opt-badge warn';
      badge.hidden = false;
    } else {
      badge.hidden = true;
    }
  }

  async function loadPerks(refresh = false) {
    if (!refresh && perksInFlight) return perksInFlight;
    const run = (async () => {
      try {
        const data = await api(`/api/perks${refresh ? '?refresh=1' : ''}`);
        state.perks = data;
        renderPerks();
      } catch (err) {
        showStatus('加载权益页失败：' + humanizeError(err), 'err');
      } finally {
        perksInFlight = null;
      }
    })();
    perksInFlight = run;
    return run;
  }

  function renderPerks() {
    const snap = state.perks;
    if (!snap) return;
    syncPerksNavBadge(snap);

    const roi = snap.roi || {};
    const gc = snap.gcloud || {};
    const ak = snap.apiKey || {};

    state.perksTier = roi.configuredTier || 'auto';
    syncFieldLabel('perks-tier-select');

    // 1. Combined ROI Hero Card
    const hero = $('perks-roi-hero');
    if (hero) {
      const total = Math.max(0.01, Number(roi.totalExtractedUsd || 0));
      const agW = Math.round((Number(roi.antigravityMonthUsd || 0) / total) * 100);
      const colabW = Math.round((Number(roi.colabUsedValueUsd || 0) / total) * 100);
      const gcpW = Math.round((Number(roi.gcpCreditClaimedUsd || 0) / total) * 100);
      const dockW = Math.max(0, 100 - agW - colabW - gcpW);
      const mult = Number(roi.roiMultiple || 0);
      const multCls = mult >= 1.0 ? '' : 'warn';
      const surplus = Number(roi.netSurplusUsd || 0);
      const surplusTxt = surplus >= 0
        ? `净赚 ${fmtMoney(surplus)} 超额回报`
        : `距回本还差 ${fmtMoney(Math.abs(surplus))}`;

      hero.innerHTML = `
        <div class="perks-hero-top">
          <div>
            <div class="label">${esc(roi.monthKey || '本月')} 已用价值 · 余 ${Number(roi.monthDaysLeft || 0)} 天</div>
            <div class="perks-hero-val">${esc(fmtMoney(roi.totalExtractedUsd || 0))} <span class="perks-hero-denom">/ ${esc(fmtMoney(roi.planMonthlyUsd || 0))}</span></div>
          </div>
          <div class="perks-hero-mult ${multCls}" data-tip="${esc(surplusTxt)}">${mult.toFixed(2)}x 回本</div>
        </div>
        <div class="perks-stack-bar" title="各独立权益池贡献占比">
          ${agW > 0 ? `<div class="perks-seg-ag" style="width:${agW}%"></div>` : ''}
          ${colabW > 0 ? `<div class="perks-seg-colab" style="width:${colabW}%"></div>` : ''}
          ${gcpW > 0 ? `<div class="perks-seg-gcp" style="width:${gcpW}%"></div>` : ''}
          ${dockW > 0 && Number(roi.dockEstimatedValueUsd || 0) > 0 ? `<div class="perks-seg-dock" style="width:${dockW}%"></div>` : ''}
        </div>
        <div class="perks-breakdown">
          <div class="perks-bk-item">
            <span class="k"><i class="perks-dot perks-seg-ag"></i>Antigravity 主力等值</span>
            <span class="v">${esc(fmtMoney(roi.antigravityMonthUsd || 0))}</span>
          </div>
          <div class="perks-bk-item">
            <span class="k"><i class="perks-dot perks-seg-colab"></i>Colab 云算力消耗</span>
            <span class="v">${esc(fmtMoney(roi.colabUsedValueUsd || 0))} <span class="sub">余 ${Math.round(roi.colabBalanceCcu || 0)} CCU</span></span>
          </div>
          <div class="perks-bk-item">
            <span class="k"><i class="perks-dot perks-seg-gcp"></i>GCP/API 月度赠金</span>
            <span class="v">${esc(fmtMoney(roi.gcpCreditClaimedUsd || 0))} <span class="sub">/ ${esc(fmtMoney(roi.gcpCreditPotentialUsd || 0))}</span></span>
          </div>
          <div class="perks-bk-item">
            <span class="k"><i class="perks-dot perks-seg-dock"></i>GeminiDock 后台分流</span>
            <span class="v">${esc(fmtMoney(roi.dockEstimatedValueUsd || 0))} <span class="sub">${Number(roi.dockCompletedTasks || 0)} 次任务</span></span>
          </div>
        </div>`;
    }

    // 2. 7 Independent Quota Pools Matrix
    const matrix = $('perks-matrix');
    if (matrix) {
      const statusLabel = { active: '已激活', action_needed: '待操作', partial: '待加护栏', available: '可启用' };
      const statusCls = { active: 'ok', action_needed: 'warn', partial: 'warn', available: '' };
      matrix.innerHTML = (snap.perks || []).map((p) => {
        const navBtn = p.actionView
          ? `<button type="button" class="text primary" data-perk-view="${esc(p.actionView)}">${esc(p.actionLabel || '前往')}</button>`
          : (p.actionUrl ? `<button type="button" class="text" data-open-ext="${esc(p.actionUrl)}">${esc(p.actionLabel || '打开')}</button>` : '');
        const checkBtn = p.checkKey
          ? `<button type="button" class="text ${p.checked ? 'ghost' : 'primary'}" data-perk-check="${esc(p.checkKey)}" data-perk-val="${p.checked ? '0' : '1'}">${p.checked ? '✓ 已打卡' : (p.checkKey === 'gcp_current_month' ? '打卡本月已领' : '标记已用')}</button>`
          : '';
        return `<div class="perk-card ${esc(p.status)}"${p.summary ? ` data-tip="${esc(p.summary)}"` : ''}>
          <div>
            <div class="perk-card-head">
              <div class="perk-card-title">${esc(p.title)}</div>
              <span class="badge pill ${statusCls[p.status] || ''}">${esc(statusLabel[p.status] || p.status)}</span>
            </div>
            <div class="perk-card-metric perks-card-metric-gap">${esc(p.metricText)}</div>
            ${p.expiresNote ? `<div class="sub perks-card-note-gap">${esc(p.expiresNote)}</div>` : ''}
          </div>
          <div class="perk-card-foot">
            <span></span>
            <div class="acts">${checkBtn}${navBtn}</div>
          </div>
        </div>`;
      }).join('');
    }

    // 3. 4-Step GCP Claim & Anti-Overcharge Checklist + gcloud Audit
    const gcpMeta = $('perks-gcp-meta');
    if (gcpMeta) {
      gcpMeta.innerHTML = `<span class="badge ${gc.hasBudgetGuard ? 'ok' : 'warn'}">${gc.hasBudgetGuard ? '预算护栏已生效' : `建议设 $${Math.round(gc.recommendedBudgetUsd || 95)} 预算护栏`}</span>`;
    }
    const stepsHost = $('perks-claim-steps');
    if (stepsHost) {
      stepsHost.innerHTML = (snap.claimSteps || []).map((st) => {
        const canToggle = st.checkKey === 'auto_apply' || st.checkKey === 'prepay_activated';
        const toggleBtn = canToggle
          ? `<button type="button" class="text ${st.done ? 'ghost' : ''}" data-perk-check="${esc(st.checkKey)}" data-perk-val="${st.done ? '0' : '1'}">${st.done ? '✓ 已确认' : '标记完成'}</button>`
          : '';
        const linkBtn = st.actionUrl
          ? `<button type="button" class="text" data-open-ext="${esc(st.actionUrl)}">${esc(st.actionLabel || '打开')}</button>`
          : '';
        return `<div class="row"${st.description ? ` data-tip="${esc(st.description)}"` : ''}>
          <div class="who">
            <div class="name">
              <span class="badge pill ${st.done ? 'ok' : 'warn'}">${st.done ? '✓ ' : ''}#${st.step}</span>
              <span>${esc(st.title)}</span>
            </div>
          </div>
          <div class="acts">${toggleBtn}${linkBtn}</div>
        </div>`;
      }).join('');
    }

    const gcCard = $('perks-gcloud-card');
    if (gcCard) {
      const targetBilling = gc.projectBillingAccount || gc.primaryBillingId || '';
      const budgetsHtml = (gc.budgets || []).length
        ? (gc.budgets || []).map((b) => `<span class="badge ok mono">${esc(b.displayName || 'Budget')} · $${Number(b.amountUsd || 0).toFixed(0)}</span>`).join(' ')
        : '<span class="badge warn">暂未检测到低水位预算告警</span>';
      const canCreate = gc.installed && targetBilling;
      gcCard.innerHTML = `
        <div class="row-head perks-meta-row">
          <span class="label">本机 gcloud 预算体检</span>
          <div class="acts">
            <button type="button" class="text" data-copy-text="${esc(gc.budgetCreateCmd || '')}" data-copy-label="预算创建命令">复制命令</button>
            ${canCreate ? `<button type="button" class="text primary" id="btn-perks-create-budget">创建 $${Math.round(gc.recommendedBudgetUsd || 95)} 预算护栏</button>` : ''}
            <button type="button" class="text ghost" data-open-ext="${esc(gc.budgetSetupUrl || 'https://console.cloud.google.com/billing/budgets')}">打开 Console</button>
          </div>
        </div>
        <div class="sub perks-meta-row">
          CLI: ${gc.installed ? `<code class="mono" data-no-i18n>${esc(gc.binaryPath)}</code>` : '<span class="mono">未安装</span>'} ·
          账号: ${gc.activeAccount ? `<code class="mono" data-no-i18n>${esc(gc.activeAccount)}</code>` : '<span class="mono">未登录</span>'} ·
          项目: ${gc.activeProject ? `<code class="mono" data-no-i18n>${esc(gc.activeProject)}</code>` : '<span class="mono">未设置</span>'} ·
          结算: <b>${gc.projectBillingLinked ? '已绑定 (' + esc(gc.projectBillingAccount) + ')' : (targetBilling ? '开放号 ' + esc(targetBilling) : '未检测到')}</b>
        </div>
        <div class="perks-meta-row">${budgetsHtml}</div>
        ${gc.error ? `<div class="sub warn-text perks-key-row" data-no-i18n>${esc(gc.error)}</div>` : ''}
        <pre class="dock-pre perks-gcloud-pre">${esc(gc.budgetCreateCmd || '')}</pre>`;
    }

    // 4. GEMINI_API_KEY verification & export snippets
    const keyMeta = $('perks-key-meta');
    if (keyMeta) {
      if (ak.verified) {
        keyMeta.innerHTML = `<span class="badge ok mono">验活通过 · ${ak.modelCount} 模型 · ${ak.latencyMs}ms</span>`;
      } else if (ak.configured) {
        keyMeta.innerHTML = `<span class="badge warn mono">${esc(ak.masked || '已配置')} · 待验活</span>`;
      } else {
        keyMeta.innerHTML = '<span class="badge">未配置</span>';
      }
    }
    const keyStatusHost = $('perks-apikey-status');
    if (keyStatusHost) {
      const modelsTxt = (ak.sampleModels || []).join(' · ');
      const srcTxt = ak.source === 'env' ? `环境变量 ${ak.envVarName || 'GEMINI_API_KEY'}` : ak.source === 'file' ? '本地 0600 密钥文件' : '未配置';
      keyStatusHost.innerHTML = `
        <div class="sub perks-key-row">
          当前密钥: ${ak.masked ? `<code class="mono" data-no-i18n>${esc(ak.masked)}</code>` : '<span class="mono">未设置</span>'} · 来源: ${esc(srcTxt)}
          ${ak.error ? ` · <span class="danger-text" data-no-i18n>${esc(ak.error)}</span>` : ''}
        </div>
        ${modelsTxt ? `<div class="perks-models-line" data-no-i18n>${esc(modelsTxt)}</div>` : ''}`;
    }

    const snipsHost = $('perks-snippets-list');
    if (snipsHost) {
      snipsHost.innerHTML = (snap.exportSnippets || []).map((sn) => `
        <div class="perks-snip">
          <div class="perks-snip-head">
            <b>${esc(sn.label)}</b>
            <button type="button" class="text" data-copy-text="${esc(sn.content)}" data-copy-label="${esc(sn.label)}">复制</button>
          </div>
          <pre>${esc(sn.content)}</pre>
        </div>`).join('');
    }

    // 5. Third-party coding agents pilot scanner
    const pilotMeta = $('perks-pilot-meta');
    if (pilotMeta) {
      if (snap.pilotEndsDate) {
        pilotMeta.textContent = `试点至 ${snap.pilotEndsDate}`;
        pilotMeta.hidden = false;
      } else {
        pilotMeta.hidden = true;
      }
    }
    const agentsHost = $('perks-agents-list');
    if (agentsHost) {
      agentsHost.innerHTML = (snap.thirdPartyAgents || []).map((ag) => `
        <div class="row">
          <div class="who">
            <div class="name">
              <span class="badge pill ${ag.installed ? 'ok' : ''}">${ag.installed ? '已安装' : '未安装'}</span>
              <span data-no-i18n>${esc(ag.name)}</span>
            </div>
            <div class="sub" data-no-i18n>${esc([ag.command, ag.note, ag.path].filter(Boolean).join(' · '))}</div>
          </div>
        </div>`).join('');
    }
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
      return '<div class="transcript-empty">该会话正文未进入全文索引，仅保留标题与元数据。</div>';
    }
    const blocks = chunks.map((c) => `
      ${c.user ? `<div class="transcript-bubble user">
        <div class="transcript-head">用户 · 分块 ${c.index}</div>
        <pre class="transcript-pre">${esc(c.user)}</pre>
      </div>` : ''}
      ${c.agent ? `<div class="transcript-bubble agent">
        <div class="transcript-head">助手 · 分块 ${c.index}</div>
        <pre class="transcript-pre">${esc(c.agent)}</pre>
      </div>` : ''}
    `).join('');
    return `<div class="dtl-section-title">全文索引还原 · ${chunks.length} 个分块</div>
      <div class="tone-scrollbar transcript-scroll">${blocks}</div>`;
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
      showStatus('请先选择要导出的会话', 'warn');
      return;
    }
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
      showStatus(`已导出 ${items.length} 条会话`, 'ok');
    } catch (e) {
      showStatus('批量导出失败：' + humanizeError(e), 'err');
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
    const H = 98;
    const padL = 6;
    const padR = 8;
    const padT = 8;
    const padB = 20;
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
          <text x="${padL}" y="${H - 3}" font-size="12" font-family="var(--tone-font-sans)" fill="var(--muted)">Turn ${turns[0].turn}</text>
          <text x="${W - padR}" y="${H - 3}" font-size="12" font-family="var(--tone-font-sans)" text-anchor="end" fill="var(--muted)">Turn ${turns[turns.length - 1].turn} · 均速 ${detail.avgTps || '--'} t/s · 峰值 ${detail.peakTps || '--'} t/s</text>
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
          const toolsHtml = (t.tools || []).map((tl) => `<div class="dtl-tool-row"><span class="mono dtl-tool-name">${esc(tl.name)}</span><span class="dtl-tool-sum">${esc(tl.summary || '')}</span><span class="tabular">${tl.tokens ? fmtTokens(tl.tokens) : ''}</span></div>`).join('');
          return `
            <details class="turn-acc" data-t-spike="${t.spike ? '1' : '0'}" data-t-bust="${isBust ? '1' : '0'}" data-t-compact="${t.compacted ? '1' : '0'}">
              <summary>
                <span class="mono muted-text">#${t.turn}</span>
                <span class="dtl-turn-title">${esc(t.userSnippet || t.modelName || '模型生成')}${tagsHtml}</span>
                <span class="mono ${t.spike ? 'warn-text' : 'muted-text'}">${esc(delta)}</span>
                <span class="mono dtl-turn-tps">${t.tps > 0 ? `${t.tps.toFixed(1)} t/s` : '--'}</span>
                <span class="mono muted-text">${fmtMsShort(t.ttftMs)}</span>
              </summary>
              <div class="t-body">
                <div class="dtl-turn-meta">
                  <span>输入/缓存：<b>${fmtTokens(t.inputTokens)} / ${fmtTokens(t.cacheTokens)}</b>（命中 ${Math.round(t.cacheHitPct || 0)}%）</span>
                  <span>输出(思/答)：<b>${fmtTokens(t.thinkingTokens)} / ${fmtTokens(t.responseTokens)}</b></span>
                  <span>TTFT/流式：<b>${fmtMsShort(t.ttftMs)} / ${fmtMsShort(t.streamMs)}</b></span>
                  <span>费用：<b class="ok">${fmtMoney(t.costUsd)}</b>${t.wastedUsd >= 0.01 ? ` · 浪费 <b class="err">${fmtMoney(t.wastedUsd)}</b>` : ''}</span>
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
        </div>
        ${hasErr ? `
          <div class="dtl-codebox is-err">
            <div class="dtl-codebox-head">
              <span>最近异常信息</span>
              <button type="button" class="text" data-copy-text="${esc(t.lastError)}" data-copy-label="异常信息">复制</button>
            </div>
            <code>${esc(t.lastError)}</code>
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
      { id: 'colab', label: '算力 · Colab 云模型工作台', meta: '视图 · 5', kw: 'colab compute gpu gguf workbench vm', run: () => switchView('colab') },
      { id: 'perks', label: '权益 · Ultra 全家桶与防反薅', meta: '视图 · 6', kw: 'perks ultra gcp credits budget api key', run: () => switchView('perks') },
      { id: 'doctor', label: '体检', meta: '视图 · 7', kw: 'doctor health check fix cdp diagnostics', run: () => switchView('doctor') },
      { id: 'storage', label: '缓存', meta: '视图 · 8', kw: 'storage cache disk clean brain', run: () => switchView('storage') },
      { id: 'settings', label: '设置', meta: '视图 · 9', kw: 'settings config preferences theme language', run: () => switchView('settings') },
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
      { label: '一键部署云端 GGUF 模型', meta: '算力', kw: 'deploy gguf huggingface colab gpu model', run: () => { switchView('colab'); $('cw-repo')?.focus(); } },
      { label: 'Ultra 权益与 GCP 防反薅体检', meta: '权益', kw: 'ultra perks gcp budget guard audit', run: () => { switchView('perks'); loadPerks(true); } },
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
    $('updater-card-overview-host')?.addEventListener('click', handleUpdaterCardClick);
    $('updater-card-settings-host')?.addEventListener('click', handleUpdaterCardClick);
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

    // 点击遮罩关闭模态框（统一覆盖全部 8 个模态框，并防提交中误关）
    ['create-modal', 'confirm-modal', 'detail-modal', 'quick-find-modal', 'recap-modal', 'dock-dispatch-modal', 'dock-prepare-modal', 'colab-start-modal'].forEach((mid) => {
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

      // Colab 云算力操作
      const colabBtn = e.target.closest('button[data-colab-act]');
      if (colabBtn) {
        const cact = colabBtn.dataset.colabAct;
        const email = colabBtn.dataset.email || '';
        if (cact === 'workbench') {
          switchView('colab');
          return;
        }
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
      const viewShortcutOrder = ['overview', 'telemetry', 'sessions', 'dock', 'colab', 'perks', 'doctor', 'storage', 'settings'];
      if (e.key >= '1' && e.key <= '9') {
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

    // Tone UI (TN-BRAND-111, v12.0) 账单分享卡片模态框（动态读取实时 Tone CSS Token，零硬编码色值）
    const readRecapPalette = (dark) => {
      const root = document.documentElement;
      const prevDark = root.classList.contains('dark');
      const prevTheme = root.dataset.theme;
      const prevToneMode = root.dataset.toneMode;
      const probe = document.createElement('div');
      probe.setAttribute('aria-hidden', 'true');
      probe.style.position = 'fixed';
      probe.style.visibility = 'hidden';
      probe.style.pointerEvents = 'none';
      probe.style.width = '0';
      probe.style.height = '0';
      document.body.appendChild(probe);
      try {
        if (prevDark !== dark) {
          root.classList.toggle('dark', dark);
          root.dataset.theme = dark ? 'dark' : 'light';
          root.dataset.toneMode = dark ? 'dark' : 'light';
        }
        const pick = (varExpr) => {
          probe.style.color = varExpr;
          return getComputedStyle(probe).color;
        };
        const rootStyle = getComputedStyle(root);
        return {
          bg: pick('var(--tone-bg)'),
          cardBg: pick('var(--tone-bg-surface)'),
          recessed: pick('var(--tone-bg-recessed)'),
          border: pick('var(--tone-border)'),
          ink: pick('var(--tone-ink)'),
          inkSub: pick('var(--tone-ink-secondary)'),
          inkMuted: pick('var(--tone-ink-muted)'),
          accent: pick('var(--tone-accent-ink)'),
          dotColor: pick('var(--brand-dot)'),
          success: pick('var(--tone-success-ink)'),
          heat: [
            pick('var(--hm-0)'),
            pick('var(--hm-1)'),
            pick('var(--hm-2)'),
            pick('var(--hm-3)'),
            pick('var(--hm-4)'),
          ],
          fontDisplay: (rootStyle.getPropertyValue('--tone-font-display').trim() || '"Tone Display", sans-serif').replace(/"/g, "'"),
          fontSans: (rootStyle.getPropertyValue('--tone-font-sans').trim() || '"Tone Sans", sans-serif').replace(/"/g, "'"),
          fontMono: (rootStyle.getPropertyValue('--tone-font-mono').trim() || '"Tone Mono", monospace').replace(/"/g, "'"),
        };
      } finally {
        probe.remove();
        if (prevDark !== dark) {
          root.classList.toggle('dark', prevDark);
          if (prevTheme == null) delete root.dataset.theme;
          else root.dataset.theme = prevTheme;
          if (prevToneMode == null) delete root.dataset.toneMode;
          else root.dataset.toneMode = prevToneMode;
        }
      }
    };

    const buildRecapSVG = () => {
      const rep = state.telemetry?.report || {};
      const sum = rep.summary || {};
      const roi = rep.monthRoi || {};
      const dark = state.recapTheme === 'dark';
      const hideProj = !!state.recapRedact;
      const en = isEnglishUI();

      const pal = readRecapPalette(dark);
      const { bg, cardBg, recessed, border, ink, inkSub, inkMuted, accent, dotColor, heat, success, fontDisplay, fontSans, fontMono } = pal;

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
          <rect x="${x}" y="96" width="172" height="92" rx="14" fill="${cardBg}" stroke="${border}" stroke-width="1"/>
          <text x="${x + 14}" y="118" font-family="${esc(fontSans)}" font-size="12" font-weight="500" fill="${esc(inkMuted)}">${esc(item.k)}</text>
          <text x="${x + 14}" y="152" font-family="${esc(fontDisplay)}" font-size="24" font-weight="600" letter-spacing="-0.02em" fill="${esc(item.accent)}">${esc(item.v)}</text>
          <text x="${x + 14}" y="174" font-family="${esc(fontSans)}" font-size="12" fill="${esc(inkSub)}">${esc(item.sub)}</text>`;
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
          <text x="412" y="${y}" font-family="${esc(fontSans)}" font-size="12" font-weight="500" fill="${esc(ink)}">${esc(name)}</text>
          <text x="762" y="${y}" text-anchor="end" font-family="${esc(fontSans)}" font-size="12" font-weight="500" fill="${esc(inkSub)}">${esc(fmtMoney(m.totalUsd || 0))}</text>
          <rect x="412" y="${y + 7}" width="350" height="5" rx="2.5" fill="${recessed}"/>
          <rect x="412" y="${y + 7}" width="${Math.round(350 * pct / 100)}" height="5" rx="2.5" fill="${idx === 0 ? accent : ink}"/>`;
      }).join('');

      const topProj = (!hideProj ? (rep.byWorkspace || []).filter((w) => w.workspace).slice(0, 3) : []);
      const projLine = topProj.length
        ? `${en ? 'Top Projects' : '活跃项目'}: ${topProj.map((w) => `${w.name} (${fmtMoney(w.totalUsd || 0)})`).join(' · ')}`
        : (en ? 'Privacy-safe summary · No account emails or local paths included' : '隐私脱敏摘要 · 不含账号邮箱与本机路径');

      return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${W} ${H}" width="${W}" height="${H}">
        <rect width="${W}" height="${H}" rx="18" fill="${esc(bg)}" stroke="${esc(border)}" stroke-width="1"/>
        <rect x="36" y="30" width="28" height="28" rx="8" fill="${esc(ink)}"/>
        <g transform="translate(41, 35) scale(0.75)">
          <path d="M12 3.45C12.66 3.45 13.18 3.82 13.48 4.46L19.92 18.22C20.26 18.95 19.82 19.75 19.02 19.75H16.82C16.25 19.75 15.80 19.41 15.55 18.88L12.50 11.96C12.30 11.50 11.70 11.50 11.50 11.96L8.45 18.88C8.20 19.41 7.75 19.75 7.18 19.75H4.98C4.18 19.75 3.74 18.95 4.08 18.22L10.52 4.46C10.82 3.82 11.34 3.45 12 3.45Z" fill="${esc(bg)}"/>
          <circle cx="12" cy="17.45" r="1.95" fill="${esc(dotColor)}"/>
        </g>
        <text x="74" y="48" font-family="${esc(fontDisplay)}" font-size="20" font-weight="600" letter-spacing="-0.015em" fill="${esc(ink)}">${esc(titleTxt)}</text>
        <text x="74" y="68" font-family="${esc(fontSans)}" font-size="12" fill="${esc(inkMuted)}">${esc(subTxt)}</text>
        <text x="764" y="48" text-anchor="end" font-family="${esc(fontDisplay)}" font-size="14" font-weight="600" letter-spacing="-0.01em" fill="${esc(inkSub)}">AgyMate</text>
        <text x="764" y="66" text-anchor="end" font-family="${esc(fontMono)}" font-size="12" fill="${esc(inkMuted)}">${esc(new Date().toISOString().slice(0, 10))}</text>
        ${kpiCards}
        <text x="36" y="216" font-family="${esc(fontSans)}" font-size="12" font-weight="600" fill="${esc(inkMuted)}">${en ? '26-Week Activity' : '26 周活跃热力'}</text>
        ${hmCells || `<text x="36" y="264" font-family="${esc(fontSans)}" font-size="12" fill="${esc(inkMuted)}">${en ? 'No activity data yet' : '暂无热力数据'}</text>`}
        <text x="412" y="216" font-family="${esc(fontSans)}" font-size="12" font-weight="600" fill="${esc(inkMuted)}">${en ? 'Top Models' : '主力模型'}</text>
        ${modelRows || `<text x="412" y="252" font-family="${esc(fontSans)}" font-size="12" fill="${esc(inkMuted)}">${en ? 'No model usage in this period' : '当前区间暂无模型记录'}</text>`}
        <line x1="36" y1="398" x2="764" y2="398" stroke="${esc(border)}" stroke-width="1"/>
        <text x="36" y="426" font-family="${esc(fontSans)}" font-size="12" fill="${esc(inkSub)}">${esc(projLine.slice(0, 86))}</text>
        <text x="764" y="426" text-anchor="end" font-family="${esc(fontMono)}" font-size="12" fill="${esc(inkMuted)}">github.com/realchendahuang/AgyMate</text>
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
      loadSessions(true);
    });
    $('session-load-more')?.addEventListener('click', () => loadSessions(false));
    $('session-export-digest')?.addEventListener('click', () => exportSelectedSessions('digest'));
    $('session-export-handoff')?.addEventListener('click', () => exportSelectedSessions('handoff'));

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
        contextWarnPct: numOr('cfg-warn-ctx', 80),
        quotaWarnPct: numOr('cfg-warn-quota', 20),
        cdp: {
          enabled: getSwitch('cfg-cdp-enabled'),
          windowHud: getSwitch('cfg-cdp-hud'),
          hudPosition: state.cdpPos || 'top-right',
          hudInstances: $('cfg-cdp-insts').value.split(',').map((s) => s.trim()).filter(Boolean),
        },
        telegram: {
          enabled: getSwitch('cfg-tg-enabled'),
          botToken: $('cfg-tg-token').value.trim(),
          chatId: $('cfg-tg-chatid').value.trim(),
          notifyOnStop: getSwitch('cfg-tg-stop'),
          notifyOnError: getSwitch('cfg-tg-err'),
          notifyMinDurationSec: numOr('cfg-tg-mindur', 60),
          notifyOnStuckSec: numOr('cfg-tg-stuck', 45),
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
          usdToCny: numOr('cfg-price-rate', 7.20),
          ultraMonthlyUsd: $('cfg-price-sub').value.trim() === '' ? 0 : Math.max(0, Number($('cfg-price-sub').value)),
        },
        paths: base.paths || {},
        colab: {
          enabled: getSwitch('cfg-colab-enabled'),
          cliPath: $('cfg-colab-cli').value.trim(),
          pollIntervalSec: numOr('cfg-colab-poll', 60),
          monthlyAllowance: numOr('cfg-colab-allowance', 2000),
          warnActiveMinutes: numOr('cfg-colab-warnmin', 30),
          lowBalanceCcu: numOr('cfg-colab-lowccu', 200),
        },
        dock: {
          enabled: getSwitch('cfg-dock-enabled'),
          stateDir: $('cfg-dock-statedir')?.value.trim() || '',
          parentRoots: base.dock?.parentRoots || [],
          maxIdlePerMount: numOr('cfg-dock-maxidle', 3),
          defaultTimeoutMin: numOr('cfg-dock-timeout', 15),
          autoRestart: getSwitch('cfg-dock-autorestart'),
          notifyOnDone: getSwitch('cfg-dock-ndone'),
          notifyOnAttention: getSwitch('cfg-dock-nattn'),
          notifyOnFailure: getSwitch('cfg-dock-nfail'),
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

    // 子代理（GeminiDock）操作事件绑定
    $('dock-radar-host')?.addEventListener('click', async (e) => {
      const btn = e.target.closest('button[data-dock-radar-act]');
      if (!btn) return;
      const act = btn.dataset.dockRadarAct;
      if (act === 'open') {
        switchView('dock');
      } else if (act === 'resume') {
        setBtnBusy(btn, true, '恢复中…');
        try {
          await api('/api/dock/resume', { method: 'POST' });
          showStatus('已解除子代理停工熔断', 'ok');
          loadOverview(false);
        } catch (err) {
          showStatus('恢复失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      }
    });
    $('geminidock-fleet-host')?.addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-fleet-act]');
      if (!btn) return;
      if (btn.dataset.fleetAct === 'open') {
        switchView('dock');
      }
    });
    $('dock-fleet-meta')?.addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-fleet-act]');
      if (!btn) return;
      if (btn.dataset.fleetAct === 'refresh') {
        loadGeminiDockFleet(true);
      }
    });
    $('dock-cp-tabs')?.addEventListener('click', (e) => {
      const tabBtn = e.target.closest('button[data-dcptab]');
      if (!tabBtn) return;
      setDockCpTab(tabBtn.dataset.dcptab);
    });
    $('btn-dock-cp-refresh')?.addEventListener('click', () => {
      loadGeminiDockFleet(true);
      loadDockControlPlane(true);
    });
    $('dock-cp-guardian')?.addEventListener('click', async (e) => {
      const btn = e.target.closest('button[data-guardian-act]');
      if (!btn) return;
      const act = btn.dataset.guardianAct;
      if (act === 'install') {
        setBtnBusy(btn, true, '安装中…');
        try {
          await api('/api/geminidock/guardian/install', { method: 'POST', body: '{}' });
          showStatus('Guardian 已安装并启动', 'ok');
          await Promise.all([loadDockGuardian(true), loadGeminiDockFleet(true)]);
        } catch (err) {
          showStatus('安装 Guardian 失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      } else if (act === 'uninstall') {
        openConfirmModal({
          title: '卸载 Guardian 守护进程',
          desc: '将停止并移除 Guardian 后台审批守护进程，之后所有卡片需手动审批。',
          danger: true,
          okLabel: '确认卸载',
          onConfirm: async () => {
            setBtnBusy(btn, true, '卸载中…');
            try {
              await api('/api/geminidock/guardian/uninstall', { method: 'POST', body: '{}' });
              showStatus('Guardian 已卸载', 'ok');
              await Promise.all([loadDockGuardian(true), loadGeminiDockFleet(true)]);
            } finally {
              setBtnBusy(btn, false);
            }
          },
        });
      } else if (act === 'mode') {
        const nextMode = btn.dataset.mode;
        if (!nextMode) return;
        btn.disabled = true;
        try {
          await api('/api/geminidock/guardian/mode', {
            method: 'POST',
            body: JSON.stringify({ mode: nextMode }),
          });
          showStatus(`Guardian 模式已切换为 ${nextMode}`, 'ok');
          await Promise.all([loadDockGuardian(true), loadGeminiDockFleet(true)]);
        } catch (err) {
          showStatus('切换 Guardian 模式失败：' + humanizeError(err), 'err');
        } finally {
          btn.disabled = false;
        }
      } else if (act === 'approve-all') {
        setBtnBusy(btn, true, '审批中…');
        try {
          const res = await api('/api/geminidock/guardian/approve-all', {
            method: 'POST',
            body: JSON.stringify({ dryRun: false }),
          });
          const cnt = Number(res?.approved ?? res?.count ?? 0);
          showStatus(cnt > 0 ? `已审批当前 ${cnt} 张卡片` : '已执行当前卡片审批', 'ok');
          await Promise.all([loadDockGuardian(true), loadGeminiDockFleet(true)]);
        } catch (err) {
          showStatus('审批当前卡片失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      } else if (act === 'gc-preview') {
        setBtnBusy(btn, true, '预览中…');
        try {
          const res = await api('/api/geminidock/gc', {
            method: 'POST',
            body: JSON.stringify({ maxAgeHours: 6, keep: 15, dryRun: true }),
          });
          state.dockGcResult = Object.assign({ _dryRun: true }, res || {});
          renderDockGuardianPane();
          showStatus('已生成 GC 清理预览', 'ok');
        } catch (err) {
          showStatus('GC 预览失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      } else if (act === 'gc-exec') {
        openConfirmModal({
          title: '执行 GeminiDock 归档 GC',
          desc: '将按默认策略（保留最近 15 条，清理超过 6 小时的旧归档）执行真实清理。',
          danger: true,
          okLabel: '执行清理',
          onConfirm: async () => {
            setBtnBusy(btn, true, '清理中…');
            try {
              const res = await api('/api/geminidock/gc', {
                method: 'POST',
                body: JSON.stringify({ maxAgeHours: 6, keep: 15, dryRun: false }),
              });
              state.dockGcResult = Object.assign({ _dryRun: false }, res || {});
              renderDockGuardianPane();
              showStatus('GC 清理已完成', 'ok');
              loadDockConversations(true);
              loadGeminiDockFleet(true);
            } finally {
              setBtnBusy(btn, false);
            }
          },
        });
      }
    });
    $('dock-cp-conversations')?.addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-conv-act]');
      if (!btn) return;
      const act = btn.dataset.convAct;
      if (act === 'filter') {
        state.dockConvFilter = btn.dataset.filter || 'all';
        renderDockConversationsPane();
      } else if (act === 'refresh') {
        loadDockConversations(true);
      } else if (act === 'toggle-preview') {
        const key = btn.dataset.key || '';
        if (!key) return;
        state.dockConvExpanded[key] = !state.dockConvExpanded[key];
        renderDockConversationsPane();
      } else if (act === 'cancel') {
        const id = btn.dataset.id || '';
        if (!id) return;
        openConfirmModal({
          title: '取消活跃任务',
          sub: id,
          desc: '将向 GeminiDock 发送取消指令以中止该活跃任务。',
          danger: true,
          okLabel: '确认取消',
          onConfirm: async () => {
            await api(`/api/geminidock/tasks/${encodeURIComponent(id)}/cancel`, { method: 'POST', body: '{}' });
            showStatus(`已取消任务 (${id})`, 'ok');
            loadDockConversations(true);
            loadGeminiDockFleet(true);
          },
        });
      } else if (act === 'steer') {
        const id = btn.dataset.id || '';
        if (!id) return;
        openDetailModal({
          title: '运行中纠偏指令',
          sub: `任务 ${id}`,
          bodyHtml: `
            <div class="dock-brief-block" style="border-top:none;padding:0">
              <label class="label" for="dock-cp-steer-input">输入新的纠偏或补充指令</label>
              <textarea id="dock-cp-steer-input" class="dock-textarea" rows="5" placeholder="例如：聚焦修复测试失败，忽略无关文件。"></textarea>
            </div>
          `,
          actions: [
            {
              label: '发送纠偏',
              cls: 'primary',
              closeOnDone: true,
              onClick: async () => {
                const msg = $('dock-cp-steer-input')?.value.trim() || '';
                if (!msg) {
                  showStatus('纠偏内容不能为空', 'warn');
                  $('dock-cp-steer-input')?.focus();
                  return false;
                }
                await api(`/api/geminidock/tasks/${encodeURIComponent(id)}/steer`, {
                  method: 'POST',
                  body: JSON.stringify({ message: msg }),
                });
                showStatus('已发送纠偏指令', 'ok');
                loadDockConversations(true);
                loadGeminiDockFleet(true);
              },
            },
          ],
        });
      }
    });
    $('dock-cp-skills')?.addEventListener('input', (e) => {
      if (e.target && e.target.id === 'dock-skills-search') {
        state.dockSkillsQuery = e.target.value || '';
        renderDockSkillsListOnly();
      }
    });
    $('dock-cp-skills')?.addEventListener('click', (e) => {
      const filterBtn = e.target.closest('button[data-skill-filter]');
      if (filterBtn) {
        state.dockSkillsFilter = filterBtn.dataset.skillFilter || 'all';
        renderDockSkillsPane();
        return;
      }
      const actBtn = e.target.closest('button[data-skill-act]');
      if (actBtn && actBtn.dataset.skillAct === 'refresh') {
        loadDockSkills(true);
        return;
      }
      const copyBtn = e.target.closest('button[data-skill-copy]');
      if (copyBtn) {
        const p = copyBtn.dataset.skillCopy || '';
        if (p) copyText(p, 'Skill 路径');
      }
    });
    $('btn-dock-check')?.addEventListener('click', () => loadDock(true));
    $('btn-dock-dispatch')?.addEventListener('click', () => openDockDispatchModal());
    $('btn-dock-prepare')?.addEventListener('click', () => openDockPrepareModal());

    $('btn-dock-connect')?.addEventListener('click', async () => {
      const dir = $('dock-connect-dir')?.value.trim();
      if (!dir) {
        showStatus('请输入要关联的父目录路径', 'warn');
        return;
      }
      const btn = $('btn-dock-connect');
      setBtnBusy(btn, true, '关联中…');
      try {
        const res = await api('/api/dock/connect-folder', { method: 'POST', body: JSON.stringify({ dir }) });
        state.dock = res.dock || state.dock;
        $('dock-connect-dir').value = '';
        renderDock();
        showStatus('父目录已关联就绪', 'ok');
      } catch (err) {
        showStatus('关联目录失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('dock-alert-banner')?.addEventListener('click', async (e) => {
      const btn = e.target.closest('button[data-dock-banner]');
      if (!btn) return;
      const act = btn.dataset.dockBanner;
      if (act === 'recheck') {
        loadDock(true);
      } else if (act === 'resume') {
        setBtnBusy(btn, true, '恢复中…');
        try {
          const res = await api('/api/dock/resume', { method: 'POST' });
          state.dock = res.dock || state.dock;
          renderDock();
          showStatus('已解除停工熔断', 'ok');
        } catch (err) {
          showStatus('恢复失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      } else if (act === 'build-helper') {
        setBtnBusy(btn, true, '编译中…');
        try {
          const res = await api('/api/dock/build-helper', { method: 'POST' });
          state.dock = res.dock || state.dock;
          renderDock();
          showStatus('内置 Swift 助手编译完成', 'ok');
        } catch (err) {
          showStatus('编译失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      }
    });

    $('dock-folders-list')?.addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-dock-folder-act]');
      if (!btn) return;
      const act = btn.dataset.dockFolderAct;
      const dir = btn.dataset.dir || '';
      if (act === 'prepare') openDockPrepareModal(dir);
      else if (act === 'dispatch') openDockDispatchModal({ dir });
    });

    $('dock-pool-list')?.addEventListener('click', async (e) => {
      const btn = e.target.closest('button[data-dock-slot-act]');
      if (!btn) return;
      const act = btn.dataset.dockSlotAct;
      const cid = btn.dataset.cid || '';
      const dir = btn.dataset.dir || '';
      if (act === 'followup') {
        openDockDispatchModal({ dir, convId: cid });
      } else if (act === 'reset') {
        setBtnBusy(btn, true, '释放中…');
        try {
          const res = await api(`/api/dock/pool/${encodeURIComponent(cid)}/reset`, { method: 'POST' });
          state.dock = res.dock || state.dock;
          renderDock();
          showStatus(`槽位 ${cid} 已释放回池`, 'ok');
        } catch (err) {
          showStatus('释放失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      } else if (act === 'remove') {
        setBtnBusy(btn, true, '移除中…');
        try {
          const res = await api(`/api/dock/pool/${encodeURIComponent(cid)}/remove`, { method: 'POST' });
          state.dock = res.dock || state.dock;
          renderDock();
          showStatus(`槽位 ${cid} 已移出复用池`, 'ok');
        } catch (err) {
          showStatus('移除失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      }
    });

    $('dock-tasks-list')?.addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-dock-task-act]');
      if (!btn) return;
      const act = btn.dataset.dockTaskAct;
      const tid = btn.dataset.tid || '';
      const cid = btn.dataset.cid || '';
      const dir = btn.dataset.dir || '';
      if (act === 'view') {
        openDockTaskResult(tid);
      } else if (act === 'followup') {
        openDockDispatchModal({ dir, convId: cid });
      } else if (act === 'stop') {
        openConfirmModal({
          title: '停止子代理任务',
          sub: tid,
          desc: '将向 Gemini.app 发送停止指令并释放对应会话槽位，已落盘的中间结果会保留在 .gemini-task 目录中。',
          danger: true,
          okLabel: '确认停止',
          onConfirm: async () => {
            const res = await api(`/api/dock/tasks/${encodeURIComponent(tid)}/stop`, {
              method: 'POST',
              body: JSON.stringify({ convId: cid }),
            });
            state.dock = res.dock || state.dock;
            renderDock();
            showStatus(`已发送停止指令 (${tid})`, 'ok');
          },
        });
      } else if (act === 'steer') {
        openDetailModal({
          title: '运行中插话改派',
          sub: `任务 ${tid}`,
          bodyHtml: `
            <div class="dock-brief-block" style="border-top:none;padding:0">
              <label class="label" for="dock-steer-input">输入新的修正或改派指令</label>
              <textarea id="dock-steer-input" class="dock-textarea" rows="5" placeholder="例如：跳过文档修改，优先补齐单元测试并跑通 go test。"></textarea>
            </div>
          `,
          actions: [
            {
              label: '发送插话指令',
              cls: 'primary',
              closeOnDone: true,
              onClick: async () => {
                const msg = $('dock-steer-input')?.value.trim() || '';
                if (!msg) {
                  showStatus('插话内容不能为空', 'warn');
                  $('dock-steer-input')?.focus();
                  return false;
                }
                await api(`/api/dock/tasks/${encodeURIComponent(tid)}/steer`, {
                  method: 'POST',
                  body: JSON.stringify({ convId: cid, message: msg }),
                });
                showStatus('已下发中途插话指令', 'ok');
                loadDock(false);
              },
            },
          ],
        });
      }
    });

    // 派发模态框事件
    $('dd-close-btn')?.addEventListener('click', () => closeModal($('dock-dispatch-modal')));
    $('dd-cancel-btn')?.addEventListener('click', () => closeModal($('dock-dispatch-modal')));
    $('dd-check-mount')?.addEventListener('click', async () => {
      const dir = $('dd-dir')?.value.trim();
      if (!dir) return;
      const hint = $('dd-mount-hint');
      hint.hidden = false;
      hint.textContent = '校验挂载中…';
      try {
        const res = await api('/api/dock/resolve-mount', { method: 'POST', body: JSON.stringify({ dir }) });
        const r = res.result || {};
        if (r.folder_mode === 'exact' || r.folder_mode === 'parent') {
          hint.textContent = `✓ 已命中（${r.folder_mode}）→ ${r.mount_dir}`;
        } else {
          hint.textContent = '⚠ 未在当前账号的已连接父目录内，请先关联父目录';
        }
      } catch (err) {
        hint.textContent = '校验失败：' + humanizeError(err);
      }
    });
    $('dock-dispatch-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const errBox = $('dd-error');
      const submitBtn = $('dd-submit-btn');
      errBox.hidden = true;
      const body = {
        dir: $('dd-dir').value.trim(),
        briefText: $('dd-brief').value,
        convId: $('dd-conv-id').value.trim(),
        convTitle: $('dd-conv-title').value.trim(),
        timeoutMin: Number($('dd-timeout').value || 15),
        qualityGate: getSwitch('dd-quality-gate'),
        allowFolderMenu: getSwitch('dd-allow-menu'),
      };
      setBtnBusy(submitBtn, true, '派发中…');
      try {
        const res = await api('/api/dock/dispatch', { method: 'POST', body: JSON.stringify(body) });
        state.dock = res.dock || state.dock;
        closeModal($('dock-dispatch-modal'));
        renderDock();
        showStatus(`后台任务已入队 (${res.taskId || 'ok'})`, 'ok');
      } catch (err) {
        errBox.textContent = humanizeError(err);
        errBox.hidden = false;
      } finally {
        setBtnBusy(submitBtn, false);
      }
    });

    // 预建槽位模态框事件
    $('dp-close-btn')?.addEventListener('click', () => closeModal($('dock-prepare-modal')));
    $('dp-cancel-btn')?.addEventListener('click', () => closeModal($('dock-prepare-modal')));
    $('dock-prepare-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const errBox = $('dp-error');
      const submitBtn = $('dp-submit-btn');
      errBox.hidden = true;
      setBtnBusy(submitBtn, true, '预建中…');
      try {
        const res = await api('/api/dock/pool/prepare', {
          method: 'POST',
          body: JSON.stringify({
            dir: $('dp-dir').value.trim(),
            count: Number($('dp-count').value || 2),
          }),
        });
        state.dock = res.dock || state.dock;
        closeModal($('dock-prepare-modal'));
        renderDock();
        showStatus(`已预建 ${(res.created || []).length} 个复用槽位`, 'ok');
      } catch (err) {
        errBox.textContent = humanizeError(err);
        errBox.hidden = false;
      } finally {
        setBtnBusy(submitBtn, false);
      }
    });

    // ---- Colab 云算力工作台事件 ----
    $('btn-colab-wb-check')?.addEventListener('click', () => loadColabWorkbench(true));
    $('btn-colab-wb-login')?.addEventListener('click', (e) => openColabLoginPicker(e.currentTarget));
    $('btn-colab-vm-start')?.addEventListener('click', () => openColabStartModal());
    $('btn-colab-wb-nuke')?.addEventListener('click', () => {
      openConfirmModal({
        title: '一键强制清场所有活跃 Colab VM？',
        desc: '将立即销毁所有绑定账号下正在运行的云端 Colab GPU 实例（含孤儿实例），停止 CCU 计费。',
        okLabel: '确认清场',
        danger: true,
        onConfirm: async () => {
          await api('/api/colab/nuke', { method: 'POST', body: '{}' });
          showStatus('Colab 云端实例已全部清场', 'ok');
          loadColabWorkbench(true);
          loadOverview(true);
        },
      });
    });

    $('btn-cw-inspect')?.addEventListener('click', async () => {
      const repo = $('cw-repo')?.value.trim() || '';
      if (!repo) {
        showStatus('请先输入 Hugging Face 仓库名（如 unsloth/Qwen3-30B-A3B-GGUF）', 'warn');
        return;
      }
      const btn = $('btn-cw-inspect');
      setBtnBusy(btn, true, '检测中…');
      try {
        const headers = {};
        const tok = $('cw-hftoken')?.value.trim();
        if (tok) headers['X-HF-Token'] = tok;
        const res = await api(`/api/colab/hf/inspect?repo=${encodeURIComponent(repo)}`, { headers });
        state.colabInspect = res.inspection || null;
        renderColabInspectBox();
        showStatus(`已解析 ${res.inspection?.variants?.length || 0} 个 GGUF 量化档位`, 'ok');
      } catch (err) {
        showStatus('检测仓库失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('colab-deploy-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const btn = $('btn-cw-deploy');
      setBtnBusy(btn, true, '提交中…');
      try {
        const body = {
          repo: $('cw-repo').value.trim(),
          gpu: state.cwGpu || 'L4',
          quant: $('cw-quant').value.trim() || 'auto',
          minVramGib: Number($('cw-min-vram').value || 0),
          localPort: Number($('cw-local-port').value || 0),
          maxHours: Number($('cw-max-hours').value || 4),
          idleTimeoutMin: Number($('cw-idle-min').value || 30),
          spendingCapCcu: Number($('cw-spend-cap').value || 0),
          ctx: Number($('cw-ctx')?.value || 0),
          alias: $('cw-alias')?.value.trim() || '',
          session: $('cw-session')?.value.trim() || '',
          apiKey: $('cw-apikey')?.value.trim() || '',
          hfToken: $('cw-hftoken')?.value.trim() || '',
        };
        const res = await api('/api/colab/deploy', { method: 'POST', body: JSON.stringify(body) });
        state.colabWB = res.workbench || state.colabWB;
        renderColabWorkbench();
        showStatus(`已提交云端模型部署 (${res.deployment?.id || 'ok'})，进度将实时推送`, 'ok');
      } catch (err) {
        showStatus('提交部署失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('colab-tunnel-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const btn = $('btn-ct-start');
      setBtnBusy(btn, true, '开启中…');
      try {
        const res = await api('/api/colab/tunnels/start', {
          method: 'POST',
          body: JSON.stringify({
            session: $('ct-session').value.trim(),
            remotePort: Number($('ct-remote').value || 8000),
            localPort: Number($('ct-local').value || 0),
          }),
        });
        state.colabWB = res.workbench || state.colabWB;
        renderColabWorkbench();
        showStatus(`回环隧道已开启：${res.tunnel?.localUrl || 'ok'}`, 'ok');
      } catch (err) {
        showStatus('开启转发失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('colab-notebook-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const btn = $('btn-nb-run');
      setBtnBusy(btn, true, '提交中…');
      try {
        const res = await api('/api/colab/notebook/run', {
          method: 'POST',
          body: JSON.stringify({
            notebookUrl: $('nb-url').value.trim(),
            parametersJson: $('nb-params').value.trim(),
            gpu: state.nbGpu || 'T4',
          }),
        });
        state.colabWB = res.workbench || state.colabWB;
        renderColabWorkbench();
        showStatus(`离线 Notebook 作业已提交 (${res.deployment?.id || 'ok'})`, 'ok');
      } catch (err) {
        showStatus('提交 Notebook 失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('view-colab')?.addEventListener('click', async (e) => {
      if (e.target.closest('[data-cw-recheck]')) {
        loadColabWorkbench(true);
        return;
      }
      const presetBtn = e.target.closest('[data-cw-preset-repo]');
      if (presetBtn) {
        $('cw-repo').value = presetBtn.dataset.cwPresetRepo || '';
        if (presetBtn.dataset.cwPresetGpu) {
          state.cwGpu = presetBtn.dataset.cwPresetGpu;
          syncFieldLabel('cw-gpu');
        }
        if ($('cw-min-vram')) $('cw-min-vram').value = presetBtn.dataset.cwPresetVram || '0';
        if ($('cw-ctx')) $('cw-ctx').value = presetBtn.dataset.cwPresetCtx || '0';
        showStatus(`已填充预置模型 ${presetBtn.dataset.cwPresetRepo}`, 'ok');
        return;
      }
      const extBtn = e.target.closest('[data-open-ext]');
      if (extBtn) {
        openExternalLink(extBtn.dataset.openExt);
        return;
      }
      const depStop = e.target.closest('[data-cw-dep-stop]');
      if (depStop) {
        const depId = depStop.dataset.cwDepStop;
        openConfirmModal({
          title: '停止部署并释放云端 GPU？',
          desc: `将先关闭本地 SSH 隧道，再释放部署 ${depId} 关联的 Colab VM 停止计费。`,
          okLabel: '确认停止',
          danger: true,
          onConfirm: async () => {
            const res = await api(`/api/colab/deploy/${encodeURIComponent(depId)}/stop`, {
              method: 'POST',
              body: JSON.stringify({ stopSession: true }),
            });
            state.colabWB = res.workbench || state.colabWB;
            renderColabWorkbench();
            showStatus('部署与关联 VM 已释放', 'ok');
          },
        });
        return;
      }
      const extSess = e.target.closest('[data-cw-sess-extend]');
      if (extSess) {
        const name = extSess.dataset.cwSessExtend;
        setBtnBusy(extSess, true, '续时中…');
        try {
          const res = await api(`/api/colab/sessions/${encodeURIComponent(name)}/extend`, {
            method: 'POST',
            body: JSON.stringify({ addHours: 2 }),
          });
          state.colabWB = res.workbench || state.colabWB;
          renderColabWorkbench();
          showStatus(`已为 ${name} 延长看门狗 +2h`, 'ok');
        } catch (err) {
          showStatus('续时失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(extSess, false);
        }
        return;
      }
      const fwdSess = e.target.closest('[data-cw-sess-fwd]');
      if (fwdSess) {
        const name = fwdSess.dataset.cwSessFwd;
        if ($('ct-session')) {
          $('ct-session').value = name;
          $('ct-session').focus();
        }
        return;
      }
      const stopSess = e.target.closest('[data-cw-sess-stop]');
      if (stopSess) {
        const name = stopSess.dataset.cwSessStop;
        openConfirmModal({
          title: `释放 Colab VM「${name}」？`,
          desc: '将先关闭所有关联回环隧道，再释放云端运行时停止计费。',
          okLabel: '立即释放',
          danger: true,
          onConfirm: async () => {
            const res = await api(`/api/colab/sessions/${encodeURIComponent(name)}/stop`, { method: 'POST', body: '{}' });
            state.colabWB = res.workbench || state.colabWB;
            renderColabWorkbench();
            showStatus(`VM ${name} 已停止计费`, 'ok');
          },
        });
        return;
      }
      const tunStop = e.target.closest('[data-cw-tun-stop]');
      if (tunStop) {
        const tid = tunStop.dataset.cwTunStop;
        setBtnBusy(tunStop, true, '关闭中…');
        try {
          const res = await api(`/api/colab/tunnels/${encodeURIComponent(tid)}/stop`, { method: 'POST', body: '{}' });
          state.colabWB = res.workbench || state.colabWB;
          renderColabWorkbench();
          showStatus('本地回环隧道已关闭', 'ok');
        } catch (err) {
          showStatus('关闭隧道失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(tunStop, false);
        }
      }
    });

    $('cs-close-btn')?.addEventListener('click', () => closeModal($('colab-start-modal')));
    $('cs-cancel-btn')?.addEventListener('click', () => closeModal($('colab-start-modal')));
    $('colab-start-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const errBox = $('cs-error');
      const submitBtn = $('cs-submit-btn');
      errBox.hidden = true;
      setBtnBusy(submitBtn, true, '分配 GPU 中…');
      try {
        const res = await api('/api/colab/sessions/start', {
          method: 'POST',
          body: JSON.stringify({
            name: $('cs-name').value.trim(),
            gpu: state.csGpu || 'L4',
            minVramGib: Number($('cs-min-vram').value || 0),
            highMem: getSwitch('cs-highmem'),
            maxHours: Number($('cs-max-hours').value || 4),
            idleTimeoutMin: Number($('cs-idle-min').value || 30),
            spendingCapCcu: Number($('cs-spend-cap').value || 0),
            balanceFloorCcu: Number($('cs-bal-floor').value || 0),
          }),
        });
        state.colabWB = res.workbench || state.colabWB;
        closeModal($('colab-start-modal'));
        renderColabWorkbench();
        showStatus(`GPU 会话 ${res.session?.name || ''} 已就绪`, 'ok');
      } catch (err) {
        errBox.textContent = humanizeError(err);
        errBox.hidden = false;
      } finally {
        setBtnBusy(submitBtn, false);
      }
    });

    // ---- Ultra 权益宝库事件 ----
    $('btn-perks-probe')?.addEventListener('click', async () => {
      const btn = $('btn-perks-probe');
      setBtnBusy(btn, true, '体检中…');
      try {
        const res = await api('/api/perks/probe', { method: 'POST', body: '{}' });
        state.perks = res.perks || state.perks;
        renderPerks();
        showStatus('已完成本机 gcloud 预算护栏、API Key 与第三方代理体检', 'ok');
      } catch (err) {
        showStatus('权益体检失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('perks-apikey-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const raw = $('perks-apikey-input')?.value.trim() || '';
      if (!raw) {
        showStatus('请粘贴 GEMINI_API_KEY 后再保存', 'warn');
        return;
      }
      const btn = $('btn-perks-key-save');
      setBtnBusy(btn, true, '验活中…');
      try {
        const res = await api('/api/perks/apikey', {
          method: 'POST',
          body: JSON.stringify({ action: 'save', apiKey: raw, verifyNow: true }),
        });
        $('perks-apikey-input').value = '';
        state.perks = res.perks || state.perks;
        renderPerks();
        if (res.apiKey?.verified) {
          showStatus(`密钥已加密落盘 (0600) 且验活通过（${res.apiKey.modelCount} 个模型）`, 'ok');
        } else {
          showStatus('密钥已保存，但验活未通过：' + (res.apiKey?.error || '请检查 Key'), 'warn');
        }
      } catch (err) {
        showStatus('保存密钥失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('btn-perks-key-verify')?.addEventListener('click', async () => {
      const btn = $('btn-perks-key-verify');
      setBtnBusy(btn, true, '验活中…');
      try {
        const res = await api('/api/perks/apikey/verify', { method: 'POST', body: '{}' });
        state.perks = res.perks || state.perks;
        renderPerks();
        if (res.ok) {
          showStatus(`GEMINI_API_KEY 验活通过 (${res.apiKey?.latencyMs || 0}ms)`, 'ok');
        } else {
          showStatus('验活未通过：' + (res.apiKey?.error || ''), 'warn');
        }
      } catch (err) {
        showStatus('验活失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('btn-perks-key-clear')?.addEventListener('click', () => {
      openConfirmModal({
        title: '清除本地保存的 GEMINI_API_KEY？',
        desc: '将删除 ~/.config/agymate/gemini_api_key 文件（不会影响系统环境变量）。',
        okLabel: '确认清除',
        danger: true,
        onConfirm: async () => {
          const res = await api('/api/perks/apikey', { method: 'POST', body: JSON.stringify({ action: 'clear' }) });
          state.perks = res.perks || state.perks;
          renderPerks();
          showStatus('已清除本地保存的 GEMINI_API_KEY', 'ok');
        },
      });
    });

    $('view-perks')?.addEventListener('click', async (e) => {
      if (e.target.closest('#btn-perks-create-budget')) {
        const gc = state.perks?.gcloud || {};
        const targetBilling = gc.projectBillingAccount || gc.primaryBillingId || '';
        const amt = Math.round(gc.recommendedBudgetUsd || 95);
        openConfirmModal({
          title: `创建 $${amt} 防反薅预算告警？`,
          desc: `将调用本机 gcloud 在结算账号 ${targetBilling} 上创建 $${amt} USD 预算（50%/80%/95%/100% 触发告警，不限制服务但第一时间邮件预警）。`,
          okLabel: '立即创建',
          danger: false,
          onConfirm: async () => {
            const res = await api('/api/perks/budget-create', {
              method: 'POST',
              body: JSON.stringify({
                billingAccountId: targetBilling,
                projectId: gc.activeProject || '',
                amountUsd: amt,
              }),
            });
            state.perks = res.perks || state.perks;
            renderPerks();
            showStatus(`已在 GCP 创建 $${amt} 预算告警护栏`, 'ok');
          },
        });
        return;
      }
      const navBtn = e.target.closest('[data-perk-view]');
      if (navBtn) {
        switchView(navBtn.dataset.perkView);
        return;
      }
      const extBtn = e.target.closest('[data-open-ext]');
      if (extBtn) {
        openExternalLink(extBtn.dataset.openExt);
        return;
      }
      const chkBtn = e.target.closest('[data-perk-check]');
      if (chkBtn) {
        const key = chkBtn.dataset.perkCheck;
        const val = chkBtn.dataset.perkVal === '1';
        let body = {};
        if (key === 'gcp_current_month') body = { claimCurrentMonth: val };
        else if (key === 'auto_apply') body = { autoApplyEnabled: val };
        else if (key === 'prepay_activated') body = { prepayActivated: val };
        else body = { manualChecks: { [key]: val } };
        try {
          const res = await api('/api/perks/checkin', { method: 'POST', body: JSON.stringify(body) });
          state.perks = res.perks || state.perks;
          renderPerks();
          showStatus(val ? '已更新打卡状态' : '已取消标记', 'ok');
        } catch (err) {
          showStatus('更新状态失败：' + humanizeError(err), 'err');
        }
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

  initThemeAndBridge();
  syncAllSelectLabels();
  wireEvents();
  requestAnimationFrame(() => syncAllSegs(true));
  connectSSE();
  loadOverview(false);
  if (qs.get('panel') !== '1') {
    api('/api/perks').then((p) => { state.perks = p; syncPerksNavBadge(p); }).catch(() => {});
  }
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
