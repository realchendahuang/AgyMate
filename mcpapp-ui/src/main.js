import {
  App,
  applyDocumentTheme,
  applyHostStyleVariables,
} from "@modelcontextprotocol/ext-apps";

const rootEl = document.getElementById("app");

const state = {
  view: "dashboard",
  tab: "overview",
  currency: "USD",
  lang: "auto",
  preset: "today",
  mode: "std",
  source: "all",
  workspace: "all",
  instanceFilter: "all",
  searchQuery: "",
  hubUrl: "http://127.0.0.1:3778",
  hubOnline: false,
  overview: null,
  telemetry: null,
  sessions: null,
  doctor: null,
  cache: null,
  loading: false,
  loadingCount: 0,
  actionBusy: false,
  toast: "",
  toastErr: false,
  canOpenLinks: false,
};

let toastTimer = null;
const APP_VERSION = typeof __AGYMATE_VERSION__ === "string" ? __AGYMATE_VERSION__ : "0.0.0";
const VALID_TABS = new Set(["overview", "telemetry", "sessions", "profiles", "doctor"]);

let hostThemeLocked = false;
const app = new App({ name: "AgyMate", version: APP_VERSION }, {});

const SVG_ICONS = {
  check:
    '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="6"/><path d="M5.5 8.1l1.7 1.7 3.3-3.5"/></svg>',
  warn:
    '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M8 2.5L14 13H2L8 2.5Z"/><path d="M8 6.5v3"/><path d="M8 11.4h.01"/></svg>',
  error:
    '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="6"/><path d="M6 6l4 4M10 6l-4 4"/></svg>',
  offline:
    '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="6"/><path d="M5.5 8h5"/></svg>',
  key:
    '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><circle cx="5.5" cy="8.5" r="2.5"/><path d="M7.6 7.1L13.5 2.5M11.5 4.1l1.5 1.5"/></svg>',
  cpu:
    '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="4" width="8" height="8" rx="1.5"/><path d="M6.5 2v2M9.5 2v2M6.5 12v2M9.5 12v2M2 6.5h2M2 9.5h2M12 6.5h2M12 9.5h2"/></svg>',
  disk:
    '<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="2.5" y="3.5" width="11" height="9" rx="1.75"/><path d="M2.5 9h11M10.5 10.75h.01"/></svg>',
};

function applyThemeMode(theme) {
  const mode = theme === "dark" ? "dark" : "light";
  applyDocumentTheme(mode);
  document.documentElement.classList.toggle("dark", mode === "dark");
  document.documentElement.setAttribute("data-tone-mode", mode);
}

function syncInitialTheme() {
  if (hostThemeLocked) return;
  const doc = document.documentElement;
  const existing =
    doc.getAttribute("data-theme") ||
    doc.getAttribute("data-tone-mode") ||
    (doc.classList.contains("dark") ? "dark" : "");
  if (existing === "dark" || existing === "light") {
    applyThemeMode(existing);
    return;
  }
  const prefersDark = Boolean(
    window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches
  );
  applyThemeMode(prefersDark ? "dark" : "light");
}

if (window.matchMedia) {
  const mq = window.matchMedia("(prefers-color-scheme: dark)");
  const onMediaChange = (e) => {
    if (!hostThemeLocked) applyThemeMode(e.matches ? "dark" : "light");
  };
  if (typeof mq.addEventListener === "function") {
    mq.addEventListener("change", onMediaChange);
  }
}

function resolveActiveLang() {
  const pref = String(state.lang || "auto").toLowerCase();
  if (pref === "zh" || pref.startsWith("zh-")) return "zh";
  if (pref === "en" || pref.startsWith("en-")) return "en";
  const nav = (navigator.language || "en").toLowerCase();
  return nav.startsWith("zh") ? "zh" : "en";
}

const EN_EXACT = {
  "Hub 实时": "Live",
  "直连模式": "Direct",
  "直连": "Direct",
  "Web 控制台": "Web Console",
  "刷新": "Refresh",
  "总览": "Overview",
  "账单": "Billing",
  "会话": "Sessions",
  "实例": "Profiles",
  "体检": "Doctor",
  "今日消费": "Today",
  "缓存节省": "Cache Saved",
  "缓存读取节省": "Cache Saved",
  "总 Token 吞吐": "Total Tokens",
  "本月回本": "Monthly ROI",
  "本月累计": "This Month",
  "客户端在线": "Online",
  "待确认": "Waiting",
  "运行中": "Running",
  "在线空闲": "Idle",
  "空闲": "Idle",
  "离线": "Offline",
  "缓存": "Cached",
  "系统默认": "System",
  "主客户端": "Main",
  "IDE": "IDE",
  "IDE客户端": "IDE",
  "独立空间": "Profile",
  "隔离沙盒": "Isolated",
  "外部实例": "External",
  "凭证有效": "Valid",
  "钥匙串托管": "Keychain",
  "访问令牌过期": "Expired",
  "无刷新令牌": "No Refresh",
  "未登录": "Signed Out",
  "不适用": "—",
  "即将重置": "Resetting",
  "不足1分钟": "<1m",
  "暂无配额数据": "No quota data",
  "加载中…": "Loading…",
  "正在连接 AgyMate 服务…": "Connecting to AgyMate…",
  "暂无账号": "No accounts",
  "自动修复": "Auto Fix",
  "今日": "Today",
  "昨日": "Yesterday",
  "近5小时": "5h",
  "近7天": "7d",
  "本月": "Month",
  "全部": "All",
  "标准+缓存": "Std + Cache",
  "优惠+缓存": "Promo + Cache",
  "标准无缓存": "No Cache",
  "标准": "Std",
  "优惠": "Promo",
  "无缓存": "No Cache",
  "搜索": "Search",
  "搜索会话…": "Search sessions…",
  "聚焦": "Focus",
  "启动": "Launch",
  "停止": "Stop",
  "自愈": "Heal",
  "开启浮窗": "Enable HUD",
  "无浮窗": "No HUD",
  "账号串号": "Account Mismatch",
  "共享钥匙串": "Shared Keychain",
  "进行中": "Active",
  "历史检索": "History",
  "暂无进行中会话": "No active sessions",
  "暂无历史会话": "No sessions",
  "暂无调用记录": "No model calls",
  "暂无实例": "No profiles",
  "环境体检": "Health Check",
  "总占用": "Total",
  "本地缓存": "Local Cache",
  "控制台": "Console",
  "在线": "Online",
  "运行": "Running",
  "上下文": "Context",
  "重置": "Reset",
  "正常": "Healthy",
  "警告": "Warning",
  "异常": "Error",
  "未开 CDP": "No CDP",
  "离线快照": "Cached snapshot",
  "操作完成": "Done",
  "查询失败": "Query failed",
  "模型": "Model",
  "调用": "Calls",
  "输入": "Input",
  "输出": "Output",
  "等值账单": "Est. Cost",
  "切换语言": "Switch language",
  "切换货币": "Switch currency",
  "时间范围": "Time range",
  "计费口径": "Pricing mode",
  "视图切换": "Views",
  "无法连接 MCP App 宿主": "Failed to connect to MCP App host",
  "未开启 CDP 端口，重启后启用浮窗": "CDP port disabled; relaunch to enable HUD",
  "沙盒软链宿主钥匙串，请先执行自愈修复": "Sandbox linked to host keychain; run Heal first",
  "关闭": "Close",
  "推荐切换": "Recommended",
  "待命已满": "Standby 100%",
  "全部项目": "All Workspaces",
  "全部来源": "All Sources",
  "数据源": "Source",
  "项目筛选": "Workspace filter",
  "Hub 未连接，已切至直连采集 · 运行": "Hub offline, direct mode active · run",
  "恢复": "to restore",
  "可释放": "Reclaimable",
  "实时读到": "Live account",
};

