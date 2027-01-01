'use strict';

(function () {
  const NS = (window.__agymate = window.__agymate || {});

function activeLocale() {
  const lang = window.AgyI18n?.getLang ? window.AgyI18n.getLang() : (document.documentElement.lang || 'zh');
  return String(lang).toLowerCase().startsWith('en') ? 'en-US' : 'zh-CN';
}

function isEnglishUI() {
  return activeLocale().startsWith('en');
}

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

function getLocalStorage() {
  try { return window.localStorage || null; } catch { return null; }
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
  const st = NS.state || {};
  if (st.currency === 'CNY') {
    const cny = val * (st.usdToCny || 7.2);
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
  if (days > 0) return `${days}d ↻`;
  if (hrs > 0) return `${hrs}h ↻`;
  return `${Math.max(1, mins)}m ↻`;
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

function localizeUpdaterIssue(it) {
  if (!it) return { summary: '', hint: '' };
  const code = String(it.code || '').toLowerCase();
  const map = {
    app_running: {
      summary: 'Antigravity 正在运行',
      hint: '替换应用包前需退出 Antigravity（点击一键安全更新时将自动优雅退出）。',
    },
    ownership_mismatch: {
      summary: '应用目录属主异常',
      hint: '当前目录归属其他用户，可能导致自动更新失败，建议先修复属主。',
    },
    quarantine_present: {
      summary: '检测到 macOS 隔离属性',
      hint: '应用包带有 com.apple.quarantine 标记，建议清除后重新校验签名。',
    },
    pending_corrupted: {
      summary: '待安装包校验异常',
      hint: '缓存中的更新包不完整或已损坏，建议等待客户端重新下载。',
    },
    sha512_missing: {
      summary: '缺少 SHA-512 校验清单',
      hint: '未找到更新包校验摘要，已跳过自动安装以确保安全。',
    },
    sha512_mismatch: {
      summary: 'SHA-512 校验不匹配',
      hint: '待安装包哈希与官方清单不一致，请清理缓存后重新下载。',
    },
    plist_parse_error: {
      summary: '无法读取应用版本信息',
      hint: 'Antigravity.app 的 Info.plist 异常，请确认应用安装完整。',
    },
    app_not_installed: {
      summary: '未检测到 Antigravity.app',
      hint: '请确认已将 Antigravity 安装在 /Applications 目录。',
    },
  };
  if (map[code]) return map[code];
  return {
    summary: it.summary || '',
    hint: it.hint || '',
  };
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


function fmtDeadlineCountdown(epoch) {
  if (!epoch || epoch <= 0) return '--';
  const sec = epoch - Math.floor(Date.now() / 1000);
  if (sec <= 0) return '已到期';
  const hrs = Math.floor(sec / 3600);
  const mins = Math.floor((sec % 3600) / 60);
  return hrs > 0 ? `${hrs}h ${mins}m` : `${Math.max(1, mins)}m`;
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


  Object.assign(NS, {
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
  });
})();