function translateMcpText(raw) {
  if (!raw || !/[\u4e00-\u9fff]/.test(raw)) return raw;
  const trimmed = raw.trim();
  let out = EN_EXACT[trimmed];
  if (!out) {
    out = trimmed
      .replace(/^([\d,]+) 次$/, "$1 calls")
      .replace(/^(\d+) 账号$/, "$1 accounts")
      .replace(/^(\d+) 条$/, "$1 items")
      .replace(/^运行 (\d+)$/, "Running $1")
      .replace(/^命中 ([\d.]+%)$/, "Hit $1")
      .replace(/^命中 (.+) \(([\d.]+%)\)$/, "Hit $1 ($2)")
      .replace(/^输入 (.+) · 输出 (.+)$/, "In $1 · Out $2")
      .replace(/^(\d+) 次调用 · 耗时 (\d+)ms$/, "$1 calls · $2ms")
      .replace(/^(.+)账单$/, "$1 Cost")
      .replace(/^Gemini 周$/, "Gemini W")
      .replace(/^Claude 周$/, "Claude W")
      .replace(/^Gemini 日$/, "Gemini D")
      .replace(/^Claude 日$/, "Claude D")
      .replace(/^(\d+) 次调用 · (.+) tok$/, "$1 calls · $2 tok")
      .replace(/^命中率 ([\d.]+%)$/, "Hit rate $1")
      .replace(/^本月 (.+) \/ (.+)$/, "Month $1 / $2")
      .replace(/^(\d+) 个 Google 账号$/, "$1 Google account(s)")
      .replace(/^(\d+) 条记录$/, "$1 items")
      .replace(/^(\d+) 步$/, "$1 steps")
      .replace(/^已切换币种为 (.+)$/, "Currency set to $1")
      .replace(/^已置前窗口: (.+)$/, "Focused window: $1")
      .replace(/^已启动实例: (.+)$/, "Launched profile: $1")
      .replace(/^已重启并开启浮窗: (.+)$/, "Restarted with HUD: $1")
      .replace(/^已停止隔离实例: (.+)$/, "Stopped profile: $1")
      .replace(/^已完成实例自愈修复: (.+)$/, "Healed profile: $1")
      .replace(/^调用失败：(.+)$/, "Request failed: $1")
      .replace(/^操作异常：(.+)$/, "Action error: $1")
      .replace(/^(.+)后重置$/, "Resets in $1")
      .replace(/^余 ~(\d+m|[\d.]+h)$/, "~$1 left")
      .replace(/^预计\s*(\d+m|[\d.]+h)\s*后耗尽\s*\(([^)]+)\)$/, "empty in ~$1 ($2)")
      .replace(/^预计\s*(\d+m|[\d.]+h)\s*后耗尽$/, "empty in ~$1")
      .replace(/^预计\s*([\d.]+h)\s*耗尽$/, "empty in ~$1")
      .replace(/^· 实时读到 (.+)$/, "· live: $1")
      .replace(/^实时读到 (.+)，期望 (.+)；请先修复再重启$/, "Live $1, expected $2; heal and restart")
      .replace(/^· 可释放$/, "· Reclaimable")
      .replace(/^Hub 未连接，已切至直连采集 · 运行\s*$/, "Hub offline, direct mode · run ");
  }
  const lead = raw.match(/^\s*/)[0];
  const trail = raw.match(/\s*$/)[0];
  return lead + out + trail;
}

function localizeMcpDOM(root) {
  if (!root || resolveActiveLang() !== "en") return;
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
  let node;
  while ((node = walker.nextNode())) {
    if (node.nodeType === 3) {
      const parent = node.parentElement;
      if (
        parent &&
        (parent.tagName === "CODE" ||
          parent.tagName === "SCRIPT" ||
          parent.tagName === "STYLE" ||
          parent.closest("svg"))
      ) {
        continue;
      }
      const next = translateMcpText(node.nodeValue || "");
      if (next !== node.nodeValue) node.nodeValue = next;
    } else if (node.nodeType === 1) {
      for (const attr of ["title", "placeholder", "aria-label"]) {
        if (node.hasAttribute(attr)) {
          const cur = node.getAttribute(attr) || "";
          const next = translateMcpText(cur);
          if (next !== cur) node.setAttribute(attr, next);
        }
      }
    }
  }
}

function applyHostCtx(ctx) {
  if (!ctx) return;
  if (ctx.theme) {
    hostThemeLocked = true;
    applyThemeMode(ctx.theme);
  }
  if (ctx.styles?.variables) applyHostStyleVariables(ctx.styles.variables);
}

function safeHubUrl(raw) {
  const fallback = "http://127.0.0.1:3778";
  try {
    const u = new URL(String(raw || fallback));
    if (u.protocol !== "http:" && u.protocol !== "https:") return fallback;
    if (u.username || u.password) return fallback;
    if (!["127.0.0.1", "localhost", "::1", "[::1]"].includes(u.hostname)) return fallback;
    return u.toString();
  } catch {
    return fallback;
  }
}

function esc(v) {
  return String(v ?? "")
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#39;");
}

function renderToneBadge(label, tone = "neutral", opts = {}) {
  const { iconic = false, icon = "", title = "" } = opts;
  const titleAttr = title ? ` title="${esc(title)}"` : "";
  if (iconic || tone !== "neutral") {
    const iconSvg = SVG_ICONS[icon] || "";
    const iconHTML = iconSvg ? `<span class="tone-badge-icon" aria-hidden="true">${iconSvg}</span>` : "";
    return `<span class="tone-badge" data-tone="${esc(tone)}" data-iconic="true"${titleAttr}>${iconHTML}${esc(label)}</span>`;
  }
  return `<span class="tone-badge" data-tone="neutral"${titleAttr}>${esc(label)}</span>`;
}

function fmtTokens(n) {
  const v = Number(n || 0);
  if (v >= 1e9) return (v / 1e9).toFixed(2) + "B";
  if (v >= 1e6) return (v / 1e6).toFixed(2) + "M";
  if (v >= 1e3) return (v / 1e3).toFixed(1) + "K";
  return String(Math.round(v));
}

function fmtBytes(b) {
  const v = Number(b || 0);
  if (v >= 1024 * 1024 * 1024) return (v / (1024 * 1024 * 1024)).toFixed(2) + " GB";
  if (v >= 1024 * 1024) return (v / (1024 * 1024)).toFixed(1) + " MB";
  if (v >= 1024) return (v / 1024).toFixed(1) + " KB";
  return v + " B";
}

function fmtMoney(usd, pricing) {
  const p = pricing || state.overview?.pricing || { currency: state.currency, usdToCny: 7.2 };
  const cur = state.currency || p.currency || "USD";
  const val = Number(usd || 0);
  if (String(cur).toUpperCase() === "CNY") {
    const rate = Number(p.usdToCny || 7.2) || 7.2;
    const cny = val * rate;
    if (cny >= 1000) return "¥" + Math.round(cny).toLocaleString("en-US");
    if (cny >= 100) return "¥" + cny.toFixed(1);
    return "¥" + cny.toFixed(2);
  }
  if (val >= 1000) return "$" + Math.round(val).toLocaleString("en-US");
  if (val >= 100) return "$" + val.toFixed(1);
  return "$" + val.toFixed(2);
}

function fmtResetLeft(resetUnix) {
  const ts = Number(resetUnix || 0);
  if (ts <= 0) return "";
  const diff = ts - Math.floor(Date.now() / 1000);
  if (diff <= 0) return "即将重置";
  if (diff < 60) return "不足1分钟";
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
  return `${mins}分钟`;
}

function fmtResetShort(resetUnix) {
  const ts = Number(resetUnix || 0);
  if (ts <= 0) return "";
  const diff = ts - Math.floor(Date.now() / 1000);
  if (diff <= 0) return "重置";
  const mins = Math.floor(diff / 60);
  const hrs = Math.floor(mins / 60);
  const days = Math.floor(hrs / 24);
  if (days > 0) return `${days}d↻`;
  if (hrs > 0) return `${hrs}h↻`;
  return `${Math.max(1, mins)}m↻`;
}

function fmtExhaustShort(b) {
  const mins = Number(b?.minutesUntilEmpty || 0);
  if (mins > 0 && mins < 90) return `余 ~${Math.max(1, Math.round(mins))}m`;
  const hrs = Number(b?.hoursUntilEmpty || 0);
  if (hrs > 0) {
    if (hrs < 1.5) return `余 ~${Math.max(1, Math.round(hrs * 60))}m`;
    return `余 ~${hrs < 10 ? hrs.toFixed(1) : Math.round(hrs)}h`;
  }
  return "";
}

function shortPlan(plan) {
  const raw = String(plan || "").trim();
  if (!raw) return "";
  const low = raw.toLowerCase();
  if (low.includes("ultra")) return "Ultra";
  if (low.includes("pro")) return "Pro";
  if (low.includes("team")) return "Team";
  if (low.includes("starter")) return "Starter";
  if (low.includes("free")) return "Free";
  return raw.replace(/^google\s+ai\s+/i, "").replace(/\s+quota$/i, "").trim();
}

function shortBucketLabel(b) {
  const grpRaw = String(b.groupName || b.displayName || "").toLowerCase();
  const winRaw = String(b.window || b.displayName || "").toLowerCase();
  const grp = grpRaw.includes("gemini")
    ? "Gemini"
    : grpRaw.includes("claude") || grpRaw.includes("gpt") || grpRaw.includes("3p")
      ? "Claude"
      : String(b.groupName || "").replace(/\s+models$/i, "").trim();
  const win =
    winRaw.includes("5h") ||
    winRaw.includes("5小时") ||
    winRaw.includes("five hour") ||
    winRaw.includes("5-hour")
      ? "5h"
      : winRaw.includes("week") || winRaw.includes("7d") || winRaw.includes("周")
        ? "周"
        : winRaw.includes("day") || winRaw.includes("daily") || winRaw.includes("日")
          ? "日"
          : "";
  if (grp && win) return `${grp} ${win}`;
  return grp || win || "配额";
}

function liveStateBadge(liveState) {
  switch (String(liveState || "").toLowerCase()) {
    case "waiting_approval":
      return renderToneBadge("待确认", "warning", { iconic: true, icon: "warn" });
    case "running":
      return renderToneBadge("运行", "success", { iconic: true, icon: "check" });
    case "idle":
      return renderToneBadge("空闲", "success", { iconic: true, icon: "check" });
    default:
      return renderToneBadge("离线", "neutral", { iconic: true, icon: "offline" });
  }
}

function kindLabel(kind) {
  switch (kind) {
    case "main":
      return "系统默认";
    case "ide":
      return "IDE";
    case "profile":
      return "独立空间";
    default:
      return "外部实例";
  }
}

function authLabel(auth) {
  switch (auth) {
    case "ok":
      return renderToneBadge("凭证有效", "success", { iconic: true, icon: "check" });
    case "keychain_managed":
      return renderToneBadge("钥匙串托管", "info", { iconic: true, icon: "key" });
    case "expired":
      return renderToneBadge("访问令牌过期", "warning", { iconic: true, icon: "warn" });
    case "no_refresh_token":
      return renderToneBadge("无刷新令牌", "warning", { iconic: true, icon: "warn" });
    default:
      return renderToneBadge("未登录", "neutral", { iconic: true, icon: "offline" });
  }
}

function renderEmpty(title) {
  return `<div class="tone-empty-state"><p class="tone-empty-state-title">${esc(title)}</p></div>`;
}

function showToast(msg, isErr = false) {
  state.toast = msg;
  state.toastErr = isErr;
  if (toastTimer) clearTimeout(toastTimer);
  if (msg) {
    toastTimer = setTimeout(() => {
      toastTimer = null;
      if (state.toast === msg) {
        state.toast = "";
        state.toastErr = false;
        renderToastSlot();
      }
    }, isErr ? 5200 : 3200);
  }
  if (!renderToastSlot()) render();
}

function applyStructuredPayload(sc) {
  if (!sc || typeof sc !== "object") return;
  if (sc.view === "inline" || sc.view === "dashboard") {
    state.view = sc.view;
  }
  if (sc.tab) state.tab = sc.tab;
  if (sc.hubUrl) state.hubUrl = safeHubUrl(sc.hubUrl);
  if (typeof sc.hubOnline === "boolean") state.hubOnline = sc.hubOnline;
  if (sc.overview) {
    state.overview = sc.overview;
    if (sc.overview.pricing?.currency) {
      state.currency = sc.overview.pricing.currency;
    }
    if (sc.overview.language && state.lang === "auto") {
      state.lang = sc.overview.language;
    }
  }
  if (sc.telemetry) state.telemetry = sc.telemetry;
  if (sc.sessions) state.sessions = sc.sessions;
  if (sc.doctor) state.doctor = sc.doctor;
  if (sc.cache) state.cache = sc.cache;
}

async function querySection(section, extra = {}) {
  state.loadingCount += 1;
  state.loading = state.loadingCount > 0;
  if (!syncLoadingUI()) render();
  try {
    const res = await app.callServerTool({
      name: "app_query",
      arguments: { section, ...extra },
    });
    if (res?.isError) {
      const txt = res?.content?.[0]?.text || "查询失败";
      showToast(txt, true);
      return;
    }
    applyStructuredPayload(res?.structuredContent);
  } catch (err) {
    showToast("调用失败：" + (err?.message || String(err)), true);
  } finally {
    state.loadingCount = Math.max(0, state.loadingCount - 1);
    state.loading = state.loadingCount > 0;
    render();
  }
}

async function runAction(action, extra = {}) {
  if (state.actionBusy) return;
  state.actionBusy = true;
  render();
  try {
    const res = await app.callServerTool({
      name: "app_action",
      arguments: { action, ...extra },
    });
    const txt = res?.content?.[0]?.text || "操作完成";
    if (res?.isError) {
      showToast(txt, true);
    } else {
      applyStructuredPayload(res?.structuredContent);
      showToast(txt, false);
    }
  } catch (err) {
    showToast("操作异常：" + (err?.message || String(err)), true);
  } finally {
    state.actionBusy = false;
    render();
  }
}

const RING_C = 2 * Math.PI * 23; // ~144.513

function renderRingItem({ pct, label, sub = "", subWarn = false, tone = "", tip = "" }) {
  const p = Math.max(0, Math.min(100, Number(pct || 0)));
  const offset = (RING_C * (1 - p / 100)).toFixed(2);
  const arcCls = [tone, p <= 0.1 ? "empty" : ""].filter(Boolean).join(" ");
  const pctCls = tone === "danger" || tone === "warn" ? tone : "";
  return `
    <div class="mcp-ring-item" title="${esc(tip)}">
      <div class="mcp-ring-wrap">
        <svg class="mcp-ring-svg" viewBox="0 0 56 56" aria-hidden="true">
          <circle class="mcp-ring-track" cx="28" cy="28" r="23"></circle>
          <circle class="mcp-ring-arc ${arcCls}" cx="28" cy="28" r="23" stroke-dasharray="${RING_C.toFixed(2)}" stroke-dashoffset="${offset}"></circle>
        </svg>
        <span class="mcp-ring-pct tone-tabular ${pctCls}">${p.toFixed(0)}%</span>
      </div>
      <div class="mcp-ring-meta">
        <span class="mcp-ring-lbl">${esc(label)}</span>
        ${sub ? `<span class="mcp-ring-sub tone-tabular${subWarn ? " warn" : ""}">${esc(sub)}</span>` : ""}
      </div>
    </div>`;
}

function renderQuotaRings(buckets, ctx, cachedQuota) {
  const winRank = (b) => {
    const w = String(b.window || b.displayName || "").toLowerCase();
    if (w.includes("5h") || w.includes("5小时") || w.includes("five hour") || w.includes("5-hour")) return 1;
    if (w.includes("day") || w.includes("daily")) return 2;
    if (w.includes("week") || w.includes("7d") || w.includes("周")) return 3;
    return 4;
  };
  const active = (buckets || [])
    .filter((b) => !b.disabled)
    .slice()
    .sort((a, b) => {
      const ga = String(a.groupName || "");
      const gb = String(b.groupName || "");
      const cmp = ga.localeCompare(gb);
      if (cmp !== 0) return cmp;
      return winRank(a) - winRank(b);
    });
  const items = active.slice(0, 4).map((b) => {
    const pct = Math.max(0, Math.min(100, Number(b.remainingPct || 0)));
    const minsEmpty = Number(b.minutesUntilEmpty || 0);
    const hrsEmpty = Number(b.hoursUntilEmpty || 0);
    const exhaustSoon = Boolean(
      b.exhaustsBeforeReset && (minsEmpty > 0 || hrsEmpty > 0) && (pct <= 50 || (minsEmpty > 0 ? minsEmpty <= 360 : hrsEmpty <= 6))
    );
    const tone = pct <= 15 ? "danger" : pct <= 35 || exhaustSoon ? "warn" : "";
    const resetLong = fmtResetLeft(b.resetUnix);
    const resetShort = fmtResetShort(b.resetUnix);
    const sub = exhaustSoon ? fmtExhaustShort(b) : resetShort;
    const tipParts = [b.displayName || shortBucketLabel(b), `${pct.toFixed(0)}%`];
    if (resetLong) tipParts.push(resetLong === "即将重置" ? resetLong : `${resetLong}后重置`);
    else if (cachedQuota) tipParts.push("离线快照");
    if (exhaustSoon) {
      const dur = minsEmpty > 0 && minsEmpty < 90
        ? `${Math.max(1, Math.round(minsEmpty))}m`
        : `${hrsEmpty.toFixed(1)}h`;
      tipParts.push(`预计 ${dur} 后耗尽`);
    }
    return renderRingItem({
      pct,
      label: shortBucketLabel(b),
      sub,
      subWarn: exhaustSoon,
      tone,
      tip: tipParts.join(" · "),
    });
  });

  if (ctx) {
    const cpct = Math.max(0, Math.min(100, Number(ctx.usagePct || 0)));
    const tone = cpct >= 80 ? "danger" : cpct >= 60 ? "warn" : "ctx";
    const tip = [
      ctx.model || "上下文",
      `${cpct.toFixed(1)}%`,
      `${fmtTokens(ctx.estimatedTokensUsed)} / ${fmtTokens(ctx.maxContextTokens)}`,
    ].join(" · ");
    items.push(
      renderRingItem({
        pct: cpct,
        label: "上下文",
        sub: fmtTokens(ctx.estimatedTokensUsed),
        tone,
        tip,
      })
    );
  }

  return items.length
    ? `<div class="mcp-ring-row">${items.join("")}</div>`
    : '<div class="mcp-muted-note">暂无配额数据</div>';
}

function renderOverviewTab(isInline) {
  const ov = state.overview;
  if (!ov) {
    return renderEmpty("加载中…");
  }
  const pricing = ov.pricing;
  const sum = ov.todaySummary || {};
  const roi = ov.monthRoi || {};
  const accounts = ov.accounts || [];
  const insts = ov.instances || [];
  const runningCount = insts.filter((i) => i.running).length;

  const roiTxt =
    roi.subUsd > 0 ? `${Number(roi.roiMultiple || 0).toFixed(1)}×` : fmtMoney(roi.allMonthUsd, pricing);
  const roiSub =
    roi.subUsd > 0 ? `${fmtMoney(roi.allMonthUsd, pricing)} / ${fmtMoney(roi.subUsd, pricing)}` : "";

  const kpisHTML = `
    <div class="mcp-kpis">
      <div class="tone-card mcp-kpi">
        <div class="mcp-kpi-label">今日消费</div>
        <div class="mcp-kpi-value tone-tabular">${esc(fmtMoney(sum.totalUsd, pricing))}</div>
        <div class="mcp-kpi-sub tone-tabular">${(sum.calls || 0).toLocaleString()} 次</div>
      </div>
      <div class="tone-card mcp-kpi">
        <div class="mcp-kpi-label">缓存节省</div>
        <div class="mcp-kpi-value tone-tabular">${esc(fmtMoney(sum.savedByCacheUsd, pricing))}</div>
        <div class="mcp-kpi-sub tone-tabular">命中 ${Number(sum.cacheHitRate || 0).toFixed(1)}%</div>
      </div>
      <div class="tone-card mcp-kpi">
        <div class="mcp-kpi-label">${roi.subUsd > 0 ? "本月回本" : "本月累计"}</div>
        <div class="mcp-kpi-value tone-tabular">${esc(roiTxt)}</div>
        ${roiSub ? `<div class="mcp-kpi-sub tone-tabular">${esc(roiSub)}</div>` : ""}
      </div>
      <div class="tone-card mcp-kpi">
        <div class="mcp-kpi-label">在线</div>
        <div class="mcp-kpi-value tone-tabular">${runningCount} / ${insts.length}</div>
        <div class="mcp-kpi-sub tone-tabular">${accounts.length} 账号</div>
      </div>
    </div>`;

  const shownAccounts = isInline ? accounts.slice(0, 4) : accounts;
  const prefixCounts = {};
  shownAccounts.forEach((a) => {
    const p = String(a.displayName || "").split("@")[0].toLowerCase();
    prefixCounts[p] = (prefixCounts[p] || 0) + 1;
  });
  const shortAcctName = (full) => {
    const s = String(full || "");
    if (!s.includes("@")) return s;
    const p = s.split("@")[0];
    return prefixCounts[p.toLowerCase()] === 1 ? p : s;
  };

  const acctCards = shownAccounts.length
    ? `<div class="mcp-grid">${shownAccounts
        .map((acct) => {
          const isOnline = (acct.onlineCount || 0) > 0;
          const sp = shortPlan(acct.planName);
          const plan = sp ? renderToneBadge(sp, "neutral", { title: acct.planName }) : "";
          const headTip = [acct.displayName, acct.planName, `今日 ${fmtMoney(acct.todayUsd, pricing)}`]
            .filter(Boolean)
            .join(" · ");
          return `
            <article class="tone-card mcp-account-card${isOnline ? "" : " is-offline"}"${isOnline ? "" : ' data-variant="subtle"'}>
              <div class="mcp-card-head">
                <h3 class="mcp-card-title" title="${esc(headTip)}">${esc(shortAcctName(acct.displayName))}</h3>
                <div class="mcp-card-head-right">${plan}${liveStateBadge(acct.liveState)}</div>
              </div>
              ${renderQuotaRings(acct.buckets, acct.context, acct.cachedQuota)}
            </article>`;
        })
        .join("")}</div>`
    : renderEmpty("暂无账号");

  let colabHTML = "";
  const colab = ov.colab;
  if (colab && colab.enabled) {
    const cBadge =
      colab.assignmentsCount > 0
        ? renderToneBadge(`运行 ${colab.assignmentsCount}`, "warning", { iconic: true, icon: "warn" })
        : renderToneBadge("空闲", "success", { iconic: true, icon: "check" });
    colabHTML = `
      <div class="tone-alert mcp-summary-bar" data-tone="neutral">
        <span class="mcp-summary-main">
          <span class="tone-alert-icon" aria-hidden="true">${SVG_ICONS.cpu}</span>
          <span class="mcp-summary-text tone-tabular"><span class="mcp-strong">Colab</span> · <span class="mcp-strong">${Number(colab.currentBalance || 0).toFixed(1)} CCU</span> · ${Number(colab.consumptionRateHourly || 0).toFixed(2)}/h</span>
        </span>
        ${cBadge}
      </div>`;
  }

  // Quiet 1-line Recommended Account strip when >=2 accounts exist
  let recHTML = "";
  if (accounts.length >= 2) {
    let best = null;
    let bestScore = -1;
    for (const a of accounts) {
      const slot = (a.instances || []).find((s) => s.running && !s.accountMismatch)
        || (a.instances || []).find((s) => !s.accountMismatch);
      if (!slot) continue;
      const activeB = (a.buckets || []).filter((b) => !b.disabled);
      if (!activeB.length) continue;
      const minPct = Math.min(...activeB.map((b) => Number(b.remainingPct || 0)));
      const score = minPct + (slot.running ? 1 : 0);
      if (score > bestScore) {
        bestScore = score;
        best = { id: slot.id, name: shortAcctName(a.displayName || slot.id), pct: Math.round(minPct), running: !!slot.running };
      }
    }
    if (best) {
      const actBtn = best.running
        ? `<button type="button" class="tone-btn tone-focus tone-touch-target" data-variant="secondary" data-size="sm" data-act="profile_focus" data-id="${esc(best.id)}"${state.actionBusy ? " disabled" : ""}>聚焦</button>`
        : `<button type="button" class="tone-btn tone-focus tone-touch-target" data-variant="secondary" data-size="sm" data-act="profile_launch" data-id="${esc(best.id)}"${state.actionBusy ? " disabled" : ""}>启动</button>`;
      recHTML = `
        <div class="tone-card mcp-rec-strip">
          <div class="mcp-rec-main">
            ${renderToneBadge("推荐切换", "success", { iconic: true, icon: "check" })}
            <span class="mcp-strong">${esc(best.name)}</span>
            ${!best.running && best.pct >= 99 ? renderToneBadge("待命已满", "neutral") : ""}
            <span class="mcp-summary-text tone-tabular">${best.pct}%</span>
          </div>
          <div class="mcp-rec-acts">${actBtn}</div>
        </div>`;
    }
  }

  return `<div class="mcp-stack">${kpisHTML}${recHTML}${acctCards}${colabHTML}</div>`;
}

function renderTelemetryTab() {
  const rep = state.telemetry;
  if (!rep) {
    return renderEmpty("加载中…");
  }
  const pricing = state.overview?.pricing;
  const sum = rep.summary || {};
  const presets = [
    ["today", "今日"],
    ["yesterday", "昨日"],
    ["last_5h", "近5小时"],
    ["last_7d", "近7天"],
    ["this_month", "本月"],
    ["all", "全部"],
  ];
  const modes = [
    ["std", "标准+缓存"],
    ["promo", "优惠+缓存"],
    ["nc_std", "标准无缓存"],
  ];

  const availSources = Array.isArray(rep.availableSources) ? rep.availableSources : [];
  const showSourceFilter = availSources.includes("gemini-cli");
  const sources = [
    ["all", "全部"],
    ["antigravity", "Antigravity"],
    ["gemini-cli", "Gemini CLI"],
  ];
  const sourceSegHTML = showSourceFilter
    ? `<div class="tone-segmented" role="radiogroup" aria-label="数据源">
        ${sources
          .map(([k, lbl]) => {
            const active = state.source === k;
            return `<button type="button" class="tone-segmented-item tone-focus tone-touch-target" role="radio" aria-checked="${active}" data-state="${active ? "active" : "inactive"}" tabindex="${active ? "0" : "-1"}" data-source="${k}">${lbl}</button>`;
          })
          .join("")}
      </div>`
    : "";
  const workspaces = Array.isArray(rep.byWorkspace) ? rep.byWorkspace : [];
  const wsSelectHTML = workspaces.length > 0
    ? `<select class="mcp-select tone-focus" id="mcp-ws-select" aria-label="项目筛选">
        <option value="all"${state.workspace === "all" ? " selected" : ""}>全部项目</option>
        ${workspaces
          .map((w) => {
            const val = w.workspace || "__unassigned__";
            const lbl = w.name || w.workspace || "—";
            return `<option value="${esc(val)}"${state.workspace === val ? " selected" : ""}>${esc(lbl)}</option>`;
          })
          .join("")}
      </select>`
    : "";

  const filterBar = `
    <div class="tone-toolbar mcp-filter-bar">
      <div class="tone-segmented" role="radiogroup" aria-label="时间范围">
        ${presets
          .map(([k, lbl]) => {
            const active = state.preset === k;
            return `<button type="button" class="tone-segmented-item tone-focus tone-touch-target" role="radio" aria-checked="${active}" data-state="${active ? "active" : "inactive"}" tabindex="${active ? "0" : "-1"}" data-preset="${k}">${lbl}</button>`;
          })
          .join("")}
      </div>
      <div class="tone-segmented" role="radiogroup" aria-label="计费口径">
        ${modes
          .map(([k, lbl]) => {
            const active = state.mode === k;
            return `<button type="button" class="tone-segmented-item tone-focus tone-touch-target" role="radio" aria-checked="${active}" data-state="${active ? "active" : "inactive"}" tabindex="${active ? "0" : "-1"}" data-mode="${k}">${lbl}</button>`;
          })
          .join("")}
      </div>
      ${sourceSegHTML}
      ${wsSelectHTML}
    </div>`;

  const kpis = `
    <div class="mcp-kpis mcp-kpis-3">
      <div class="tone-card mcp-kpi">
        <div class="mcp-kpi-label">${esc(rep.presetLabel || "当前区间")}账单</div>
        <div class="mcp-kpi-value tone-tabular">${esc(fmtMoney(sum.totalUsd, pricing))}</div>
        <div class="mcp-kpi-sub tone-tabular">${sum.calls || 0} 次调用 · 耗时 ${Number(rep.scanMs || 0).toFixed(0)}ms</div>
      </div>
      <div class="tone-card mcp-kpi">
        <div class="mcp-kpi-label">总 Token 吞吐</div>
        <div class="mcp-kpi-value tone-tabular">${fmtTokens(sum.totalTokens)}</div>
        <div class="mcp-kpi-sub tone-tabular">输入 ${fmtTokens(sum.inputTokens)} · 输出 ${fmtTokens(sum.outputTokens)}</div>
      </div>
      <div class="tone-card mcp-kpi">
        <div class="mcp-kpi-label">缓存读取节省</div>
        <div class="mcp-kpi-value tone-tabular">${esc(fmtMoney(sum.savedByCacheUsd, pricing))}</div>
        <div class="mcp-kpi-sub tone-tabular">命中 ${fmtTokens(sum.cacheTokens)} (${Number(sum.cacheHitRate || 0).toFixed(1)}%)</div>
      </div>
    </div>`;

  const models = rep.byModel || [];
  const modelTable = models.length
    ? `<div class="tone-table-wrap"><table class="tone-table">
        <thead><tr><th>模型</th><th class="mcp-num">调用</th><th class="mcp-num">输入</th><th class="mcp-num">缓存</th><th class="mcp-num">输出</th><th class="mcp-num">等值账单</th></tr></thead>
        <tbody>${models
          .slice(0, 20)
          .map(
            (m) => `<tr>
              <td class="mcp-model-cell" title="${esc(m.modelName)}">${esc(m.modelName)}</td>
              <td class="mcp-num tone-tabular">${m.calls}</td>
              <td class="mcp-num tone-tabular">${fmtTokens(m.inputTokens)}</td>
              <td class="mcp-num tone-tabular">${fmtTokens(m.cacheTokens)}</td>
              <td class="mcp-num tone-tabular">${fmtTokens(m.outputTokens)}</td>
              <td class="mcp-num tone-tabular">${esc(fmtMoney(m.totalUsd, pricing))}</td>
            </tr>`
          )
          .join("")}</tbody>
      </table></div>`
    : renderEmpty("暂无调用记录");

  return `<div class="mcp-stack">${filterBar}${kpis}${modelTable}</div>`;
}

function renderSessionsTab() {
  const data = state.sessions || {};
  const live = data.live || state.overview?.liveSessions || [];
  const hits = data.hits || [];

  const liveHTML = live.length
    ? `<div class="tone-settings-group">${live
        .slice(0, 8)
        .map(
          (ls) => `
        <div class="tone-settings-row">
          <div class="mcp-row-main">
            <div class="mcp-row-title">${esc(ls.title || ls.conversationId)}</div>
            <div class="mcp-row-sub"><span class="tone-mono">${esc(ls.instanceId)}</span>${ls.model ? ` · ${esc(ls.model)}` : ""}${ls.workspace ? ` · ${esc(ls.workspace)}` : ""}</div>
          </div>
          ${liveStateBadge(ls.state)}
        </div>`
        )
        .join("")}</div>`
    : renderEmpty("暂无进行中会话");

  const searchForm = `
    <form class="mcp-search-row" id="mcp-search-form">
      <input class="tone-input tone-focus" id="mcp-search-input" type="search" value="${esc(state.searchQuery)}" placeholder="搜索会话…">
      <button type="submit" class="tone-btn tone-focus tone-touch-target" data-variant="primary" data-size="md">搜索</button>
    </form>`;

  const hitsHTML = hits.length
    ? `<div class="tone-settings-group">${hits
        .map(
          (h) => `
        <div class="tone-settings-row">
          <div class="mcp-row-main">
            <div class="mcp-row-title">${esc(h.title || h.cascadeId)}</div>
            <div class="mcp-row-sub tone-tabular"><span class="tone-mono">${esc(h.instanceId)}</span> · ${esc(h.workspace || "—")} · ${h.stepCount || 0} 步</div>
            ${h.snippet ? `<div class="mcp-row-sub">${esc(h.snippet)}</div>` : ""}
          </div>
        </div>`
        )
        .join("")}</div>`
    : renderEmpty("暂无历史会话");

  return `
    <div class="mcp-stack">
      <section class="mcp-section-block">
        <div class="tone-section-header"><h2>进行中</h2></div>
        ${liveHTML}
      </section>
      <section class="mcp-section-block">
        <div class="tone-section-header"><h2>历史检索</h2></div>
        ${searchForm}
        ${hitsHTML}
      </section>
    </div>`;
}

function renderProfilesTab() {
  const insts = state.overview?.instances || [];
  if (!insts.length) {
    return renderEmpty("暂无实例");
  }
  const busyAttr = state.actionBusy ? " disabled" : "";
  return `<div class="tone-settings-group">${insts
    .map((inst) => {
      const protectedSlot = !!inst.readOnlyLifecycle;
      const isBuiltinSlot = inst.kind === "main" || inst.kind === "ide";
      const canLaunch = !protectedSlot || isBuiltinSlot;
      const acts = [];
      if (inst.running) {
        acts.push(
          `<button type="button" class="tone-btn tone-focus tone-touch-target" data-variant="ghost" data-size="sm" data-act="profile_focus" data-id="${esc(inst.id)}"${busyAttr}>聚焦</button>`
        );
        if (!inst.cdpPort && canLaunch) {
          acts.push(
            `<button type="button" class="tone-btn tone-focus tone-touch-target" data-variant="secondary" data-size="sm" data-act="relaunch_cdp" data-id="${esc(inst.id)}" title="未开启 CDP 端口，重启后启用浮窗"${busyAttr}>开启浮窗</button>`
          );
        }
      } else if (canLaunch) {
        acts.push(
          `<button type="button" class="tone-btn tone-focus tone-touch-target" data-variant="secondary" data-size="sm" data-act="profile_launch" data-id="${esc(inst.id)}"${busyAttr}>启动</button>`
        );
      }
      if (!protectedSlot) {
        if (inst.running) {
          acts.push(
            `<button type="button" class="tone-btn tone-focus tone-touch-target mcp-btn-danger" data-variant="ghost" data-size="sm" data-act="profile_stop" data-id="${esc(inst.id)}"${busyAttr}>停止</button>`
          );
        } else {
          acts.push(
            `<button type="button" class="tone-btn tone-focus tone-touch-target" data-variant="ghost" data-size="sm" data-act="profile_heal" data-id="${esc(inst.id)}"${busyAttr}>自愈</button>`
          );
        }
      }
      const warnBadge = inst.accountMismatch
        ? renderToneBadge("账号串号", "destructive", {
            iconic: true,
            icon: "error",
            title: `实时读到 ${inst.accountMismatch}，期望 ${inst.sandboxAccount || inst.account || "—"}；请先修复再重启`,
          })
        : inst.hostKeychainLinked
          ? renderToneBadge("共享钥匙串", "warning", {
              iconic: true,
              icon: "warn",
              title: "沙盒软链宿主钥匙串，请先执行自愈修复",
            })
          : inst.running && !inst.cdpPort
            ? renderToneBadge("无浮窗", "warning", {
                iconic: true,
                icon: "warn",
                title: "未开启 CDP 端口，重启后启用浮窗",
              })
            : "";
      const runBadge = inst.running
        ? renderToneBadge("运行中", "success", { iconic: true, icon: "check" })
        : "";
      const statusText = inst.running ? "" : "离线";
      const mismatchSub = inst.accountMismatch ? ` · 实时读到 ${esc(inst.accountMismatch)}` : "";
      const authTextMap = {
        ok: "凭证有效",
        keychain_managed: "钥匙串托管",
        expired: "访问令牌过期",
        no_refresh_token: "无刷新令牌",
      };
      const authTxt = authTextMap[inst.authState] || "未登录";
      const subParts = [kindLabel(inst.kind), statusText, inst.account || "—", authTxt].filter(Boolean).join(" · ");
      return `
        <div class="tone-settings-row">
          <div class="mcp-row-main">
            <div class="mcp-row-title">
              <span>${esc(inst.label || inst.id)}</span>
              ${runBadge}
              ${warnBadge}
            </div>
            <div class="mcp-row-sub">
              <span>${esc(subParts)}${mismatchSub}</span>
            </div>
          </div>
          <div class="mcp-row-acts">${acts.join("")}</div>
        </div>`;
    })
    .join("")}</div>`;
}

function renderDoctorTab() {
  const doc = state.doctor;
  const cache = state.cache;
  if (!doc) {
    return renderEmpty("加载中…");
  }
  const checksHTML = `<div class="tone-settings-group">${(doc.checks || [])
    .map((c) => {
      const tone = c.status === "ok" ? "success" : c.status === "error" ? "destructive" : "warning";
      const icon = c.status === "ok" ? "check" : c.status === "error" ? "error" : "warn";
      const lbl = c.status === "ok" ? "正常" : c.status === "error" ? "异常" : "警告";
      return `
        <div class="tone-settings-row">
          <div class="mcp-row-main">
            <div class="mcp-row-title">${esc(c.title)}</div>
            <div class="mcp-row-sub">${esc(c.summary)}</div>
            ${c.detail ? `<div class="mcp-row-sub">${esc(c.detail)}</div>` : ""}
          </div>
          ${renderToneBadge(lbl, tone, { iconic: true, icon })}
        </div>`;
    })
    .join("")}</div>`;

  let cacheHTML = "";
  if (cache) {
    cacheHTML = `
      <div class="tone-alert mcp-summary-bar" data-tone="neutral">
        <span class="mcp-summary-main">
          <span class="tone-alert-icon" aria-hidden="true">${SVG_ICONS.disk}</span>
          <span class="mcp-summary-text tone-tabular"><span class="mcp-strong">本地缓存</span> · ${fmtBytes(cache.totalBytes)} · 可释放 <span class="mcp-strong">${fmtBytes(cache.reclaimableBytes)}</span></span>
        </span>
        ${renderToneBadge(`${(cache.items || []).length} 条`, "neutral")}
      </div>`;
  }

  const verTxt = `${doc.mainVersion || "—"}${doc.ideVersion ? ` · ${doc.ideVersion}` : ""}`;
  return `
    <div class="mcp-stack">
      <div class="tone-section-header">
        <h2>环境体检<span class="mcp-section-ver tone-mono">${esc(verTxt)}</span></h2>
        <button type="button" class="tone-btn tone-focus tone-touch-target" data-variant="primary" data-size="sm" id="mcp-doc-fix" data-loading="${state.actionBusy ? "true" : "false"}" ${state.actionBusy ? "disabled" : ""}>
          <span class="tone-btn-label">自动修复</span>
          ${state.actionBusy ? '<span class="tone-btn-spinner" aria-hidden="true"><span class="tone-spinner" data-size="sm"></span></span>' : ""}
        </button>
      </div>
      ${checksHTML}
      ${cacheHTML}
    </div>`;
}

function buildToastHTML() {
  return state.toast
    ? `<div class="tone-alert mcp-toast" role="${state.toastErr ? "alert" : "status"}" data-tone="${state.toastErr ? "destructive" : "success"}">
        <span class="tone-alert-icon" aria-hidden="true">${state.toastErr ? SVG_ICONS.error : SVG_ICONS.check}</span>
        <span class="mcp-toast-body">${esc(state.toast)}</span>
        <button type="button" class="tone-btn tone-focus" data-variant="ghost" data-size="sm" id="mcp-toast-close" aria-label="关闭">×</button>
      </div>`
    : "";
}

function renderToastSlot() {
  const slot = document.getElementById("mcp-slot-toast");
  if (!slot) return false;
  slot.innerHTML = buildToastHTML();
  localizeMcpDOM(slot);
  const toastClose = document.getElementById("mcp-toast-close");
  if (toastClose) {
    toastClose.addEventListener("click", () => {
      if (toastTimer) {
        clearTimeout(toastTimer);
        toastTimer = null;
      }
      state.toast = "";
      state.toastErr = false;
      renderToastSlot();
    });
  }
  return true;
}

function syncLoadingUI() {
  const refreshBtn = document.getElementById("mcp-refresh-btn");
  if (!refreshBtn) return false;
  refreshBtn.setAttribute("data-loading", state.loading ? "true" : "false");
  refreshBtn.disabled = state.loading;
  const existingSpin = refreshBtn.querySelector(".tone-btn-spinner");
  if (state.loading && !existingSpin) {
    refreshBtn.insertAdjacentHTML(
      "beforeend",
      '<span class="tone-btn-spinner" aria-hidden="true"><span class="tone-spinner" data-size="sm"></span></span>'
    );
  } else if (!state.loading && existingSpin) {
    existingSpin.remove();
  }
  return true;
}

function ensureShellSlots() {
  if (document.getElementById("mcp-slot-body")) return;
  rootEl.innerHTML = `
    <div id="mcp-slot-top" class="mcp-slot"></div>
    <div id="mcp-slot-tabs" class="mcp-slot"></div>
    <div id="mcp-slot-toast" class="mcp-slot"></div>
    <div id="mcp-slot-body" class="mcp-slot"></div>
    <div id="mcp-slot-offline" class="mcp-slot"></div>`;
}

function render() {
  const isInline = state.view === "inline";
  const activeLang = resolveActiveLang();
  document.documentElement.lang = activeLang === "en" ? "en" : "zh-CN";
  rootEl.className = "shell" + (isInline ? " is-inline" : "");

  const srcBadge = !state.hubOnline
    ? renderToneBadge("直连", "warning", { iconic: true, icon: "warn", title: "直连模式" })
    : "";

  const openWebBtn = state.canOpenLinks
    ? `<button type="button" class="tone-btn tone-focus tone-touch-target" data-variant="secondary" data-size="sm" id="mcp-open-web">控制台</button>`
    : "";

  const curNext = String(state.currency).toUpperCase() === "CNY" ? "USD" : "CNY";
  const topbar = `
    <header class="mcp-topbar">
      <div class="mcp-brand-row">
        <svg class="mcp-brand-mark" viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <path d="M12 3.45C12.66 3.45 13.18 3.82 13.48 4.46L19.92 18.22C20.26 18.95 19.82 19.75 19.02 19.75H16.82C16.25 19.75 15.80 19.41 15.55 18.88L12.50 11.96C12.30 11.50 11.70 11.50 11.50 11.96L8.45 18.88C8.20 19.41 7.75 19.75 7.18 19.75H4.98C4.18 19.75 3.74 18.95 4.08 18.22L10.52 4.46C10.82 3.82 11.34 3.45 12 3.45Z" fill="currentColor"/>
          <circle cx="12" cy="17.45" r="1.95" fill="var(--brand-dot)"/>
        </svg>
        <span class="mcp-brand-title">AgyMate</span>
        ${srcBadge}
      </div>
      <div class="mcp-actions">
        <button type="button" class="tone-btn tone-focus tone-touch-target" data-variant="ghost" data-size="sm" id="mcp-lang-btn" aria-label="切换语言">${activeLang === "en" ? "中" : "EN"}</button>
        <button type="button" class="tone-btn tone-focus tone-touch-target" data-variant="ghost" data-size="sm" id="mcp-cur-btn" aria-label="切换货币">${String(state.currency).toUpperCase() === "CNY" ? "¥" : "$"}</button>
        <button type="button" class="tone-btn tone-focus tone-touch-target" data-variant="ghost" data-size="sm" id="mcp-refresh-btn" data-loading="${state.loading ? "true" : "false"}" ${state.loading ? "disabled" : ""}>
          <span class="tone-btn-label">刷新</span>
          ${state.loading ? '<span class="tone-btn-spinner" aria-hidden="true"><span class="tone-spinner" data-size="sm"></span></span>' : ""}
        </button>
        ${openWebBtn}
      </div>
    </header>`;

  ensureShellSlots();
  const topSlot = document.getElementById("mcp-slot-top");
  const tabsSlot = document.getElementById("mcp-slot-tabs");
  const bodySlot = document.getElementById("mcp-slot-body");
  const offlineSlot = document.getElementById("mcp-slot-offline");

  topSlot.innerHTML = topbar;
  renderToastSlot();

  if (isInline) {
    tabsSlot.innerHTML = "";
    offlineSlot.innerHTML = "";
    bodySlot.innerHTML = renderOverviewTab(true);
    localizeMcpDOM(topSlot);
    localizeMcpDOM(bodySlot);
    bindEvents(curNext);
    return;
  }

  const tabs = [
    ["overview", "总览"],
    ["telemetry", "账单"],
    ["sessions", "会话"],
    ["profiles", "实例"],
    ["doctor", "体检"],
  ];
  const tabsHTML = `
    <nav class="mcp-tabs-nav" aria-label="视图切换">
      <div class="tone-tabs-list tone-no-scrollbar" role="tablist">
        ${tabs
          .map(([k, lbl]) => {
            const active = state.tab === k;
            return `<button type="button" class="tone-tabs-trigger tone-focus tone-touch-target" role="tab" aria-selected="${active}" data-state="${active ? "active" : "inactive"}" tabindex="${active ? "0" : "-1"}" data-tab="${k}">${lbl}</button>`;
          })
          .join("")}
      </div>
    </nav>`;

  let bodyHTML = "";
  switch (state.tab) {
    case "telemetry":
      bodyHTML = renderTelemetryTab();
      break;
    case "sessions":
      bodyHTML = renderSessionsTab();
      break;
    case "profiles":
      bodyHTML = renderProfilesTab();
      break;
    case "doctor":
      bodyHTML = renderDoctorTab();
      break;
    default:
      bodyHTML = renderOverviewTab(false);
      break;
  }

  const offlineHint = !state.hubOnline
    ? `<div class="tone-alert mcp-summary-bar" role="status" data-tone="warning">
        <span class="mcp-summary-main">
          <span class="tone-alert-icon" aria-hidden="true">${SVG_ICONS.warn}</span>
          <span class="mcp-summary-text">Hub 未连接，已切至直连采集 · 运行 <code class="mcp-code-inline">agymate service restart</code> 恢复</span>
        </span>
      </div>`
    : "";

  tabsSlot.innerHTML = tabsHTML;
  bodySlot.innerHTML = bodyHTML;
  offlineSlot.innerHTML = offlineHint;
  localizeMcpDOM(topSlot);
  localizeMcpDOM(tabsSlot);
  localizeMcpDOM(bodySlot);
  localizeMcpDOM(offlineSlot);
  bindEvents(curNext);
}

function bindRovingFocus(container, itemSelector) {
  if (!container) return;
  container.addEventListener("keydown", (e) => {
    const keys = ["ArrowLeft", "ArrowRight", "Home", "End"];
    if (!keys.includes(e.key)) return;
    const items = Array.from(container.querySelectorAll(itemSelector));
    if (!items.length) return;
    const idx = items.indexOf(document.activeElement);
    if (idx < 0) return;
    e.preventDefault();
    let next = idx;
    if (e.key === "ArrowRight") next = (idx + 1) % items.length;
    else if (e.key === "ArrowLeft") next = (idx - 1 + items.length) % items.length;
    else if (e.key === "Home") next = 0;
    else if (e.key === "End") next = items.length - 1;
    const target = items[next];
    const focusAttr = ["data-tab", "data-preset", "data-mode", "data-source"].find((a) => target.hasAttribute(a));
    const focusVal = focusAttr ? target.getAttribute(focusAttr) : null;
    target.click();
    if (focusAttr && focusVal) {
      const nextEl = rootEl.querySelector(`[${focusAttr}="${CSS.escape(focusVal)}"]`);
      if (nextEl) nextEl.focus();
    }
  });
}

function bindEvents(curNext) {
  const toastClose = document.getElementById("mcp-toast-close");
  if (toastClose) {
    toastClose.addEventListener("click", () => {
      if (toastTimer) {
        clearTimeout(toastTimer);
        toastTimer = null;
      }
      state.toast = "";
      state.toastErr = false;
      render();
    });
  }

  const langBtn = document.getElementById("mcp-lang-btn");
  if (langBtn) {
    langBtn.addEventListener("click", () => {
      state.lang = resolveActiveLang() === "en" ? "zh" : "en";
      render();
    });
  }

  const telArgs = () => ({
    preset: state.preset,
    mode: state.mode,
    source: state.source,
    workspace: state.workspace,
    instance: state.instanceFilter,
  });

  const refreshBtn = document.getElementById("mcp-refresh-btn");
  if (refreshBtn) {
    refreshBtn.addEventListener("click", () => {
      if (state.tab === "telemetry") {
        void querySection("telemetry", telArgs());
      } else if (state.tab === "sessions") {
        void querySection("sessions", {
          query: state.searchQuery,
          instance: state.instanceFilter,
          limit: 25,
        });
      } else if (state.tab === "doctor") {
        void Promise.all([querySection("doctor"), querySection("cache", { keep: 20 })]);
      } else {
        void querySection("overview", { refresh: true });
      }
    });
  }

  const curBtn = document.getElementById("mcp-cur-btn");
  if (curBtn) {
    curBtn.addEventListener("click", () => {
      state.currency = curNext;
      render();
      void runAction("set_currency", { currency: curNext });
    });
  }

  const webBtn = document.getElementById("mcp-open-web");
  if (webBtn) {
    webBtn.addEventListener("click", () => {
      void app.openLink({ url: safeHubUrl(state.hubUrl) });
    });
  }

  bindRovingFocus(rootEl.querySelector(".tone-tabs-list"), "[data-tab]");
  for (const seg of rootEl.querySelectorAll(".tone-segmented")) {
    bindRovingFocus(seg, ".tone-segmented-item");
  }

  for (const el of rootEl.querySelectorAll("[data-tab]")) {
    el.addEventListener("click", () => {
      const tab = el.getAttribute("data-tab");
      state.tab = tab;
      render();
      if (tab === "telemetry" && !state.telemetry) {
        void querySection("telemetry", telArgs());
      } else if (tab === "sessions" && !state.sessions) {
        void querySection("sessions", {
          query: state.searchQuery,
          instance: state.instanceFilter,
          limit: 25,
        });
      } else if (tab === "doctor" && (!state.doctor || !state.cache)) {
        void Promise.all([querySection("doctor"), querySection("cache", { keep: 20 })]);
      } else if ((tab === "overview" || tab === "profiles") && !state.overview) {
        void querySection("overview");
      }
    });
  }

  for (const el of rootEl.querySelectorAll("[data-preset]")) {
    el.addEventListener("click", () => {
      state.preset = el.getAttribute("data-preset") || "today";
      void querySection("telemetry", telArgs());
    });
  }

  for (const el of rootEl.querySelectorAll("[data-mode]")) {
    el.addEventListener("click", () => {
      state.mode = el.getAttribute("data-mode") || "std";
      void querySection("telemetry", telArgs());
    });
  }

  for (const el of rootEl.querySelectorAll("[data-source]")) {
    el.addEventListener("click", () => {
      state.source = el.getAttribute("data-source") || "all";
      void querySection("telemetry", telArgs());
    });
  }

  const wsSelect = document.getElementById("mcp-ws-select");
  if (wsSelect) {
    wsSelect.addEventListener("change", () => {
      state.workspace = wsSelect.value || "all";
      void querySection("telemetry", telArgs());
    });
  }

  const searchForm = document.getElementById("mcp-search-form");
  const searchInp = document.getElementById("mcp-search-input");
  let isComposingSearch = false;
  if (searchInp) {
    searchInp.addEventListener("compositionstart", () => {
      isComposingSearch = true;
    });
    searchInp.addEventListener("compositionend", () => {
      isComposingSearch = false;
    });
    searchInp.addEventListener("keydown", (e) => {
      if (e.key === "Enter" && (isComposingSearch || e.isComposing || e.keyCode === 229)) {
        e.preventDefault();
      }
    });
  }
  if (searchForm) {
    searchForm.addEventListener("submit", (e) => {
      e.preventDefault();
      if (isComposingSearch) return;
      state.searchQuery = searchInp ? searchInp.value.trim() : "";
      void querySection("sessions", {
        query: state.searchQuery,
        instance: state.instanceFilter,
        limit: 25,
      });
    });
  }

  for (const el of rootEl.querySelectorAll("[data-act]")) {
    el.addEventListener("click", () => {
      const act = el.getAttribute("data-act");
      const id = el.getAttribute("data-id");
      if (act && id) {
        void runAction(act, { instance: id });
      }
    });
  }

  const docFix = document.getElementById("mcp-doc-fix");
  if (docFix) {
    docFix.addEventListener("click", () => {
      void runAction("doctor_fix");
    });
  }
}

app.ontoolinput = ({ arguments: args }) => {
  if (args && typeof args === "object" && args.tab) {
    const t = String(args.tab).trim().toLowerCase();
    if (VALID_TABS.has(t)) state.tab = t;
  }
  render();
};

app.ontoolresult = (result) => {
  applyStructuredPayload(result?.structuredContent);
  render();
};

app.onhostcontextchanged = (ctx) => {
  applyHostCtx(ctx);
};

async function boot() {
  syncInitialTheme();
  try {
    await app.connect();
    applyHostCtx(app.getHostContext());
    const caps = app.getHostCapabilities();
    state.canOpenLinks = Boolean(caps?.openLinks);
    if (!state.overview) {
      void querySection("overview");
    } else {
      render();
    }
  } catch (err) {
    const activeLang = resolveActiveLang();
    document.documentElement.lang = activeLang === "en" ? "en" : "zh-CN";
    rootEl.innerHTML = `
      <div class="tone-alert" role="alert" data-tone="destructive">
        <span class="tone-alert-icon" aria-hidden="true">${SVG_ICONS.error}</span>
        <div>
          <p class="tone-alert-title">无法连接 MCP App 宿主</p>
          <p class="tone-alert-body">${esc(err?.message || String(err))}</p>
        </div>
      </div>`;
    localizeMcpDOM(rootEl);
  }
}

void boot();
