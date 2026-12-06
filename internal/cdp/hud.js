(() => {
  const HOST_ID = 'agymate-hud-host';
  const OVERLAY_ID = 'agymate-overlay-host';
  const COMPOSER_ATTR = 'data-agymate-composer-host';
  const LEGACY_POS_KEY = 'agymate_hud_pos_v1';
  const POS_KEY = 'agymate_hud_pos_v2';
  const TAB_KEY = 'agymate_hud_tab_v1';

  // Teardown previous hot-reloaded instance cleanly without clobbering a freshly assigned fingerprint
  if (typeof window.__agymateHudRemove === 'function') {
    const prevFp = window.__agymateHudFp;
    try { window.__agymateHudRemove(); } catch {}
    if (prevFp && !window.__agymateHudFp) {
      try { window.__agymateHudFp = prevFp; } catch {}
    }
  }
  try { localStorage.removeItem(LEGACY_POS_KEY); } catch {}
  try {
    document.getElementById(HOST_ID)?.remove();
    document.getElementById(OVERLAY_ID)?.remove();
    document.querySelectorAll?.(`[${COMPOSER_ATTR}]`).forEach((el) => el.remove());
  } catch {}

  const VALID_POSITIONS = new Set(['top-right', 'top-left', 'bottom-right', 'bottom-left']);
  function normalizePos(pos) {
    const p = String(pos || '').trim().toLowerCase();
    return VALID_POSITIONS.has(p) ? p : 'top-right';
  }

  // ---- Theme tokens (Claude Editorial & Product System — Register C · Agent Workspace) ----
  const THEME_VARS_CSS = `
    :host {
      all: initial;
      -webkit-app-region: no-drag;
      /* Product App Dark (claude.ai #262624 canvas + #1f1e1d recessed + #30302e elevated) */
      --agy-panel-bg: #262624;
      --agy-bg-subtle: #1f1e1d;
      --agy-bg-recessed: #1f1e1d;
      --agy-card-bg: #30302e;
      --agy-fg: #faf9f5;
      --agy-fg-strong: #faf9f5;
      --agy-fg-secondary: #c2c0b6;
      --agy-muted: #9c9a92;
      --agy-dim: #73726c;
      --agy-hover: rgba(250, 249, 245, 0.055);
      --agy-active: rgba(250, 249, 245, 0.095);
      --agy-border: #3d3d3a;
      --agy-border-strong: #4d4c48;
      --agy-divider: rgba(250, 249, 245, 0.09);
      --agy-card-border: #3d3d3a;
      --agy-track: rgba(250, 249, 245, 0.1);
      --agy-ring-track: rgba(250, 249, 245, 0.1);
      --agy-shadow: 0 12px 36px rgba(0, 0, 0, 0.5), 0 0 0 1px rgba(250, 249, 245, 0.1);
      --agy-shadow-sm: 0 1px 4px rgba(0, 0, 0, 0.3), 0 0 0 1px rgba(250, 249, 245, 0.06);
      --agy-tip-shadow: 0 8px 26px rgba(0, 0, 0, 0.44), 0 0 0 1px rgba(250, 249, 245, 0.09);

      --agy-btn-primary-bg: #faf9f5;
      --agy-btn-primary-fg: #141413;
      --agy-tab-track: #1f1e1d;
      --agy-tab-active: #30302e;

      --agy-clay: #d97757;
      --agy-clay-ink: #e48a6b;
      --agy-focus: #c46849;
      --agy-accent: #72ae99;
      --agy-accent-hover: #84bfa9;
      --agy-app-blue: #72ae99;
      --agy-accent-bg: rgba(98, 153, 135, 0.18);
      --agy-accent-soft: rgba(250, 249, 245, 0.09);
      --agy-ok: #84bfa9;
      --agy-ok-dot: #72ae99;
      --agy-ok-bg: rgba(98, 153, 135, 0.18);
      --agy-warn: #e69274;
      --agy-warn-bg: rgba(217, 119, 87, 0.18);
      --agy-orange: #e69274;
      --agy-danger: #e37368;
      --agy-danger-bg: rgba(191, 77, 67, 0.2);
      --agy-teal: #7cb0df;
      --agy-teal-bg: rgba(106, 155, 204, 0.18);
      --agy-compacted: #a49fd8;
      --agy-compacted-bg: rgba(130, 125, 189, 0.2);

      /* Claude Publication Chart Spectrum */
      --agy-seg-sys: #9c9a92;
      --agy-seg-custom: #a49fd8;
      --agy-seg-user: #7cb0df;
      --agy-seg-agent: #72ae99;
      --agy-seg-tool: #e48a6b;

      /* Warm Terracotta Activity Heatmap Scale */
      --agy-heat-0: rgba(250, 249, 245, 0.055);
      --agy-heat-1: rgba(217, 119, 87, 0.24);
      --agy-heat-2: rgba(217, 119, 87, 0.46);
      --agy-heat-3: rgba(217, 119, 87, 0.72);
      --agy-heat-4: #e48a6b;

      --agy-font-serif: "Newsreader", Georgia, "PingFang SC", "Noto Sans SC", "Microsoft YaHei", "Hiragino Sans GB", serif;
      --agy-font-sans: "Inter", system-ui, -apple-system, BlinkMacSystemFont, "PingFang SC", "Noto Sans SC", "Microsoft YaHei", "Hiragino Sans GB", sans-serif;
      --agy-font-mono: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
      --agy-ease-expo: cubic-bezier(0.19, 1, 0.22, 1);
      --agy-ease-cubic: cubic-bezier(0.165, 0.84, 0.44, 1);
      --agy-spring: linear(0, 0.2459, 0.6526, 0.9468, 1.0764, 1.0915, 1.0585, 1.0219, 0.9993, 0.9914, 0.9921, 0.9957, 0.9988, 1.0004, 1);

      color-scheme: dark;
      font-family: var(--agy-font-sans);
      -webkit-font-smoothing: antialiased;
      font-synthesis-weight: none;
    }
    :host([data-theme="light"]) {
      /* Warm Parchment Light Register (#faf9f5 canvas + #f5f4ed recessed + #ffffff elevated) */
      --agy-panel-bg: #faf9f5;
      --agy-bg-subtle: #f5f4ed;
      --agy-bg-recessed: #f5f4ed;
      --agy-card-bg: #ffffff;
      --agy-fg: #141413;
      --agy-fg-strong: #141413;
      --agy-fg-secondary: #4d4c48;
      --agy-muted: #5e5d59;
      --agy-dim: #87867f;
      --agy-hover: rgba(20, 20, 19, 0.048);
      --agy-active: rgba(20, 20, 19, 0.08);
      --agy-border: #e8e6dc;
      --agy-border-strong: #d1cfc5;
      --agy-divider: #e8e6dc;
      --agy-card-border: #e8e6dc;
      --agy-track: #e8e6dc;
      --agy-ring-track: #e8e6dc;
      --agy-shadow: 0 12px 36px rgba(20, 20, 19, 0.12), 0 0 0 1px rgba(20, 20, 19, 0.08);
      --agy-shadow-sm: 0 1px 4px rgba(20, 20, 19, 0.05), 0 0 0 1px rgba(20, 20, 19, 0.04);
      --agy-tip-shadow: 0 4px 20px rgba(20, 20, 19, 0.07), 0 0 0 1px rgba(20, 20, 19, 0.08);

      --agy-btn-primary-bg: #141413;
      --agy-btn-primary-fg: #faf9f5;
      --agy-tab-track: #f0eee6;
      --agy-tab-active: #ffffff;

      --agy-clay: #d97757;
      --agy-clay-ink: #b04e2d;
      --agy-focus: #c46849;
      --agy-accent: #528876;
      --agy-accent-hover: #3c6e5d;
      --agy-app-blue: #528876;
      --agy-accent-bg: color-mix(in srgb, #bcd1ca 40%, #faf9f5);
      --agy-accent-soft: #e8e6dc;
      --agy-ok: #3c6e5d;
      --agy-ok-dot: #528876;
      --agy-ok-bg: color-mix(in srgb, #bcd1ca 40%, #faf9f5);
      --agy-warn: #b55432;
      --agy-warn-bg: color-mix(in srgb, #ebc9b7 44%, #faf9f5);
      --agy-orange: #c6613f;
      --agy-danger: #bf4d43;
      --agy-danger-bg: color-mix(in srgb, #ebcece 46%, #faf9f5);
      --agy-teal: #5d8fc2;
      --agy-teal-bg: color-mix(in srgb, #cde2fb 46%, #faf9f5);
      --agy-compacted: #7670b3;
      --agy-compacted-bg: color-mix(in srgb, #cbcadb 38%, #faf9f5);

      /* Claude Publication Chart Spectrum */
      --agy-seg-sys: #87867f;
      --agy-seg-custom: #7670b3;
      --agy-seg-user: #6a9bcc;
      --agy-seg-agent: #528876;
      --agy-seg-tool: #d97757;

      /* Warm Terracotta Activity Heatmap Scale */
      --agy-heat-0: #f0eee6;
      --agy-heat-1: #f0d7c9;
      --agy-heat-2: #e5ad92;
      --agy-heat-3: #d97757;
      --agy-heat-4: #b04e2d;

      color-scheme: light;
    }
    *, *::before, *::after { box-sizing: border-box; }
  `;

  // ---- Top Header Toolbar Dock CSS (Claude minimal toolbar units) ----
  const TOPBAR_CSS = THEME_VARS_CSS + `
    :host {
      display: inline-flex;
      align-items: center;
      height: 28px;
      flex-shrink: 0;
      vertical-align: middle;
      user-select: none;
      -webkit-user-select: none;
      -webkit-app-region: no-drag;
    }
    :host([data-dock="flow"]) {
      position: relative !important;
      top: auto !important;
      right: auto !important;
      left: auto !important;
      bottom: auto !important;
      margin-right: 4px;
    }
    :host([data-dock="fixed"]) {
      position: fixed;
      top: 6px;
      right: 16px;
      z-index: 2147483000;
      padding: 2px 4px;
      border-radius: 10px;
      background: var(--agy-panel-bg);
      box-shadow: var(--agy-tip-shadow);
    }
    .tb {
      display: inline-flex;
      align-items: center;
      gap: 2px;
      height: 28px;
      font-size: 12px;
      line-height: 1;
      color: var(--agy-fg);
      -webkit-font-smoothing: antialiased;
    }
    .unit {
      all: unset;
      display: inline-flex;
      align-items: center;
      gap: 5px;
      height: 26px;
      padding: 0 7px;
      border-radius: 6px;
      border: 1px solid transparent;
      color: var(--agy-fg-secondary);
      font-size: 12px;
      font-weight: 500;
      font-variant-numeric: tabular-nums;
      white-space: nowrap;
      cursor: pointer;
      -webkit-app-region: no-drag;
      transition: background-color 75ms linear, color 100ms linear;
    }
    .unit:hover, .unit:focus-visible {
      background: var(--agy-hover);
      color: var(--agy-fg-strong);
    }
    .unit[data-active="true"] {
      background: var(--agy-active);
      color: var(--agy-fg-strong);
    }
    .dot {
      width: 6.5px;
      height: 6.5px;
      border-radius: 50%;
      flex: none;
      background: var(--agy-dim);
      transition: background-color 150ms ease;
    }
    .dot.running {
      background: var(--agy-ok-dot);
    }
    .dot.waiting {
      background: var(--agy-warn);
    }
    .dot.offline {
      background: var(--agy-dim);
      opacity: 0.55;
    }
    .inst-lbl {
      font-size: 11.5px;
      font-weight: 500;
      color: var(--agy-fg-secondary);
      max-width: 72px;
      overflow: hidden;
      text-overflow: ellipsis;
    }
    .unit:hover .inst-lbl, .unit[data-active="true"] .inst-lbl {
      color: var(--agy-fg-strong);
    }
    .div {
      width: 1px;
      height: 12px;
      background: var(--agy-divider);
      margin: 0 1px;
      flex: none;
    }
    .ring-svg {
      width: 16px;
      height: 16px;
      flex: none;
      display: block;
    }
    .ring-track {
      stroke: var(--agy-ring-track);
    }
    .ring-fill {
      transition: stroke-dashoffset 260ms var(--agy-ease-cubic), stroke 150ms ease;
    }
    .val {
      font-variant-numeric: tabular-nums;
      font-weight: 600;
      font-size: 11.5px;
      color: var(--agy-fg-strong);
    }
    .lbl {
      font-size: 11px;
      color: var(--agy-muted);
      font-weight: 500;
    }
    .val.ok { color: var(--agy-fg-strong); }
    .val.warn { color: var(--agy-warn); }
    .val.danger { color: var(--agy-danger); }
    .val.compacted { color: var(--agy-compacted); }
    .bolt {
      display: inline-flex;
      align-items: center;
      color: var(--agy-muted);
    }
    .icon-btn {
      padding: 0 6px;
      color: var(--agy-muted);
    }
    .icon-btn:hover {
      color: var(--agy-fg-strong);
    }
    .alert-pill {
      display: none;
      width: 5px;
      height: 5px;
      border-radius: 50%;
      background: var(--agy-danger);
    }
    .alert-pill.on { display: inline-block; }

    /* Responsive 4-stage collapsing: wide -> compact -> minimal -> ring-only */
    :host([data-layout="compact"]) .unit { padding: 0 5px; gap: 4px; }
    :host([data-layout="compact"]) .lbl,
    :host([data-layout="compact"]) #u-inst .inst-lbl { display: none; }
    :host([data-layout="minimal"]) #u-inst,
    :host([data-layout="minimal"]) #u-speed,
    :host([data-layout="minimal"]) #u-cost,
    :host([data-layout="minimal"]) #d-1,
    :host([data-layout="minimal"]) #d-2 { display: none !important; }
    :host([data-layout="ring-only"]) #u-inst,
    :host([data-layout="ring-only"]) #u-quota,
    :host([data-layout="ring-only"]) #u-speed,
    :host([data-layout="ring-only"]) #u-cost,
    :host([data-layout="ring-only"]) #u-console,
    :host([data-layout="ring-only"]) .div { display: none !important; }
    :host([data-layout="ring-only"]) #u-ctx .val { display: none; }
  `;

  // ---- Composer Inline Ring + Pulse Capsule CSS ----
  const COMPOSER_CSS = THEME_VARS_CSS + `
    :host {
      display: inline-flex;
      align-items: center;
      margin-left: auto;
      margin-right: 4px;
      flex-shrink: 0;
      user-select: none;
      -webkit-user-select: none;
    }
    .cap {
      all: unset;
      display: inline-flex;
      align-items: center;
      gap: 5px;
      height: 24px;
      padding: 0 7px;
      border-radius: 6px;
      border: 1px solid transparent;
      color: var(--agy-muted);
      font-size: 11.5px;
      font-weight: 500;
      font-variant-numeric: tabular-nums;
      white-space: nowrap;
      cursor: pointer;
      transition: background-color 75ms linear, color 100ms linear;
    }
    .cap:hover, .cap[data-active="true"] {
      background: var(--agy-hover);
      color: var(--agy-fg-strong);
    }
    .cap-ring {
      width: 15px;
      height: 15px;
      flex: none;
      display: block;
    }
    .cap-ring .ring-track {
      stroke: var(--agy-ring-track);
    }
    .cap-ring .ring-fill {
      transition: stroke-dashoffset 260ms var(--agy-ease-cubic), stroke 150ms ease;
    }
    .cap-pct {
      font-weight: 600;
      color: var(--agy-fg);
    }
    .cap-pct.warn { color: var(--agy-warn); }
    .cap-pct.orange { color: var(--agy-warn); }
    .cap-pct.danger { color: var(--agy-danger); }
    .cap-pct.compacted { color: var(--agy-compacted); }
    .cap-sep {
      width: 1px;
      height: 10px;
      background: var(--agy-divider);
      flex: none;
    }
    .cap-tps {
      font-size: 11px;
      color: var(--agy-muted);
    }
    .cap-tps.live { color: var(--agy-fg-strong); }
  `;

  // ---- Overlay Portal CSS: Claude Whisper Tooltip + Unified 4-Tab Popover ----
  const OVERLAY_CSS = THEME_VARS_CSS + `
    :host {
      position: fixed;
      inset: 0;
      z-index: 2147483647;
      pointer-events: none;
      display: block;
    }

    /* Claude Whisper Tooltip (.tip) */
    .tip {
      position: fixed;
      min-width: 180px;
      max-width: 280px;
      padding: 8px 11px;
      border-radius: 8px;
      background: var(--agy-card-bg);
      box-shadow: var(--agy-tip-shadow);
      color: var(--agy-fg);
      font-size: 11.5px;
      line-height: 1.5;
      font-variant-numeric: tabular-nums;
      pointer-events: none;
      opacity: 0;
      visibility: hidden;
      transform: translateY(3px);
      transition: opacity 120ms var(--agy-ease-expo), transform 120ms var(--agy-ease-expo), visibility 120ms;
    }
    .tip.open {
      opacity: 1;
      visibility: visible;
      transform: translateY(0);
    }
    .tip-title {
      font-size: 11px;
      color: var(--agy-muted);
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
      margin-bottom: 2px;
    }
    .tip-hero {
      font-size: 12.5px;
      font-weight: 500;
      color: var(--agy-fg-strong);
      margin-bottom: 1px;
    }
    .tip-hero.warn { color: var(--agy-warn); }
    .tip-hero.danger { color: var(--agy-danger); }
    .tip-hero.compacted { color: var(--agy-compacted); }
    .tip-sub {
      font-size: 11px;
      color: var(--agy-fg-secondary);
    }

    /* Unified 4-tab Claude Workspace Popover */
    .pop {
      position: fixed;
      width: 416px;
      max-width: calc(100vw - 16px);
      border-radius: 16px;
      background: var(--agy-panel-bg);
      box-shadow: var(--agy-shadow);
      color: var(--agy-fg);
      display: flex;
      flex-direction: column;
      pointer-events: none;
      opacity: 0;
      visibility: hidden;
      transform: translateY(-4px) scale(0.985);
      transition: opacity 180ms var(--agy-ease-expo), transform 180ms var(--agy-ease-expo), visibility 180ms;
      overflow: hidden;
    }
    .pop.up {
      transform: translateY(4px) scale(0.985);
    }
    .pop.open {
      pointer-events: auto;
      opacity: 1;
      visibility: visible;
      transform: translateY(0) scale(1);
    }

    .pop-head {
      padding: 14px 16px 12px;
      border-bottom: 1px solid var(--agy-divider);
      background: var(--agy-panel-bg);
      display: flex;
      flex-direction: column;
      gap: 11px;
    }
    .head-row {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
      min-height: 26px;
    }
    .head-id {
      display: flex;
      align-items: center;
      gap: 7px;
      min-width: 0;
      flex: 1;
    }
    .head-ray {
      width: 14px;
      height: 14px;
      color: var(--agy-clay);
      flex: none;
    }
    .acct-meta {
      font-family: var(--agy-font-serif);
      font-size: 15px;
      font-weight: 500;
      letter-spacing: -0.01em;
      color: var(--agy-fg-strong);
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
      min-width: 0;
    }
    .pill-tag {
      font-size: 11px;
      font-weight: 500;
      color: var(--agy-muted);
      white-space: nowrap;
      flex: none;
    }
    .state-tag {
      display: inline-flex;
      align-items: center;
      gap: 4.5px;
      height: 20px;
      font-size: 11px;
      font-weight: 500;
      padding: 0 7px;
      border-radius: 9999px;
      background: var(--agy-ok-bg);
      color: var(--agy-ok);
      white-space: nowrap;
      flex: none;
    }
    .state-tag i {
      width: 5px;
      height: 5px;
      border-radius: 50%;
      background: currentColor;
      display: block;
      flex: none;
    }
    .state-tag.running { background: var(--agy-ok-bg); color: var(--agy-ok); }
    .state-tag.waiting { background: var(--agy-warn-bg); color: var(--agy-warn); }
    .state-tag.offline { background: var(--agy-active); color: var(--agy-muted); }

    .head-acts {
      display: inline-flex;
      align-items: center;
      gap: 3px;
      flex: none;
    }
    .h-btn {
      all: unset;
      display: inline-flex;
      align-items: center;
      justify-content: center;
      gap: 4px;
      height: 26px;
      padding: 0 8px;
      border-radius: 8px;
      font-size: 11.5px;
      font-weight: 500;
      color: var(--agy-fg-secondary);
      background: transparent;
      text-decoration: none;
      cursor: pointer;
      white-space: nowrap;
      transition:
        background-color 60ms var(--agy-ease-cubic),
        color 60ms var(--agy-ease-cubic),
        opacity 60ms var(--agy-ease-cubic),
        transform 120ms var(--agy-spring);
    }
    .h-btn:focus-visible,
    .tab:focus-visible {
      outline: 2px solid var(--agy-focus);
      outline-offset: 2px;
    }
    .h-btn.icon-only {
      width: 26px;
      padding: 0;
      color: var(--agy-muted);
    }
    .h-btn:hover {
      background: var(--agy-hover);
      color: var(--agy-fg-strong);
    }
    .h-btn:active { transform: scale(0.985) translateY(0.5px); }
    .h-btn.primary {
      margin-left: 3px;
      padding: 0 10px;
      background: var(--agy-btn-primary-bg);
      color: var(--agy-btn-primary-fg);
      font-weight: 500;
    }
    .h-btn.primary:hover {
      background: var(--agy-btn-primary-bg);
      color: var(--agy-btn-primary-fg);
      opacity: 0.88;
    }

    /* Claude Segmented Pill Tabs */
    .tabs {
      display: grid;
      grid-template-columns: repeat(4, minmax(0, 1fr));
      gap: 2px;
      padding: 3px;
      border-radius: 10px;
      background: var(--agy-tab-track);
      border: 1px solid var(--agy-border);
    }
    .tab {
      all: unset;
      display: inline-flex;
      align-items: center;
      justify-content: center;
      height: 26px;
      padding: 0 6px;
      border-radius: 7px;
      font-size: 12px;
      font-weight: 500;
      color: var(--agy-muted);
      cursor: pointer;
      white-space: nowrap;
      overflow: hidden;
      text-overflow: ellipsis;
      transition:
        background-color 60ms var(--agy-ease-cubic),
        color 60ms var(--agy-ease-cubic),
        box-shadow 60ms var(--agy-ease-cubic);
    }
    .tab:hover {
      color: var(--agy-fg-strong);
    }
    .tab.on {
      background: var(--agy-tab-active);
      color: var(--agy-fg-strong);
      box-shadow: var(--agy-shadow-sm);
    }

    .pop-body {
      padding: 16px 16px 18px;
      overflow-y: auto;
      overscroll-behavior: contain;
      display: flex;
      flex-direction: column;
      gap: 18px;
      font-size: 12px;
      background: var(--agy-panel-bg);
    }
    .pop-body > * { flex: none; }
    .pop-body::-webkit-scrollbar { width: 6px; }
    .pop-body::-webkit-scrollbar-thumb {
      background: var(--agy-active);
      border-radius: 999px;
    }

    /* Claude Elevated Hero Card (Step-Shifted Flatness, 1px Warm Stone Border) */
    .card {
      padding: 16px 16px 15px;
      border-radius: 14px;
      background: var(--agy-card-bg);
      border: 1px solid var(--agy-border);
      display: flex;
      flex-direction: column;
      gap: 12px;
    }

    /* Borderless Editorial Section (zero box-in-box clutter) */
    .sec {
      display: flex;
      flex-direction: column;
      gap: 9px;
    }
    .card-h,
    .sec-h {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
      min-width: 0;
    }
    .c-title {
      font-size: 12.5px;
      font-weight: 500;
      color: var(--agy-fg-strong);
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
      min-width: 0;
    }
    .c-kicker {
      font-size: 11.5px;
      font-weight: 500;
      color: var(--agy-muted);
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
      min-width: 0;
    }
    .c-count {
      font-size: 11px;
      color: var(--agy-dim);
      font-variant-numeric: tabular-nums;
      flex: none;
    }
    .card-head-right {
      display: inline-flex;
      align-items: center;
      gap: 6px;
      flex: none;
    }
    .plan-tag {
      font-size: 11px;
      font-weight: 500;
      color: var(--agy-dim);
      white-space: nowrap;
    }
    .mono {
      font-family: var(--agy-font-mono);
      font-variant-numeric: tabular-nums;
    }

    /* Editorial Badges */
    .badge-mini {
      display: inline-flex;
      align-items: center;
      gap: 4px;
      height: 19px;
      font-size: 10.5px;
      font-weight: 500;
      padding: 0 7px;
      border-radius: 9999px;
      background: var(--agy-active);
      color: var(--agy-fg-secondary);
      white-space: nowrap;
      flex: none;
    }
    .badge-mini.info { background: var(--agy-teal-bg); color: var(--agy-teal); }
    .badge-mini.ok { background: var(--agy-ok-bg); color: var(--agy-ok); }
    .badge-mini.compacted { background: var(--agy-compacted-bg); color: var(--agy-compacted); }
    .badge-mini.warn { background: var(--agy-warn-bg); color: var(--agy-warn); }
    .badge-mini.danger { background: var(--agy-danger-bg); color: var(--agy-danger); }

    /* =====================================================================
     * Circular Quota Rings (Claude Mineral / Sky / Clay / Error Palette)
     * ===================================================================== */
    .ring-row {
      display: flex;
      align-items: flex-start;
      justify-content: space-around;
      flex-wrap: wrap;
      gap: 14px 8px;
      padding: 4px 0 2px;
    }
    .ring-item {
      display: flex;
      flex-direction: column;
      align-items: center;
      gap: 7px;
      min-width: 72px;
      flex: 0 1 auto;
      padding: 4px 6px;
      margin: -4px -2px;
      border-radius: 8px;
      transition: background-color 60ms var(--agy-ease-cubic);
    }
    .ring-item:hover {
      background: var(--agy-hover);
    }
    .ring-item.is-disabled {
      opacity: 0.45;
    }
    .ring-wrap {
      position: relative;
      width: 56px;
      height: 56px;
      display: inline-flex;
      align-items: center;
      justify-content: center;
      flex: none;
    }
    .q-ring-svg {
      width: 56px;
      height: 56px;
      transform: rotate(-90deg);
      display: block;
    }
    .q-ring-track {
      fill: none;
      stroke: var(--agy-ring-track);
      stroke-width: 3.25;
    }
    .q-ring-arc {
      fill: none;
      stroke: var(--agy-app-blue);
      stroke-width: 3.25;
      stroke-linecap: round;
      transition: stroke-dashoffset 260ms var(--agy-ease-cubic);
    }
    .q-ring-arc.warn { stroke: var(--agy-clay); }
    .q-ring-arc.danger { stroke: var(--agy-danger); }
    .q-ring-arc.ctx { stroke: var(--agy-teal); }
    .q-ring-arc.compacted { stroke: var(--agy-compacted); }
    .q-ring-arc.muted { stroke: var(--agy-dim); }
    .q-ring-arc.empty { stroke-opacity: 0; }
    .ring-pct {
      position: absolute;
      inset: 0;
      display: flex;
      align-items: center;
      justify-content: center;
      font-size: 13px;
      font-weight: 500;
      font-variant-numeric: tabular-nums;
      color: var(--agy-fg-strong);
      letter-spacing: -0.015em;
    }
    .ring-pct.warn { color: var(--agy-warn); }
    .ring-pct.danger { color: var(--agy-danger); }
    .ring-pct.compacted { color: var(--agy-compacted); }
    .ring-meta {
      display: flex;
      flex-direction: column;
      align-items: center;
      gap: 2px;
      line-height: 1.25;
      text-align: center;
      min-width: 0;
    }
    .ring-lbl {
      font-size: 11.5px;
      font-weight: 500;
      color: var(--agy-fg-secondary);
      white-space: nowrap;
    }
    .ring-sub {
      font-size: 10.5px;
      color: var(--agy-dim);
      font-variant-numeric: tabular-nums;
      white-space: nowrap;
    }
    .ring-sub.warn { color: var(--agy-warn); font-weight: 500; }
    .ring-sub.danger { color: var(--agy-danger); font-weight: 500; }

    .card-foot {
      padding-top: 10px;
      border-top: 1px solid var(--agy-divider);
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
      font-size: 11px;
      color: var(--agy-muted);
      font-variant-numeric: tabular-nums;
    }
    .card-foot .warn { color: var(--agy-warn); font-weight: 500; }
    .card-foot .danger { color: var(--agy-danger); font-weight: 500; }

    /* Context Hero Row */
    .ctx-hero {
      display: flex;
      align-items: center;
      gap: 16px;
    }
    .ctx-hero-info {
      flex: 1;
      min-width: 0;
      display: flex;
      flex-direction: column;
      gap: 8px;
    }
    .big-stat {
      display: flex;
      align-items: baseline;
      gap: 5px;
      min-width: 0;
    }
    .big-num {
      font-family: var(--agy-font-serif);
      font-size: 24px;
      font-weight: 500;
      letter-spacing: -0.015em;
      color: var(--agy-fg-strong);
      font-variant-numeric: tabular-nums;
      line-height: 1.15;
    }
    .big-of {
      font-size: 12px;
      color: var(--agy-muted);
      font-variant-numeric: tabular-nums;
    }
    .seg-bar {
      height: 4px;
      border-radius: 9999px;
      background: var(--agy-track);
      overflow: hidden;
      display: flex;
    }
    .seg-bar > span {
      height: 100%;
      transition: width 260ms var(--agy-ease-cubic);
    }

    /* 100-dot Usage Grid (20x5, borderless on warm parchment) */
    .dot-grid {
      display: grid;
      grid-template-columns: repeat(20, 1fr);
      gap: 4px;
      padding: 2px 0;
    }
    .dot-cell {
      aspect-ratio: 1;
      border-radius: 50%;
      background: var(--agy-track);
    }
    .dot-cell.filled {
      box-shadow: none;
    }

    /* Hairline Breakdown List */
    .bd-list {
      display: flex;
      flex-direction: column;
      border-top: 1px solid var(--agy-divider);
      border-bottom: 1px solid var(--agy-divider);
    }
    .bd-row {
      display: grid;
      grid-template-columns: 8px 1fr auto 42px;
      align-items: center;
      gap: 8px;
      font-size: 12px;
      padding: 7px 2px;
      border-bottom: 1px solid var(--agy-divider);
      transition: background-color 60ms var(--agy-ease-cubic);
    }
    .bd-row:last-child { border-bottom: 0; }
    .bd-row:hover { background: var(--agy-hover); }
    .bd-swatch { width: 7px; height: 7px; border-radius: 2px; }
    .bd-swatch.rnd { border-radius: 50%; }
    .bd-swatch.free { background: transparent; border: 1.5px solid var(--agy-dim); }
    .bd-name { color: var(--agy-fg); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .bd-tok { font-variant-numeric: tabular-nums; font-weight: 500; color: var(--agy-fg-strong); text-align: right; }
    .bd-pct { font-variant-numeric: tabular-nums; color: var(--agy-muted); text-align: right; font-size: 11px; }

    /* Editorial 4-Column KPI Strip (Newsreader 500 Values) */
    .kpi-strip {
      display: grid;
      grid-template-columns: repeat(4, minmax(0, 1fr));
      border: 1px solid var(--agy-border);
      border-radius: 12px;
      background: var(--agy-card-bg);
      overflow: hidden;
    }
    .kpi-cell {
      padding: 11px 11px;
      display: flex;
      flex-direction: column;
      gap: 4px;
      min-width: 0;
    }
    .kpi-cell + .kpi-cell {
      border-left: 1px solid var(--agy-divider);
    }
    .kpi-cell .k {
      font-size: 11px;
      font-weight: 500;
      color: var(--agy-muted);
      white-space: nowrap;
      overflow: hidden;
      text-overflow: ellipsis;
    }
    .kpi-cell .v {
      font-family: var(--agy-font-serif);
      font-size: 16.5px;
      font-weight: 500;
      letter-spacing: -0.015em;
      color: var(--agy-fg-strong);
      font-variant-numeric: tabular-nums;
      white-space: nowrap;
      overflow: hidden;
      text-overflow: ellipsis;
    }

    /* Interactive Context Curve */
    .curve-svg {
      width: 100%;
      height: 78px;
      display: block;
      overflow: visible;
    }

    /* Hairline Disclosure & Turn List (zero outer boxes) */
    .turn-list {
      display: flex;
      flex-direction: column;
      border-top: 1px solid var(--agy-divider);
      border-bottom: 1px solid var(--agy-divider);
    }
    .turn-item {
      border-bottom: 1px solid var(--agy-divider);
      background: transparent;
      overflow: hidden;
    }
    .turn-item:last-child { border-bottom: 0; }
    .turn-item.standalone {
      border-top: 1px solid var(--agy-divider);
      border-bottom: 1px solid var(--agy-divider);
    }
    .turn-sum {
      list-style: none;
      display: grid;
      grid-template-columns: 28px 1fr auto auto auto;
      align-items: center;
      gap: 7px;
      padding: 8px 2px;
      cursor: pointer;
      font-size: 11.5px;
      font-variant-numeric: tabular-nums;
      transition: background-color 60ms var(--agy-ease-cubic);
    }
    .turn-item.standalone > .turn-sum {
      grid-template-columns: 1fr auto auto;
      gap: 8px;
      padding: 9px 2px;
    }
    .turn-sum::-webkit-details-marker { display: none; }
    .turn-sum:hover { background: var(--agy-hover); }
    .fold-chev {
      display: inline-flex;
      align-items: center;
      color: var(--agy-dim);
      transition: transform 180ms var(--agy-ease-cubic);
    }
    details[open] > .turn-sum .fold-chev { transform: rotate(180deg); }
    .turn-idx { font-weight: 500; color: var(--agy-dim); font-size: 11px; }
    .turn-snip { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--agy-fg); }
    .turn-delta { font-size: 11px; color: var(--agy-muted); }
    .turn-tps { font-weight: 500; color: var(--agy-clay-ink); font-size: 11px; }
    .turn-detail {
      border-top: 1px solid var(--agy-divider);
      padding: 9px 10px;
      background: var(--agy-bg-recessed);
      border-radius: 0 0 8px 8px;
      display: flex;
      flex-direction: column;
      gap: 6px;
      font-size: 11px;
    }
    .td-grid {
      display: grid;
      grid-template-columns: 1fr 1fr;
      gap: 5px 14px;
    }
    .td-kv {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
      font-variant-numeric: tabular-nums;
    }
    .td-kv .k { color: var(--agy-muted); min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .td-kv .v { color: var(--agy-fg-strong); font-weight: 500; flex: none; }
    .tool-row {
      display: flex;
      justify-content: space-between;
      gap: 8px;
      font-size: 10.5px;
      padding: 4px 7px;
      border-radius: 6px;
      background: var(--agy-card-bg);
    }

    /* Other Accounts: Borderless Warm-Stone Mini-Ring Grid */
    .acct-grid {
      display: grid;
      grid-template-columns: repeat(2, minmax(0, 1fr));
      gap: 7px;
    }
    .acct-row {
      display: flex;
      align-items: center;
      gap: 7px;
      padding: 7px 10px;
      border-radius: 8px;
      background: var(--agy-bg-recessed);
      border: 1px solid var(--agy-border);
      min-width: 0;
      transition: background-color 60ms var(--agy-ease-cubic), border-color 60ms var(--agy-ease-cubic);
    }
    .acct-row:hover { background: var(--agy-hover); border-color: var(--agy-border-strong); }
    .mini-ring {
      width: 15px;
      height: 15px;
      transform: rotate(-90deg);
      flex: none;
      display: block;
    }
    .mini-ring .q-ring-track,
    .mini-ring .q-ring-arc {
      stroke-width: 2.5;
    }
    .acct-name {
      flex: 1;
      min-width: 0;
      font-size: 11.5px;
      font-weight: 500;
      color: var(--agy-fg);
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .acct-pct {
      font-size: 11px;
      font-weight: 500;
      font-variant-numeric: tabular-nums;
      color: var(--agy-fg-secondary);
      flex: none;
    }
    .acct-pct.warn { color: var(--agy-warn); }
    .acct-pct.danger { color: var(--agy-danger); }

    /* Model Quota Inline Row inside Disclosure */
    .mq-row {
      display: grid;
      grid-template-columns: minmax(0, 1fr) 44px 32px auto;
      align-items: center;
      gap: 8px;
      padding: 5px 2px;
      font-size: 11px;
      font-variant-numeric: tabular-nums;
    }
    .mq-row + .mq-row { border-top: 1px solid var(--agy-divider); }
    .mq-name {
      color: var(--agy-fg);
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .mq-bar {
      height: 3.5px;
      border-radius: 9999px;
      background: var(--agy-track);
      overflow: hidden;
    }
    .mq-bar > i {
      display: block;
      height: 100%;
      border-radius: inherit;
      background: var(--agy-app-blue);
    }
    .mq-bar > i.warn { background: var(--agy-clay); }
    .mq-bar > i.danger { background: var(--agy-danger); }
    .mq-pct {
      text-align: right;
      font-weight: 500;
      color: var(--agy-fg-strong);
    }
    .mq-pct.warn { color: var(--agy-warn); }
    .mq-pct.danger { color: var(--agy-danger); }
    .mq-reset {
      color: var(--agy-dim);
      font-size: 10.5px;
      min-width: 22px;
      text-align: right;
    }

    /* Recessed Banner (Colab) */
    .banner-row {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 10px;
      padding: 9px 12px;
      border-radius: 10px;
      background: var(--agy-bg-recessed);
      border: 1px solid var(--agy-border);
      font-size: 11.5px;
      color: var(--agy-fg-secondary);
    }
    .banner-row.burning {
      background: var(--agy-warn-bg);
      border-color: transparent;
      color: var(--agy-warn);
    }
    .banner-val {
      font-family: var(--agy-font-mono);
      font-weight: 500;
      color: var(--agy-fg-strong);
      font-size: 11.5px;
    }
    .banner-row.burning .banner-val { color: var(--agy-warn); }

    /* 12-week Warm Terracotta Activity Heatmap */
    .hm-wrap {
      display: grid;
      grid-template-columns: repeat(12, 1fr);
      gap: 3.5px;
    }
    .hm-col { display: grid; grid-template-rows: repeat(7, 1fr); gap: 3.5px; }
    .hm-cell {
      aspect-ratio: 1;
      border-radius: 3px;
      background: var(--agy-heat-0);
      cursor: pointer;
      transition: transform 60ms var(--agy-ease-cubic);
    }
    .hm-cell:hover { transform: scale(1.12); }
    .hm-cell[data-l="1"] { background: var(--agy-heat-1); }
    .hm-cell[data-l="2"] { background: var(--agy-heat-2); }
    .hm-cell[data-l="3"] { background: var(--agy-heat-3); }
    .hm-cell[data-l="4"] { background: var(--agy-heat-4); }
    .hm-legend {
      display: flex;
      align-items: center;
      justify-content: flex-end;
      gap: 4px;
      font-size: 10px;
      color: var(--agy-dim);
      margin-top: 2px;
    }
    .hm-legend i {
      width: 9px;
      height: 9px;
      border-radius: 2px;
      display: inline-block;
    }

    .empty-msg {
      padding: 24px 10px;
      text-align: center;
      color: var(--agy-muted);
      font-size: 12px;
    }

    @media (prefers-reduced-motion: reduce) {
      .tip, .pop, .h-btn, .tab, .q-ring-arc, .seg-bar > span, .fold-chev, .hm-cell {
        transition-duration: 1ms !important;
      }
      .h-btn:active { transform: none !important; }
    }
  `;

  // ---- Utilities ----
  const GUID_RE = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/i;

  function esc(s) {
    return String(s ?? '').replace(/[&<>"']/g, (c) => (
      { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]
    ));
  }

  function fmtTok(n) {
    n = Number(n || 0);
    if (!Number.isFinite(n) || n <= 0) return '0';
    if (n >= 1000000) return (n / 1000000).toFixed(n >= 10000000 ? 1 : 2).replace(/\.0+$/, '') + 'M';
    if (n >= 1000) return (n >= 100000 ? Math.round(n / 1000) : (n / 1000).toFixed(1).replace(/\.0$/, '')) + 'K';
    return String(Math.round(n));
  }

  function fmtMs(ms) {
    ms = Number(ms || 0);
    if (!Number.isFinite(ms) || ms <= 0) return '--';
    if (ms < 1000) return `${Math.round(ms)}ms`;
    return `${(ms / 1000).toFixed(2).replace(/\.?0+$/, '')}s`;
  }

  function hasChinese(s) {
    return /[\u4e00-\u9fa5]/.test(String(s || ''));
  }

  function zhBadge(raw) {
    const s = String(raw || '').trim();
    if (!s || /^main$/i.test(s)) return '主窗口';
    if (/^ide$/i.test(s)) return 'IDE';
    return s;
  }

  function zhStateClass(state) {
    const s = String(state || '').toLowerCase();
    if (s === 'waiting' || s === 'waiting_approval') return 'waiting';
    if (s === 'running') return 'running';
    if (s === 'offline') return 'offline';
    return '';
  }

  function zhStateText(state, stateLabel) {
    if (stateLabel && hasChinese(stateLabel)) return String(stateLabel).trim();
    const s = String(state || '').toLowerCase();
    if (s === 'waiting' || s === 'waiting_approval') return '待确认';
    if (s === 'running') return '运行中';
    if (s === 'offline') return '离线';
    return '空闲';
  }

  function shortPlan(planName) {
    const raw = String(planName || '').trim();
    if (!raw) return '';
    const low = raw.toLowerCase();
    if (low.includes('ultra')) return 'Ultra';
    if (/\bpro\b/.test(low)) return 'Pro';
    if (low.includes('team') || low.includes('enterprise') || low.includes('business')) return 'Team';
    if (low.includes('starter')) return 'Starter';
    if (low.includes('free') || low.includes('basic')) return 'Free';
    return raw.replace(/^google\s+ai\s+/i, '').replace(/\s+quota$/i, '').replace(/\s*套餐$/, '').trim();
  }

  function shortAcctName(email) {
    const s = String(email || '').trim();
    if (!s) return '未登录';
    return s.includes('@') ? s.split('@')[0] : s;
  }

  function fmtResetShort(resetLeft) {
    const s = String(resetLeft || '').trim();
    if (!s) return '';
    if (s === '即将重置' || s === '已重置') return '重置';
    if (s === '不足1分钟' || s.includes('1分钟内')) return '<1m';
    const dM = /(\d+)\s*(?:天|d)/i.exec(s);
    if (dM) return `${dM[1]}d`;
    const hM = /(\d+)\s*(?:小时|h)/i.exec(s);
    if (hM) return `${hM[1]}h`;
    const mM = /(\d+)\s*(?:分钟|分|m)/i.exec(s);
    if (mM) return `${mM[1]}m`;
    return s;
  }

  function shortBucketLabel(b) {
    const grpRaw = String(b.group || b.name || '').toLowerCase();
    const winRaw = String(b.window || b.name || '').toLowerCase();
    const grp = grpRaw.includes('gemini')
      ? 'Gemini'
      : (grpRaw.includes('claude') || grpRaw.includes('gpt') || grpRaw.includes('3p'))
        ? 'Claude'
        : String(b.group || '').replace(/\s+models$/i, '').trim();
    const win = /5\s*-?\s*h|five\s*hour|5\s*小时/i.test(winRaw)
      ? '5h'
      : /week|7\s*-?\s*d|周/i.test(winRaw)
        ? '周'
        : /day|daily|24\s*-?\s*h|日/i.test(winRaw)
          ? '日'
          : /month|30\s*-?\s*d|月/i.test(winRaw)
            ? '月'
            : '';
    if (grp && win) return `${grp} ${win}`;
    return grp || win || '配额';
  }

  function bucketWinRank(b) {
    const w = String(b.window || b.name || '').toLowerCase();
    if (/5\s*-?\s*h|five\s*hour|5\s*小时/i.test(w)) return 1;
    if (/day|daily|24\s*-?\s*h|日/i.test(w)) return 2;
    if (/week|7\s*-?\s*d|周/i.test(w)) return 3;
    return 4;
  }

  function zhPlan(planName) {
    const s = String(planName || '').trim();
    if (!s) return '';
    if (hasChinese(s)) return s;
    if (/ultra/i.test(s)) return 'Ultra 套餐';
    if (/\bpro\b/i.test(s)) return 'Pro 套餐';
    if (/team|enterprise|business/i.test(s)) return '团队套餐';
    if (/free|basic/i.test(s)) return '免费版';
    return s;
  }

  function zhResetLeft(raw) {
    let s = String(raw || '').trim();
    if (!s) return '';
    if (s === '即将重置' || s === '已重置') return s;
    if (s === '不足1分钟') return '1分钟内重置';
    if (s.includes('重置')) return s;
    return `${s}后重置`;
  }

  function zhShortWindow(raw, winHint) {
    const combined = `${raw || ''} ${winHint || ''}`.trim();
    if (/five\s*hour|5\s*-?\s*h(our)?s?|5\s*小时/i.test(combined)) return '5小时';
    if (/week(ly)?|7\s*-?\s*d(ay)?s?|周配额|周限额|每周/i.test(combined)) return '周配额';
    if (/day|daily|24\s*-?\s*h|日配额/i.test(combined)) return '日配额';
    if (/month(ly)?|30\s*-?\s*d|月配额/i.test(combined)) return '月配额';
    return hasChinese(raw) ? String(raw).trim() : '配额';
  }

  // ---- Theme detection from Antigravity host document ----
  function detectHostTheme() {
    try {
      const root = document.documentElement;
      const cs = getComputedStyle(root);
      const scheme = (cs.colorScheme || '').toLowerCase();
      if (scheme.includes('light') && !scheme.includes('dark')) return 'light';
      if (scheme.includes('dark') && !scheme.includes('light')) return 'dark';
      const nodes = [document.body, document.querySelector('div.h-screen.w-screen'), root];
      for (const n of nodes) {
        if (!n) continue;
        const bg = getComputedStyle(n).backgroundColor || '';
        const m = /^rgba?\(\s*([\d.]+)[,\s]+([\d.]+)[,\s]+([\d.]+)(?:[,\s/]+([\d.]+))?/.exec(bg);
        if (m && (m[4] === undefined || Number(m[4]) > 0.25)) {
          const lum = (0.2126 * Number(m[1]) + 0.7152 * Number(m[2]) + 0.0722 * Number(m[3])) / 255;
          return lum > 0.5 ? 'light' : 'dark';
        }
      }
      if (window.matchMedia?.('(prefers-color-scheme: light)')?.matches) return 'light';
    } catch {}
    return 'dark';
  }

  // ---- Conversation ID & React Fiber per-pane isolation ----
  function getUrlCascadeId() {
    try {
      const p = typeof location !== 'undefined' ? String(location.pathname || '') : '';
      const m = p.match(GUID_RE);
      return m ? m[0].toLowerCase() : '';
    } catch {}
    return '';
  }

  function resolveComposerPaneCascadeId(footerEl) {
    try {
      let n = footerEl;
      for (let d = 0; d < 12 && n && n !== document.body; d++, n = n.parentElement) {
        const fk = Object.keys(n).find((k) => k.startsWith('__reactFiber$'));
        if (fk) {
          let fiber = n[fk];
          for (let i = 0; i < 16 && fiber; i++, fiber = fiber.return) {
            const p = fiber.memoizedProps;
            if (p) {
              const cand = p.cascadeId || p.conversationId || p.value?.cascadeId || p.value?.conversationId;
              if (typeof cand === 'string' && GUID_RE.test(cand)) {
                return cand.match(GUID_RE)[0].toLowerCase();
              }
              const prov = p.value?.agentStateProvider;
              if (prov && typeof prov.getState === 'function') {
                try {
                  const st = prov.getState();
                  if (st && typeof st.conversationId === 'string' && GUID_RE.test(st.conversationId)) {
                    return st.conversationId.match(GUID_RE)[0].toLowerCase();
                  }
                  if (st && Array.isArray(st.turns) && st.turns.length === 0 && !st.conversationId) {
                    return '__draft__';
                  }
                } catch {}
              }
            }
          }
        }
      }
    } catch {}
    return getUrlCascadeId();
  }

  function contextColorTier(pct, warnPct, compacted) {
    if (pct >= 92) return { cls: 'danger', tone: 'danger', stroke: 'var(--agy-danger)' };
    if (pct >= (warnPct || 80)) return { cls: 'danger', tone: 'danger', stroke: 'var(--agy-danger)' };
    if (pct >= 60) return { cls: 'warn', tone: 'warn', stroke: 'var(--agy-warn)' };
    if (compacted) return { cls: 'compacted', tone: 'compacted', stroke: 'var(--agy-compacted)' };
    return { cls: '', tone: 'ctx', stroke: 'var(--agy-teal)' };
  }

  function quotaColorTier(pct, exhaustSoon) {
    if (pct < 0) return { cls: '', tone: '', stroke: 'var(--agy-dim)' };
    if (pct <= 15) return { cls: 'danger', tone: 'danger', stroke: 'var(--agy-danger)' };
    if (pct <= 35 || exhaustSoon) return { cls: 'warn', tone: 'warn', stroke: 'var(--agy-warn)' };
    return { cls: 'ok', tone: '', stroke: 'var(--agy-app-blue)' };
  }

  function pickCapsuleQuota(data) {
    const allBuckets = Array.isArray(data.buckets) ? data.buckets : [];
    const activeBuckets = allBuckets.filter((b) => !b.disabled);
    const buckets = activeBuckets.length > 0 ? activeBuckets : allBuckets;
    const activeModel = String(data.activeModel || '').toLowerCase();
    const scoreFamily = (b) => {
      const grp = String(b.group || b.name || '').toLowerCase();
      if (!activeModel) return false;
      if (activeModel.includes('claude')) return grp.includes('claude');
      if (activeModel.includes('gpt') || activeModel.includes('o1') || activeModel.includes('o3')) return grp.includes('gpt');
      if (activeModel.includes('gemini') || activeModel.includes('orchestrator')) return grp.includes('gemini');
      return false;
    };
    if (buckets.length > 0) {
      let lowestAll = null;
      let matching5h = null;
      for (const b of buckets) {
        const p = Number(b.pct);
        if (!Number.isFinite(p)) continue;
        if (!lowestAll || p < lowestAll.pct) lowestAll = { b, pct: p };
        const is5h = b.window === '5h' || /5\s*小时|five\s*hour/i.test(b.name || '');
        if (is5h && scoreFamily(b) && (!matching5h || p < matching5h.pct)) {
          matching5h = { b, pct: p };
        }
      }
      const chosen = (lowestAll && lowestAll.pct <= 15) ? lowestAll : (matching5h || lowestAll);
      if (chosen) {
        const soon = Boolean(chosen.b.exhaustsBeforeReset && chosen.b.hoursUntilEmpty > 0 && (chosen.pct <= 50 || chosen.b.hoursUntilEmpty <= 6));
        return {
          label: zhShortWindow(chosen.b.name, chosen.b.window),
          pct: chosen.pct,
          exhausting: Boolean(soon || chosen.pct <= 15),
        };
      }
    }
    const rawPct = Number(data.quotaPct ?? -1);
    if (rawPct >= 0) {
      return {
        label: zhShortWindow(data.quotaLabel || '5小时', ''),
        pct: rawPct,
        exhausting: rawPct <= 15,
      };
    }
    return null;
  }

  // ---- Runtime State ----
  let abortCtrl = null;
  let domObserver = null;
  let resizeObserver = null;
  let themeObserver = null;
  let observedTitlebarEl = null;
  let observedBodyEl = null;
  let relayoutRAF = 0;
  let themeRAF = 0;
  let domRelayoutTimer = null;
  let sidecarTimer = null;

  let latestData = null;
  let convCache = new Map(); // cascadeId -> { detail, context, fetchedAt }
  let activeTab = 'context';
  try {
    const savedTab = localStorage.getItem(TAB_KEY);
    if (['context', 'turns', 'quota', 'heatmap'].includes(savedTab)) activeTab = savedTab;
  } catch {}

  let popoverOpen = false;
  let popoverAnchorEl = null;
  let popoverDirection = 'down'; // 'down' | 'up'
  let popoverCascadeId = '';
  let tipTargetEl = null;
  let tipTimer = null;
  let currentTheme = detectHostTheme();
  let lastPopBodyKey = '';

  function createShadowHost(tag, id, css) {
    const host = document.createElement(tag);
    if (id) host.id = id;
    host.setAttribute('data-theme', currentTheme);
    const shadow = host.attachShadow({ mode: 'open' });
    let styled = false;
    try {
      if (typeof CSSStyleSheet !== 'undefined' && shadow.adoptedStyleSheets) {
        const sheet = new CSSStyleSheet();
        sheet.replaceSync(css);
        shadow.adoptedStyleSheets = [sheet];
        styled = true;
      }
    } catch {}
    if (!styled) {
      const st = document.createElement('style');
      st.textContent = css;
      shadow.appendChild(st);
    }
    return { host, shadow };
  }

  function applyThemeToAllHosts(forceSync) {
    const next = detectHostTheme();
    const changed = next !== currentTheme;
    currentTheme = next;
    if (!changed && !forceSync) return;
    const composerHosts = typeof document.querySelectorAll === 'function'
      ? Array.from(document.querySelectorAll(`[${COMPOSER_ATTR}]`))
      : [];
    const hosts = [
      document.getElementById(HOST_ID),
      document.getElementById(OVERLAY_ID),
      ...composerHosts,
    ].filter(Boolean);
    for (const h of hosts) {
      if (h.getAttribute?.('data-theme') !== next) h.setAttribute?.('data-theme', next);
    }
  }

  function scheduleThemeSync() {
    if (themeRAF) return;
    themeRAF = requestAnimationFrame(() => {
      themeRAF = 0;
      applyThemeToAllHosts(false);
    });
  }

  // ---- Overlay Portal (Tooltip + 4-Tab Popover) ----
  function ensureOverlay() {
    let ov = document.getElementById(OVERLAY_ID);
    if (ov && ov.shadowRoot && ov.dataset.v === '7') return ov;
    if (ov) ov.remove();

    const { host, shadow } = createShadowHost('div', OVERLAY_ID, OVERLAY_CSS);
    host.dataset.v = '7';
    host.setAttribute('translate', 'no');
    host.classList.add('notranslate');
    const wrap = document.createElement('div');
    wrap.innerHTML = `
      <div class="tip" id="tip" role="tooltip">
        <div class="tip-title"><span id="tip-t"></span><span id="tip-tag"></span></div>
        <div class="tip-hero" id="tip-hero"></div>
        <div class="tip-sub" id="tip-sub"></div>
      </div>
      <div class="pop" id="pop" role="dialog" aria-label="AgyMate">
        <div class="pop-head">
          <div class="head-row">
            <div class="head-id">
              <svg class="head-ray" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                <g stroke="currentColor" stroke-width="1.8" stroke-linecap="round">
                  <line x1="12" y1="2.5" x2="12" y2="7.5"/>
                  <line x1="12" y1="16.5" x2="12" y2="21.5"/>
                  <line x1="3.8" y1="7.2" x2="8.1" y2="9.7"/>
                  <line x1="15.9" y1="14.3" x2="20.2" y2="16.8"/>
                  <line x1="20.2" y1="7.2" x2="15.9" y2="9.7"/>
                  <line x1="8.1" y1="14.3" x2="3.8" y2="16.8"/>
                </g>
              </svg>
              <span class="acct-meta" id="pop-acct">未登录</span>
              <span class="pill-tag" id="pop-badge">主窗口</span>
              <span class="state-tag" id="pop-state"><i></i><span id="pop-state-txt">空闲</span></span>
            </div>
            <div class="head-acts">
              <button type="button" class="h-btn icon-only" id="pop-refresh" title="刷新" aria-label="刷新">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.55" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 4v5h-5"/></svg>
              </button>
              <button type="button" class="h-btn" id="pop-sidecar" title="打开侧栏">侧栏</button>
              <a class="h-btn primary" id="pop-console" href="http://127.0.0.1:3778" target="_blank" rel="noopener noreferrer">控制台</a>
            </div>
          </div>
          <div class="tabs" role="tablist">
            <button type="button" class="tab" data-tab="context">上下文</button>
            <button type="button" class="tab" data-tab="turns">轮次</button>
            <button type="button" class="tab" data-tab="quota">配额</button>
            <button type="button" class="tab" data-tab="heatmap">用量</button>
          </div>
        </div>
        <div class="pop-body" id="pop-body"></div>
      </div>
    `;
    shadow.appendChild(wrap);
    document.documentElement.appendChild(host);

    const pop = shadow.getElementById('pop');
    pop.addEventListener('pointerdown', (e) => e.stopPropagation());
    pop.addEventListener('click', (e) => {
      const tabBtn = e.target.closest?.('.tab[data-tab]');
      if (tabBtn) {
        const nextTab = tabBtn.getAttribute('data-tab');
        if (nextTab && nextTab !== activeTab) {
          activeTab = nextTab;
          try { localStorage.setItem(TAB_KEY, activeTab); } catch {}
          renderPopover();
          if (activeTab === 'turns' || activeTab === 'context') {
            maybeFetchConversation(popoverCascadeId);
          }
        }
        return;
      }
      const refBtn = e.target.closest?.('#pop-refresh');
      if (refBtn) {
        maybeFetchConversation(popoverCascadeId, true);
        return;
      }
      const scBtn = e.target.closest?.('#pop-sidecar');
      if (scBtn) {
        popoverOpen = false;
        syncOverlayVisibility();
        openSidecarOrFallback();
      }
    });

    shadow.getElementById('pop-body').addEventListener('mouseover', (e) => {
      const cell = e.target.closest?.('.hm-cell[data-tip]');
      if (cell) {
        const lbl = shadow.getElementById('hm-hover-lbl');
        if (lbl) lbl.textContent = cell.getAttribute('data-tip') || '';
      }
    });
    shadow.getElementById('pop-body').addEventListener('mouseleave', () => {
      const lbl = shadow.getElementById('hm-hover-lbl');
      if (lbl) lbl.textContent = '';
    });

    return host;
  }

  function showTooltip(anchorEl, title, tag, hero, heroCls, sub) {
    if (popoverOpen) return;
    const ov = ensureOverlay();
    const s = ov.shadowRoot;
    const tip = s.getElementById('tip');
    s.getElementById('tip-t').textContent = title || '';
    s.getElementById('tip-tag').textContent = tag || '';
    const heroEl = s.getElementById('tip-hero');
    heroEl.textContent = hero || '';
    heroEl.className = 'tip-hero' + (heroCls ? ' ' + heroCls : '');
    s.getElementById('tip-sub').textContent = sub || '';
    tipTargetEl = anchorEl;

    const r = anchorEl.getBoundingClientRect();
    const vw = window.innerWidth || 1280;
    const vh = window.innerHeight || 800;
    const tipW = Math.max(196, tip.offsetWidth || 240);
    const tipH = tip.offsetHeight || 72;
    const left = Math.max(8, Math.min(vw - tipW - 8, Math.round(r.left + r.width / 2 - tipW / 2)));
    const placeAbove = r.top > vh * 0.55 && r.top - tipH - 10 > 8;
    tip.style.left = left + 'px';
    tip.style.top = (placeAbove ? Math.round(r.top - tipH - 8) : Math.round(r.bottom + 8)) + 'px';
    tip.classList.add('open');
  }

  function hideTooltip(force) {
    if (tipTimer && force) {
      clearTimeout(tipTimer);
      tipTimer = null;
    }
    const ov = document.getElementById(OVERLAY_ID);
    if (!ov || !ov.shadowRoot) return;
    ov.shadowRoot.getElementById('tip')?.classList.remove('open');
    tipTargetEl = null;
  }

  function positionPopoverOverlay() {
    const ov = document.getElementById(OVERLAY_ID);
    if (!ov || !ov.shadowRoot) return;
    const pop = ov.shadowRoot.getElementById('pop');
    const body = ov.shadowRoot.getElementById('pop-body');
    if (!pop || !popoverAnchorEl || !popoverAnchorEl.isConnected) return;

    const vw = Math.max(340, window.innerWidth || 1280);
    const vh = Math.max(280, window.innerHeight || 800);
    let r = popoverAnchorEl.getBoundingClientRect();
    if (r.width === 0 && r.height === 0) {
      const topHost = document.getElementById(HOST_ID);
      if (topHost && topHost.isConnected) {
        r = topHost.getBoundingClientRect();
      }
      if (r.width === 0 && r.height === 0) return;
    }
    const popW = Math.min(412, vw - 16);
    pop.style.width = popW + 'px';

    const spaceBelow = vh - r.bottom - 14;
    const spaceAbove = r.top - 14;
    const openUp = popoverDirection === 'up' || (r.top > vh * 0.55 && spaceAbove >= spaceBelow);
    pop.classList.toggle('up', openUp);

    const maxBodyH = openUp
      ? Math.max(180, Math.min(560, spaceAbove - 92))
      : Math.max(180, Math.min(560, spaceBelow - 92));
    if (body) body.style.maxHeight = maxBodyH + 'px';

    const left = Math.max(8, Math.min(vw - popW - 8, Math.round(r.right - popW)));
    pop.style.left = left + 'px';
    if (openUp) {
      pop.style.bottom = Math.max(8, Math.round(vh - r.top + 8)) + 'px';
      pop.style.top = 'auto';
      pop.style.transformOrigin = 'bottom right';
    } else {
      pop.style.top = Math.max(8, Math.round(r.bottom + 8)) + 'px';
      pop.style.bottom = 'auto';
      pop.style.transformOrigin = 'top right';
    }
  }

  function syncOverlayVisibility() {
    const ov = document.getElementById(OVERLAY_ID);
    if (ov && ov.shadowRoot) {
      const pop = ov.shadowRoot.getElementById('pop');
      if (pop) {
        if (popoverOpen) {
          positionPopoverOverlay();
          pop.classList.add('open');
        } else {
          pop.classList.remove('open');
        }
      }
    }
    const topHost = document.getElementById(HOST_ID);
    topHost?.shadowRoot?.querySelectorAll?.('.unit').forEach((u) => {
      u.setAttribute?.('data-active', popoverOpen && u === popoverAnchorEl ? 'true' : 'false');
    });
    document.querySelectorAll?.(`[${COMPOSER_ATTR}]`).forEach((ch) => {
      const btn = ch.shadowRoot?.getElementById('cap');
      if (btn) btn.setAttribute?.('data-active', popoverOpen && ch === popoverAnchorEl ? 'true' : 'false');
    });
  }

  function openPopover(anchorEl, tabName, direction, cascadeId) {
    hideTooltip(true);
    if (popoverOpen && popoverAnchorEl === anchorEl && (!tabName || activeTab === tabName)) {
      popoverOpen = false;
      syncOverlayVisibility();
      return;
    }
    if (tabName) {
      activeTab = tabName;
      try { localStorage.setItem(TAB_KEY, activeTab); } catch {}
    }
    popoverAnchorEl = anchorEl;
    popoverDirection = direction || 'down';
    popoverCascadeId = cascadeId || getUrlCascadeId() || (latestData?.activeCascadeId || '');
    popoverOpen = true;
    ensureOverlay();
    renderPopover();
    syncOverlayVisibility();
    maybeFetchConversation(popoverCascadeId);
  }

  // ---- Sidecar Activation Helper ----
  function openSidecarOrFallback() {
    const hubURL = latestData?.hubUrl || 'http://127.0.0.1:3778';
    try {
      const root = document.getElementById('root') || document.querySelector('#app, body > div');
      const fk = root ? Object.keys(root).find((k) => k.startsWith('__reactFiber$') || k.startsWith('__reactContainer$')) : null;
      if (fk) {
        const q = [root[fk]];
        const visited = new Set();
        let store = null;
        let featCtx = null;
        while (q.length && visited.size < 4500) {
          const f = q.shift();
          if (!f || visited.has(f)) continue;
          visited.add(f);
          const v = f.memoizedProps?.value;
          if (v && typeof v === 'object') {
            if (v.store?.dispatch && !store) store = v.store;
            if (typeof v.get === 'function' && Array.isArray(v.featureNames) && v.featureNames.length > 0 && !featCtx) featCtx = v;
            if (store && featCtx) break;
          }
          if (f.child) q.push(f.child);
          if (f.sibling) q.push(f.sibling);
        }
        const ext = featCtx?.get?.('extensibility');
        const list = ext?.provider?.getState?.();
        const sc = Array.isArray(list) ? list.find((s) => s?.sidecarId === 'agymate/agymate' || String(s?.sidecarId || '').includes('agymate')) : null;
        if (sc) {
          const existingTab = document.querySelector('[data-tab-id*="agymate"]');
          if (existingTab) {
            existingTab.click();
            return;
          }
          const toggleAux = document.querySelector('[data-testid="toggle-aux-sidebar"]');
          if (toggleAux) {
            toggleAux.click();
            if (sidecarTimer) clearTimeout(sidecarTimer);
            sidecarTimer = setTimeout(() => {
              sidecarTimer = null;
              document.querySelector('[data-tab-id*="agymate"]')?.click();
            }, 180);
            return;
          }
        }
      }
    } catch {}
    window.open(hubURL + '/?mode=sidecar', '_blank', 'noopener,noreferrer');
  }

  // ---- Async Deep Conversation Fetch (/api/conversation) ----
  function maybeFetchConversation(cascadeId, force) {
    if (typeof fetch !== 'function' || !latestData?.hubUrl || !cascadeId || cascadeId === '__draft__') return;
    const cached = convCache.get(cascadeId);
    if (!force && cached && Date.now() - cached.fetchedAt < 3500) return;

    const query = `cascadeId=${encodeURIComponent(cascadeId)}`
      + (latestData.instanceId ? `&instance=${encodeURIComponent(latestData.instanceId)}` : '');

    fetch(`${latestData.hubUrl}/api/conversation?${query}`, { mode: 'cors' })
      .then((r) => (r.ok ? r.json() : null))
      .then((payload) => {
        if (!payload || !payload.ok) return;
        convCache.set(cascadeId, {
          fetchedAt: Date.now(),
          context: payload.context || null,
          detail: payload.detail || null,
        });
        if (popoverOpen) renderPopover();
      })
      .catch(() => {});
  }

  // ---- SVG Renderers (Claude Circular Quota Rings & Editorial Curves) ----
  const RING_R = 6.2;
  const RING_C = (2 * Math.PI * RING_R).toFixed(2);
  const Q_RING_C = 2 * Math.PI * 23; // ~144.513 (identical to Web Console & MCP App)
  const MINI_RING_C = 2 * Math.PI * 6; // ~37.699
  const CHEV_SVG = '<span class="fold-chev" aria-hidden="true"><svg width="11" height="11" viewBox="0 0 10 10"><path d="M2.5 3.75 5 6.25 7.5 3.75" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/></svg></span>';

  function setRingStroke(circleEl, pct, strokeColor) {
    if (!circleEl) return;
    const clamped = Math.max(0, Math.min(100, Number(pct || 0)));
    const offset = Number(RING_C) * (1 - clamped / 100);
    circleEl.setAttribute('stroke-dasharray', RING_C);
    circleEl.setAttribute('stroke-dashoffset', offset.toFixed(2));
    circleEl.style.stroke = strokeColor;
    circleEl.style.strokeOpacity = clamped <= 0.1 ? '0' : '';
  }

  function renderRingWrap(pct, tone, centerText) {
    const p = Math.max(0, Math.min(100, Number(pct || 0)));
    const offset = (Q_RING_C * (1 - p / 100)).toFixed(2);
    const arcCls = [tone, p <= 0.1 ? 'empty' : ''].filter(Boolean).join(' ');
    const pctCls = (tone === 'danger' || tone === 'warn' || tone === 'compacted') ? tone : '';
    const txt = centerText !== undefined ? centerText : `${Math.round(p)}%`;
    return `
      <div class="ring-wrap">
        <svg class="q-ring-svg" viewBox="0 0 56 56" aria-hidden="true">
          <circle class="q-ring-track" cx="28" cy="28" r="23"></circle>
          <circle class="q-ring-arc ${arcCls}" cx="28" cy="28" r="23" stroke-dasharray="${Q_RING_C.toFixed(2)}" stroke-dashoffset="${offset}"></circle>
        </svg>
        <span class="ring-pct ${pctCls}">${esc(txt)}</span>
      </div>`;
  }

  function renderRingItem({ pct, label, sub = '', subCls = '', tone = '', tip = '', disabled = false }) {
    return `
      <div class="ring-item${disabled ? ' is-disabled' : ''}"${tip ? ` title="${esc(tip)}"` : ''}>
        ${renderRingWrap(pct, disabled ? 'muted' : tone)}
        <div class="ring-meta">
          <span class="ring-lbl">${esc(label)}</span>
          ${sub ? `<span class="ring-sub${subCls ? ' ' + subCls : ''}">${esc(sub)}</span>` : ''}
        </div>
      </div>`;
  }

  function renderMiniRingSVG(pct, tone) {
    const p = Math.max(0, Math.min(100, Number(pct || 0)));
    const offset = (MINI_RING_C * (1 - p / 100)).toFixed(2);
    const arcCls = [tone, p <= 0.1 ? 'empty' : ''].filter(Boolean).join(' ');
    return `
      <svg class="mini-ring" viewBox="0 0 16 16" aria-hidden="true">
        <circle class="q-ring-track" cx="8" cy="8" r="6"></circle>
        <circle class="q-ring-arc ${arcCls}" cx="8" cy="8" r="6" stroke-dasharray="${MINI_RING_C.toFixed(2)}" stroke-dashoffset="${offset}"></circle>
      </svg>`;
  }

  function buildGrowthCurveSVG(turns, limitTok) {
    if (!Array.isArray(turns) || turns.length < 2) return '';
    const W = 380;
    const H = 76;
    const padL = 4;
    const padR = 4;
    const padT = 8;
    const padB = 14;
    const innerW = W - padL - padR;
    const innerH = H - padT - padB;
    const maxY = Math.max(limitTok > 0 ? limitTok * 0.25 : 0, ...turns.map((t) => Number(t.promptTokens || 0)), 1000);

    const pts = turns.map((t, idx) => {
      const x = padL + (idx / Math.max(1, turns.length - 1)) * innerW;
      const y = padT + innerH - (Math.min(maxY, Number(t.promptTokens || 0)) / maxY) * innerH;
      return { x, y, t };
    });
    const poly = pts.map((p) => `${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ');
    const area = `${padL},${padT + innerH} ${poly} ${pts[pts.length - 1].x.toFixed(1)},${padT + innerH}`;
    const compactMarkers = pts
      .filter((p) => p.t.compacted)
      .map((p) => `<line x1="${p.x.toFixed(1)}" y1="${padT}" x2="${p.x.toFixed(1)}" y2="${padT + innerH}" stroke="var(--agy-compacted)" stroke-width="1" stroke-dasharray="3 2"></line>`)
      .join('');
    const dots = pts
      .map((p, idx) => {
        const isLast = idx === pts.length - 1;
        const isBust = p.t.cacheBust && p.t.cacheBustReason !== 'compaction';
        const fill = isBust ? 'var(--agy-err)' : p.t.compacted ? 'var(--agy-compacted)' : 'var(--agy-clay)';
        const r = (isBust || p.t.spike) ? 3.0 : (isLast ? 2.8 : 1.9);
        const flag = isBust ? ' · 缓存断崖' : (p.t.spike ? ' · 膨胀拐点' : '');
        return `<circle cx="${p.x.toFixed(1)}" cy="${p.y.toFixed(1)}" r="${r}" fill="${fill}"><title>第 ${p.t.turn} 轮 · ${fmtTok(p.t.promptTokens)}${p.t.tps ? ` · ${p.t.tps} t/s` : ''}${flag}</title></circle>`;
      })
      .join('');

    return `
      <svg class="curve-svg" viewBox="0 0 ${W} ${H}">
        <defs>
          <linearGradient id="agyCurveGrad" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stop-color="var(--agy-clay)" stop-opacity="0.16"></stop>
            <stop offset="100%" stop-color="var(--agy-clay)" stop-opacity="0.01"></stop>
          </linearGradient>
        </defs>
        <line x1="${padL}" y1="${(padT + innerH * 0.5).toFixed(1)}" x2="${W - padR}" y2="${(padT + innerH * 0.5).toFixed(1)}" stroke="var(--agy-divider)" stroke-width="1" stroke-dasharray="2 3"></line>
        ${compactMarkers}
        <polygon points="${area}" fill="url(#agyCurveGrad)"></polygon>
        <polyline fill="none" stroke="var(--agy-clay)" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" points="${poly}"></polyline>
        ${dots}
        <text x="${padL}" y="${H - 2}" font-size="9.5" fill="var(--agy-dim)">#${turns[0].turn}</text>
        <text x="${W - padR}" y="${H - 2}" font-size="9.5" text-anchor="end" fill="var(--agy-dim)">#${turns[turns.length - 1].turn}</text>
      </svg>
    `;
  }

  // ---- Breakdown Segment Aggregation for 100-dot Grid ----
  function classifyGroup(g) {
    const key = String(g.key || '').toLowerCase();
    const name = String(g.name || '').toLowerCase();
    if (key === 'mcp' || key === 'skills' || key === 'rules' || key === 'subagents' || key === 'workflows' || key === 'plugins' ||
        /mcp|技能|规则|子代理|插件|workflow/i.test(name)) {
      return 'custom';
    }
    if (key === 'user' || /用户输入|user/i.test(name)) return 'user';
    if (key === 'agent' || key === 'thinking' || /模型回复|思考/i.test(name)) return 'agent';
    if (key === 'tool_output' || /工具结果|工具输出/i.test(name)) return 'tool';
    if (key === 'chat' || /对话/i.test(name)) return 'user';
    return 'system';
  }

  function renderContextTab(data, activeCtx, liveResp) {
    const used = Number(liveResp?.context?.estimatedTokensUsed ?? activeCtx?.used ?? data.contextUsed ?? 0);
    const maxTok = Number(liveResp?.context?.maxContextTokens ?? activeCtx?.max ?? data.contextMax ?? 0);
    const pct = maxTok > 0 ? Math.min(100, (used / maxTok) * 100) : Number(activeCtx?.pct ?? data.contextPct ?? 0);
    const title = liveResp?.context?.title || liveResp?.detail?.title || activeCtx?.title || data.activeTitle || '当前会话';
    const model = liveResp?.context?.model || liveResp?.detail?.modelName || activeCtx?.model || data.activeModel || '';
    const cpIdx = Number(liveResp?.context?.checkpointIndex ?? activeCtx?.checkpointIndex ?? data.checkpointIndex ?? -1);
    const compacted = Boolean((liveResp?.detail?.compactedCount || 0) > 0 || cpIdx >= 0 || activeCtx?.compacted || data.compacted);
    const rawGroups = liveResp?.context?.tokenBreakdown || activeCtx?.breakdown || data.breakdown || [];
    const freeTok = Math.max(0, maxTok - used);
    const tier = contextColorTier(pct, data.contextWarnPct, compacted);

    if (maxTok <= 0 && used <= 0) {
      return `<div class="empty-msg">暂无进行中会话</div>`;
    }

    // Aggregate into 5 colored buckets for 100-dot matrix & stacked bar
    const segs = { system: 0, custom: 0, user: 0, agent: 0, tool: 0 };
    for (const g of rawGroups) {
      const cat = classifyGroup(g);
      segs[cat] += Number(g.numTokens ?? g.tokens ?? 0);
    }
    const segMeta = [
      { id: 'system', lbl: '系统与工具', color: 'var(--agy-seg-sys)', tok: segs.system },
      { id: 'custom', lbl: '规则与技能', color: 'var(--agy-seg-custom)', tok: segs.custom },
      { id: 'user', lbl: '用户输入', color: 'var(--agy-seg-user)', tok: segs.user },
      { id: 'agent', lbl: '模型与思考', color: 'var(--agy-seg-agent)', tok: segs.agent },
      { id: 'tool', lbl: '工具输出', color: 'var(--agy-seg-tool)', tok: segs.tool },
    ];

    const denom = Math.max(maxTok, used, 1);
    let counts = segMeta.map((s) => (s.tok > 0 ? Math.max(1, Math.floor((s.tok / denom) * 100)) : 0));
    const sumDots = counts.reduce((a, b) => a + b, 0);
    if (sumDots > 100) {
      counts = counts.map((c) => Math.floor((c * 100) / sumDots));
    }
    const freeDots = Math.max(0, 100 - counts.reduce((a, b) => a + b, 0));

    let dotsHTML = '';
    counts.forEach((n, i) => {
      for (let k = 0; k < n; k++) {
        dotsHTML += `<span class="dot-cell filled" style="background:${segMeta[i].color}" title="${esc(segMeta[i].lbl)}: ${fmtTok(segMeta[i].tok)}"></span>`;
      }
    });
    for (let k = 0; k < freeDots; k++) {
      dotsHTML += `<span class="dot-cell" title="剩余空间: ${fmtTok(freeTok)}"></span>`;
    }

    const barHTML = segMeta.map((s) => {
      const w = maxTok > 0 ? Math.max(0, (s.tok / maxTok) * 100) : 0;
      return w > 0 ? `<span style="width:${w.toFixed(2)}%;background:${s.color}"></span>` : '';
    }).join('');

    const groupsHTML = rawGroups.map((g) => {
      const tok = Number(g.numTokens ?? g.tokens ?? 0);
      const gPct = maxTok > 0 ? ((tok / maxTok) * 100).toFixed(1) : '0.0';
      const cat = classifyGroup(g);
      const col = segMeta.find((s) => s.id === cat)?.color || 'var(--agy-seg-sys)';
      const isRound = cat === 'user' || cat === 'agent';
      const children = Array.isArray(g.children) ? g.children : [];
      const childTip = children.slice(0, 6).map((ch) => `${ch.name}: ${fmtTok(ch.numTokens ?? ch.tokens)}`).join(' · ');
      return `
        <div class="bd-row"${childTip ? ` title="${esc(childTip)}"` : ''}>
          <span class="bd-swatch ${isRound ? 'rnd' : ''}" style="background:${col}"></span>
          <span class="bd-name" title="${esc(g.name)}">${esc(g.name)}</span>
          <span class="bd-tok">${fmtTok(tok)}</span>
          <span class="bd-pct">${gPct}%</span>
        </div>
      `;
    }).join('');

    const freePctStr = maxTok > 0 ? ((freeTok / maxTok) * 100).toFixed(0) : '0';
    const freePctDec = maxTok > 0 ? ((freeTok / maxTok) * 100).toFixed(1) : '0.0';
    const forensics = liveResp?.detail?.forensics || null;
    const compactHint = data.compactHint || (pct >= (data.contextWarnPct || 80) ? '建议压缩上下文' : '');
    const bustCnt = Number(forensics?.cacheBustCount ?? data.cacheBustCount ?? 0);
    const spikeCnt = Number(forensics?.spikeCount ?? data.spikeCount ?? 0);
    const forensicsFoot = [
      spikeCnt > 0 ? `膨胀 ${spikeCnt}` : '',
      bustCnt > 0 ? `断崖 ${bustCnt}` : '',
      data.wastedLabel ? `浪费 ${data.wastedLabel}` : '',
    ].filter(Boolean).join(' · ');
    const showWarnFoot = Boolean(compactHint || forensicsFoot);
    const tagTxt = compacted ? (cpIdx >= 0 ? `已压缩 #${cpIdx + 1}` : '已压缩') : model;
    const badgeCls = compacted ? 'compacted' : tier.cls === 'danger' ? 'danger' : tier.cls === 'warn' ? 'warn' : 'info';

    return `
      <div class="card">
        <div class="card-h">
          <span class="c-title" title="${esc(title)}">${esc(title)}</span>
          ${tagTxt ? `<span class="badge-mini ${badgeCls}">${esc(tagTxt)}</span>` : ''}
        </div>
        <div class="ctx-hero">
          ${renderRingWrap(pct, tier.tone)}
          <div class="ctx-hero-info">
            <div class="big-stat">
              <span class="big-num">${fmtTok(used)}</span>
              <span class="big-of">/ ${fmtTok(maxTok)}</span>
            </div>
            <div class="seg-bar">${barHTML}</div>
          </div>
        </div>
        ${showWarnFoot ? `<div class="card-foot"><span>${esc(forensicsFoot || model || '')}</span><span class="${bustCnt >= 2 || pct >= 90 ? 'danger' : 'warn'}">${esc(compactHint || '上下文关注')}</span></div>` : ''}
      </div>

      <div class="sec">
        <div class="sec-h">
          <span class="c-kicker">分布</span>
          <span class="c-count">剩余 ${freePctStr}%</span>
        </div>
        <div class="dot-grid">${dotsHTML}</div>
      </div>

      <div class="sec">
        <div class="sec-h"><span class="c-kicker">构成</span></div>
        <div class="bd-list">
          ${groupsHTML}
          <div class="bd-row">
            <span class="bd-swatch free"></span>
            <span class="bd-name" style="color:var(--agy-muted)">剩余空间</span>
            <span class="bd-tok" style="color:var(--agy-muted)">${fmtTok(freeTok)}</span>
            <span class="bd-pct">${freePctDec}%</span>
          </div>
        </div>
      </div>
    `;
  }

  function renderTurnsTab(data, activeCtx, liveResp) {
    const det = liveResp?.detail;
    const turns = (det && Array.isArray(det.turns) && det.turns.length > 0)
      ? det.turns
      : (Array.isArray(data.recentTurns) ? data.recentTurns : []);
    const lastTPS = Number(det?.lastTps || activeCtx?.lastTps || data.lastTps || 0);
    const lastTTFT = Number(det?.lastTtftMs || activeCtx?.lastTtftMs || data.lastTtftMs || 0);
    const prefill = Number(det?.lastPrefillTps || activeCtx?.lastPrefillTps || data.lastPrefillTps || 0);
    const cachePct = Number(det?.cacheHitPct ?? activeCtx?.cacheHitRate ?? data.cacheHitRate ?? 0);
    const maxTok = Number(liveResp?.context?.maxContextTokens ?? activeCtx?.max ?? data.contextMax ?? 0);

    const kpis = `
      <div class="kpi-strip">
        <div class="kpi-cell"><span class="k">速度</span><span class="v">${lastTPS > 0 ? lastTPS.toFixed(1) + ' t/s' : '--'}</span></div>
        <div class="kpi-cell"><span class="k">首字</span><span class="v">${fmtMs(lastTTFT)}</span></div>
        <div class="kpi-cell"><span class="k">读取</span><span class="v">${prefill > 0 ? fmtTok(prefill) + '/s' : '--'}</span></div>
        <div class="kpi-cell"><span class="k">缓存</span><span class="v">${Math.round(cachePct)}%</span></div>
      </div>
    `;

    if (turns.length === 0) {
      return kpis + `<div class="empty-msg">暂无轮次记录</div>`;
    }

    const peakTok = Math.max(...turns.map((x) => Number(x.promptTokens || 0)));
    const curve = buildGrowthCurveSVG(turns, maxTok);
    const listTurns = turns.slice().reverse().slice(0, 14);
    const accordions = listTurns.map((t) => {
      const deltaStr = t.contextDelta > 0 ? `+${fmtTok(t.contextDelta)}` : (t.contextDelta < 0 ? fmtTok(t.contextDelta) : '0');
      const tools = Array.isArray(t.tools) ? t.tools : [];
      const toolBrief = tools[0] ? `${tools[0].name}${tools[0].summary ? ' · ' + tools[0].summary : ''}` : '';
      const snip = t.userSnippet || toolBrief || t.agentSnippet || t.modelName || t.model || `第 ${t.turn} 轮`;
      return `
        <details class="turn-item" data-turn="${t.turn}">
          <summary class="turn-sum">
            <span class="turn-idx">#${t.turn}</span>
            <span class="turn-snip" title="${esc(snip)}">${esc(snip)}</span>
            <span class="turn-delta">${esc(deltaStr)}</span>
            <span class="turn-tps">${t.tps > 0 ? t.tps.toFixed(1) + ' t/s' : '--'}</span>
            <span class="turn-delta">${fmtMs(t.ttftMs)}</span>
          </summary>
          <div class="turn-detail">
            <div class="td-grid">
              <div class="td-kv"><span class="k">输入 / 缓存</span><span class="v">${fmtTok(t.inputTokens ?? 0)} + ${fmtTok(t.cacheTokens ?? 0)}</span></div>
              <div class="td-kv"><span class="k">思考 / 回复</span><span class="v">${fmtTok(t.thinkingTokens || 0)} / ${fmtTok(t.responseTokens || t.outputTokens || 0)}</span></div>
              <div class="td-kv"><span class="k">首字 / 生成</span><span class="v">${fmtMs(t.ttftMs)} / ${fmtMs(t.streamMs)}</span></div>
              <div class="td-kv"><span class="k">读取 / 命中</span><span class="v">${t.prefillTps > 0 ? fmtTok(t.prefillTps) + '/s' : '--'} · ${Math.round(t.cacheHitPct || 0)}%</span></div>
            </div>
            ${tools.length > 0 ? tools.slice(0, 5).map((tl) => `
              <div class="tool-row">
                <span class="mono" style="color:var(--agy-fg-strong)">${esc(tl.name)}</span>
                <span style="flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;color:var(--agy-muted)">${esc(tl.summary || '')}</span>
                <span class="mono">${tl.tokens > 0 ? fmtTok(tl.tokens) : ''}</span>
              </div>
            `).join('') : ''}
          </div>
        </details>
      `;
    }).join('');

    return `
      ${kpis}
      ${curve ? `
        <div class="sec">
          <div class="sec-h">
            <span class="c-kicker">增长趋势</span>
            <span class="c-count">峰值 ${fmtTok(peakTok)}</span>
          </div>
          ${curve}
        </div>
      ` : ''}
      <div class="sec">
        <div class="sec-h">
          <span class="c-kicker">最近轮次</span>
          <span class="c-count">${turns.length}</span>
        </div>
        <div class="turn-list">${accordions}</div>
      </div>
    `;
  }

  function renderQuotaTab(data) {
    const rawBuckets = Array.isArray(data.buckets) ? data.buckets : [];
    const models = Array.isArray(data.models) ? data.models : [];
    const accts = Array.isArray(data.accounts) ? data.accounts : [];

    let out = '';

    const activeBuckets = rawBuckets
      .filter((b) => !b.disabled)
      .slice()
      .sort((a, b) => {
        const ga = String(a.group || '');
        const gb = String(b.group || '');
        if (ga !== gb) return 0;
        return bucketWinRank(a) - bucketWinRank(b);
      });
    const displayBuckets = activeBuckets.length > 0 ? activeBuckets : rawBuckets;

    if (displayBuckets.length > 0) {
      const ringsHTML = displayBuckets.slice(0, 4).map((b) => {
        const pct = Math.max(0, Math.min(100, Number(b.pct || 0)));
        const exhaustSoon = Boolean(!b.disabled && b.exhaustsBeforeReset && b.hoursUntilEmpty > 0 && (pct <= 50 || b.hoursUntilEmpty <= 6));
        const tier = quotaColorTier(pct, exhaustSoon);
        const resetShort = fmtResetShort(b.resetLeft);
        const resetLong = zhResetLeft(b.resetLeft);
        const sub = b.disabled
          ? '受限'
          : exhaustSoon
            ? `约 ${b.hoursUntilEmpty < 10 ? b.hoursUntilEmpty.toFixed(1) : Math.round(b.hoursUntilEmpty)}h`
            : (resetShort || (data.cachedQuota ? '缓存' : ''));
        const subCls = b.disabled ? '' : (exhaustSoon ? 'warn' : (pct <= 0.1 ? 'danger' : ''));
        const tipParts = [
          b.name || shortBucketLabel(b),
          pct <= 0.1 ? '已用完' : `${pct >= 99.95 ? '100' : pct.toFixed(1).replace(/\.0$/, '')}%`,
        ];
        if (resetLong) tipParts.push(resetLong);
        else if (data.cachedQuota) tipParts.push('离线快照');
        if (exhaustSoon) tipParts.push(`按当前速率预计 ${b.hoursUntilEmpty.toFixed(1)} 小时用完`);
        return renderRingItem({
          pct,
          label: shortBucketLabel(b),
          sub,
          subCls,
          tone: tier.tone,
          tip: tipParts.join(' · '),
          disabled: Boolean(b.disabled),
        });
      }).join('');

      const planShort = shortPlan(data.planName);
      const hasCardHead = Boolean(planShort || data.cachedQuota);
      out += `
        <div class="card">
          ${hasCardHead ? `
            <div class="card-h">
              <span class="c-kicker">当前配额</span>
              <div class="card-head-right">
                ${planShort ? `<span class="plan-tag" title="${esc(data.planName || '')}">${esc(planShort)}</span>` : ''}
                ${data.cachedQuota ? '<span class="badge-mini">离线快照</span>' : ''}
              </div>
            </div>
          ` : ''}
          <div class="ring-row">${ringsHTML}</div>
        </div>
      `;
    } else {
      out += `<div class="empty-msg">暂无配额数据</div>`;
    }

    const otherAccts = accts.filter((a) => !a.active);
    if (otherAccts.length > 0) {
      out += `
        <div class="sec">
          <div class="sec-h">
            <span class="c-kicker">其他账号</span>
            <span class="c-count">${otherAccts.length}</span>
          </div>
          <div class="acct-grid">
            ${otherAccts.map((a) => {
              const name = shortAcctName(a.email);
              const hasPct = a.tightestPct >= 0;
              const pct = hasPct ? Math.max(0, Math.min(100, Number(a.tightestPct))) : 0;
              const tier = hasPct ? quotaColorTier(pct, false) : { tone: '' };
              const pctCls = tier.tone === 'danger' || tier.tone === 'warn' ? tier.tone : '';
              const pStr = hasPct ? `${Math.round(pct)}%` : '--';
              return `
                <div class="acct-row" title="${esc([a.email, shortPlan(a.planName), hasPct ? `最低 ${pStr}` : ''].filter(Boolean).join(' · '))}">
                  ${renderMiniRingSVG(hasPct ? pct : 0, tier.tone)}
                  <span class="acct-name">${esc(name)}</span>
                  <span class="acct-pct${pctCls ? ' ' + pctCls : ''}">${pStr}</span>
                </div>`;
            }).join('')}
          </div>
        </div>
      `;
    }

    if (models.length > 0) {
      out += `
        <details class="turn-item standalone">
          <summary class="turn-sum">
            <span class="c-kicker">模型明细</span>
            <span class="c-count">${models.length}</span>
            ${CHEV_SVG}
          </summary>
          <div class="turn-detail">
            ${models.map((m) => {
              const pct = Math.max(0, Math.min(100, Number(m.pct || 0)));
              const tier = quotaColorTier(pct, false);
              const tCls = tier.tone === 'danger' || tier.tone === 'warn' ? tier.tone : '';
              return `
                <div class="mq-row" title="${esc(m.label)}${m.resetLeft ? ` · ${esc(zhResetLeft(m.resetLeft))}` : ''}">
                  <span class="mq-name">${esc(m.label)}</span>
                  <span class="mq-bar"><i class="${tCls}" style="width:${pct}%"></i></span>
                  <span class="mq-pct${tCls ? ' ' + tCls : ''}">${Math.round(pct)}%</span>
                  <span class="mq-reset">${esc(fmtResetShort(m.resetLeft) || '—')}</span>
                </div>`;
            }).join('')}
          </div>
        </details>
      `;
    }

    if (data.colabLabel) {
      out += `
        <div class="banner-row${data.colabBurning ? ' burning' : ''}">
          <span class="c-kicker" style="${data.colabBurning ? 'color:var(--agy-warn)' : ''}">Colab</span>
          <span class="banner-val">${esc(data.colabLabel)}</span>
        </div>
      `;
    }
    return out;
  }

  function renderHeatmapTab(data) {
    const costLbl = String(data.todayCostLabel || '$0.00');
    const savedLbl = String(data.cacheSavedLabel || '$0.00');
    const hm = Array.isArray(data.heatmap) ? data.heatmap : [];

    let colsHTML = '';
    for (let c = 0; c < hm.length; c += 7) {
      const slice = hm.slice(c, c + 7);
      const cells = slice.map((d) => {
        const tip = `${d.date} · ${d.calls} 次 · ${fmtTok(d.tokens)} · ${(data.currencySymbol || '$')}${Number(d.usd || 0).toFixed(2)}`;
        return `<span class="hm-cell" data-l="${d.level || 0}" data-tip="${esc(tip)}" title="${esc(tip)}"></span>`;
      }).join('');
      colsHTML += `<div class="hm-col">${cells}</div>`;
    }

    return `
      <div class="kpi-strip">
        <div class="kpi-cell"><span class="k">今日消费</span><span class="v">${esc(costLbl)}</span></div>
        <div class="kpi-cell"><span class="k">Token</span><span class="v">${fmtTok(data.todayTokens)}</span></div>
        <div class="kpi-cell"><span class="k">缓存命中</span><span class="v">${Math.round(Number(data.cacheHitRate || 0))}%</span></div>
        <div class="kpi-cell"><span class="k">缓存节省</span><span class="v">${esc(savedLbl)}</span></div>
      </div>
      <div class="sec">
        <div class="sec-h">
          <span class="c-kicker">12 周活跃</span>
          <span id="hm-hover-lbl" class="c-count"></span>
        </div>
        ${colsHTML ? `
          <div class="hm-wrap">${colsHTML}</div>
          <div class="hm-legend">
            <span>少</span>
            <i style="background:var(--agy-heat-0)"></i>
            <i style="background:var(--agy-heat-1)"></i>
            <i style="background:var(--agy-heat-2)"></i>
            <i style="background:var(--agy-heat-3)"></i>
            <i style="background:var(--agy-heat-4)"></i>
            <span>多</span>
          </div>
        ` : `<div class="empty-msg">暂无活跃记录</div>`}
      </div>
    `;
  }

  function renderPopover() {
    if (!latestData) return;
    const ov = ensureOverlay();
    const s = ov.shadowRoot;
    const data = latestData;

    s.getElementById('pop-badge').textContent = zhBadge(data.badge);
    const stTag = s.getElementById('pop-state');
    stTag.className = 'state-tag ' + zhStateClass(data.state);
    s.getElementById('pop-state-txt').textContent = zhStateText(data.state, data.stateLabel);
    const plan = shortPlan(data.planName);
    const acctEl = s.getElementById('pop-acct');
    acctEl.textContent = shortAcctName(data.account);
    acctEl.title = [data.account || '未登录', plan].filter(Boolean).join(' · ');
    const baseHub = String(data.hubUrl || 'http://127.0.0.1:3778').replace(/#.*$/, '');
    const deepHash = activeTab === 'heatmap' ? '#telemetry' : (activeTab === 'context' || activeTab === 'turns') ? '#sessions' : '#overview';
    s.getElementById('pop-console').href = baseHub + deepHash;

    s.querySelectorAll('.tab[data-tab]').forEach((btn) => {
      btn.classList.toggle('on', btn.getAttribute('data-tab') === activeTab);
    });

    const cid = popoverCascadeId || data.activeCascadeId || '';
    const activeCtx = (cid && data.cascadeContexts?.[cid]) || null;
    const liveResp = cid ? convCache.get(cid) : null;

    let bodyHTML = '';
    if (activeTab === 'context') bodyHTML = renderContextTab(data, activeCtx, liveResp);
    else if (activeTab === 'turns') bodyHTML = renderTurnsTab(data, activeCtx, liveResp);
    else if (activeTab === 'quota') bodyHTML = renderQuotaTab(data);
    else bodyHTML = renderHeatmapTab(data);

    const bodyEl = s.getElementById('pop-body');
    const key = activeTab + '|' + cid + '|' + bodyHTML;
    if (key !== lastPopBodyKey) {
      const openTurns = new Set();
      bodyEl.querySelectorAll('details[data-turn][open]').forEach((d) => openTurns.add(d.getAttribute('data-turn')));
      lastPopBodyKey = key;
      bodyEl.innerHTML = bodyHTML;
      if (openTurns.size > 0) {
        bodyEl.querySelectorAll('details[data-turn]').forEach((d) => {
          if (openTurns.has(d.getAttribute('data-turn'))) d.open = true;
        });
      }
    }
    if (popoverOpen) {
      const ov = document.getElementById(OVERLAY_ID);
      if (ov && ov.shadowRoot) localizeShadowTree(ov.shadowRoot, resolveHudLang(latestData));
      positionPopoverOverlay();
    }
  }

  // ---- Top Header Native Dock (antigravity-context-viewer style) ----
  function findTitlebarAndToolbar() {
    if (typeof document.querySelector !== 'function') return null;
    const titlebar = document.querySelector('[class*="@container/titlebar"]');
    if (!titlebar) return null;
    const toolbar = titlebar.querySelector?.('[data-testid="pane-titlebar-toolbar"]')
      || titlebar.querySelector?.(':scope > div.shrink-0')
      || titlebar.lastElementChild;
    if (!toolbar || toolbar === titlebar.firstElementChild) return { titlebar, container: titlebar };
    return { titlebar, container: toolbar };
  }

  function ensureTopbarHost(posName) {
    let host = document.getElementById(HOST_ID);
    if (!host || !host.shadowRoot || host.dataset.agymateHudV !== '7') {
      if (host) host.remove();
      const created = createShadowHost('div', HOST_ID, TOPBAR_CSS);
      host = created.host;
      host.dataset.agymateHudV = '7';
      host.setAttribute('translate', 'no');
      host.classList.add('notranslate');

      const tb = document.createElement('div');
      tb.className = 'tb';
      tb.innerHTML = `
        <button type="button" class="unit" id="u-inst" title="账号与状态">
          <span class="dot" id="tb-dot"></span>
          <span class="inst-lbl" id="tb-badge">主窗口</span>
        </button>
        <span class="div" id="d-1"></span>
        <button type="button" class="unit" id="u-quota" title="配额">
          <svg class="ring-svg" viewBox="0 0 18 18" aria-hidden="true">
            <circle class="ring-track" cx="9" cy="9" r="${RING_R}" fill="none" stroke-width="2"></circle>
            <circle class="ring-fill" id="tb-q-ring" cx="9" cy="9" r="${RING_R}" fill="none" stroke-width="2" stroke-linecap="round" transform="rotate(-90 9 9)"></circle>
          </svg>
          <span class="lbl" id="tb-q-lbl">5小时</span>
          <span class="val" id="tb-q-val">--</span>
          <span class="alert-pill" id="tb-q-alert"></span>
        </button>
        <button type="button" class="unit" id="u-ctx" title="上下文">
          <svg class="ring-svg" viewBox="0 0 18 18" aria-hidden="true">
            <circle class="ring-track" cx="9" cy="9" r="${RING_R}" fill="none" stroke-width="2"></circle>
            <circle class="ring-fill" id="tb-c-ring" cx="9" cy="9" r="${RING_R}" fill="none" stroke-width="2" stroke-linecap="round" transform="rotate(-90 9 9)"></circle>
          </svg>
          <span class="lbl">上下文</span>
          <span class="val" id="tb-c-val">--</span>
        </button>
        <span class="div" id="d-2"></span>
        <button type="button" class="unit" id="u-speed" title="生成速度">
          <span class="bolt" aria-hidden="true">
            <svg width="12" height="12" viewBox="0 0 24 24" fill="currentColor"><path d="M13 2 4 14h7l-1 8 10-12h-7l0-8z"/></svg>
          </span>
          <span class="val" id="tb-tps">-- tok/s</span>
        </button>
        <button type="button" class="unit" id="u-cost" title="今日消费">
          <span class="val" id="tb-cost">$0.00</span>
        </button>
        <button type="button" class="unit icon-btn" id="u-console" title="打开控制台">
          <svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
            <path d="M6.5 3.5H3.5v9h9V9.5"></path>
            <path d="M9.5 2.5h4v4"></path>
            <path d="M7.5 8.5l6-6"></path>
          </svg>
        </button>
      `;
      created.shadow.appendChild(tb);

      const bindUnit = (id, tab, tipBuilder) => {
        const el = created.shadow.getElementById(id);
        el.addEventListener('click', (e) => {
          e.stopPropagation();
          if (id === 'u-console') {
            window.open(latestData?.hubUrl || 'http://127.0.0.1:3778', '_blank', 'noopener,noreferrer');
            return;
          }
          openPopover(el, tab, 'down', getUrlCascadeId());
        });
        el.addEventListener('mouseenter', () => {
          if (popoverOpen || !latestData) return;
          if (tipTimer) clearTimeout(tipTimer);
          const info = tipBuilder();
          if (info) showTooltip(el, info.title, info.tag, info.hero, info.cls, info.sub);
        });
        el.addEventListener('mouseleave', () => {
          if (tipTimer) clearTimeout(tipTimer);
          tipTimer = setTimeout(() => hideTooltip(false), 90);
        });
      };

      bindUnit('u-inst', 'quota', () => ({
        title: `${zhBadge(latestData.badge)} · ${shortAcctName(latestData.account)}`,
        tag: shortPlan(latestData.planName) || zhStateText(latestData.state, latestData.stateLabel),
        hero: zhStateText(latestData.state, latestData.stateLabel),
        cls: '',
        sub: latestData.colabLabel ? `Colab · ${latestData.colabLabel}` : '',
      }));
      bindUnit('u-quota', 'quota', () => {
        const q = pickCapsuleQuota(latestData);
        const active = (latestData.buckets || []).filter((b) => !b.disabled);
        const lines = (active.length ? active : (latestData.buckets || [])).slice(0, 3)
          .map((b) => `${shortBucketLabel(b)} ${Math.round(b.pct)}%`).join(' · ');
        return {
          title: '配额',
          tag: latestData.cachedQuota ? '离线快照' : '',
          hero: q ? `${q.label} 剩余 ${Math.round(q.pct)}%` : '暂无配额数据',
          cls: q && q.pct <= 15 ? 'danger' : (q && (q.pct <= 35 || q.exhausting) ? 'warn' : ''),
          sub: lines || '',
        };
      });
      bindUnit('u-ctx', 'context', () => {
        const cid = getUrlCascadeId() || latestData.activeCascadeId;
        const c = (cid && latestData.cascadeContexts?.[cid]) || null;
        const used = c ? c.used : latestData.contextUsed;
        const max = c ? c.max : latestData.contextMax;
        const pct = c ? c.pct : latestData.contextPct;
        const model = c?.model || latestData.activeModel || '';
        const compacted = Boolean(c?.compacted ?? latestData.compacted);
        const tier = contextColorTier(pct, latestData.contextWarnPct, compacted);
        return {
          title: model ? `上下文 · ${model}` : '上下文',
          tag: compacted ? '已压缩' : '',
          hero: max > 0 ? `${Math.round(pct)}% · ${fmtTok(used)} / ${fmtTok(max)}` : '暂无进行中会话',
          cls: tier.cls === 'orange' ? 'warn' : tier.cls,
          sub: max > 0 ? `缓存命中 ${Math.round(c?.cacheHitRate ?? latestData.cacheHitRate ?? 0)}%` : '',
        };
      });
      bindUnit('u-speed', 'turns', () => {
        const cid = getUrlCascadeId() || latestData.activeCascadeId;
        const c = (cid && latestData.cascadeContexts?.[cid]) || null;
        const tps = Number(c?.lastTps || latestData.lastTps || 0);
        const ttft = Number(c?.lastTtftMs || latestData.lastTtftMs || 0);
        const pref = Number(c?.lastPrefillTps || latestData.lastPrefillTps || 0);
        return {
          title: '生成速度',
          tag: latestData.activeModel || '',
          hero: tps > 0 ? `${tps.toFixed(1)} t/s · 首字 ${fmtMs(ttft)}` : '暂无记录',
          cls: '',
          sub: pref > 0 ? `读取 ${fmtTok(pref)}/s` : '',
        };
      });
      bindUnit('u-cost', 'heatmap', () => ({
        title: '今日消费',
        tag: fmtTok(latestData.todayTokens),
        hero: `${latestData.todayCostLabel || '$0.00'}${latestData.cacheSavedLabel ? ` · 省 ${latestData.cacheSavedLabel}` : ''}`,
        cls: '',
        sub: `缓存命中 ${Math.round(latestData.cacheHitRate || 0)}%`,
      }));
      bindUnit('u-console', '', () => ({
        title: 'AgyMate',
        tag: latestData.hubUrl || '127.0.0.1:3778',
        hero: '打开控制台',
        cls: '',
        sub: '',
      }));
    }

    dockTopbarHost(host, posName);
    return host;
  }

  function dockTopbarHost(host, posName) {
    const loc = findTitlebarAndToolbar();
    if (loc && loc.container) {
      try {
        if (host.parentElement !== loc.container) {
          if (loc.container !== loc.titlebar && loc.container.firstChild) {
            loc.container.insertBefore(host, loc.container.firstChild);
          } else {
            loc.container.appendChild(host);
          }
        }
        host.setAttribute('data-dock', 'flow');
        host.style.left = '';
        host.style.top = '';
        host.style.right = '';
        host.style.bottom = '';
        updateTopbarResponsiveLayout(host, loc.titlebar, loc.container);
        if (resizeObserver && observedTitlebarEl !== loc.titlebar) {
          try {
            resizeObserver.disconnect();
            resizeObserver.observe(loc.titlebar);
            observedTitlebarEl = loc.titlebar;
          } catch {}
        }
        return;
      } catch {}
    }

    if (resizeObserver && observedTitlebarEl) {
      try { resizeObserver.disconnect(); } catch {}
      observedTitlebarEl = null;
    }

    // Graceful fallback when header titlebar is absent (home/minimal view)
    const fallbackParent = document.body || document.documentElement;
    if (host.parentElement !== fallbackParent) fallbackParent.appendChild(host);
    host.setAttribute('data-dock', 'fixed');
    host.setAttribute('data-layout', 'compact');
    const norm = normalizePos(posName);
    host.style.top = norm.startsWith('bottom') ? 'auto' : '8px';
    host.style.bottom = norm.startsWith('bottom') ? '12px' : 'auto';
    host.style.left = norm.endsWith('left') ? '14px' : 'auto';
    host.style.right = norm.endsWith('left') ? 'auto' : '16px';
  }

  function updateTopbarResponsiveLayout(host, titlebar, toolbar) {
    if (!host || !titlebar) return;
    try {
      const tbRect = titlebar.getBoundingClientRect();
      const firstChild = titlebar.firstElementChild;
      const leftWidth = (firstChild && firstChild !== toolbar) ? Math.min(260, firstChild.getBoundingClientRect().width) : 160;
      const nativeRightBtns = toolbar ? Array.from(toolbar.children).filter((ch) => ch !== host)
        .reduce((acc, el) => acc + (el.getBoundingClientRect?.().width || 0), 0) : 160;
      const avail = Math.max(0, tbRect.width - leftWidth - nativeRightBtns - 24);
      let mode = 'wide';
      if (avail < 135) mode = 'ring-only';
      else if (avail < 230) mode = 'minimal';
      else if (avail < 330) mode = 'compact';
      if (host.getAttribute('data-layout') !== mode) {
        host.setAttribute('data-layout', mode);
      }
    } catch {}
  }

  // ---- Composer Inline Ring & Pulse Capsule (brien9 + antigravity-pulse style) ----
  function syncComposerCapsules(data) {
    if (typeof document.querySelectorAll !== 'function') return;
    const footers = Array.from(document.querySelectorAll('.agy-composer-footer, [class*="agy-composer-footer"]'));
    const activeSet = new Set();
    const urlCid = getUrlCascadeId();
    let onHomeEmptyScreenChecked = false;
    let onHomeEmptyScreen = false;
    const checkHomeEmptyScreen = () => {
      if (urlCid) return false;
      if (!onHomeEmptyScreenChecked) {
        onHomeEmptyScreenChecked = true;
        const hasRenderedTurns = typeof document.querySelector === 'function'
          && Boolean(document.querySelector('[data-testid="user-input-step"], [data-testid="turn-cards-container"] [data-testid*="step"], [data-testid="turn-cards-container"] [data-testid*="turn"]'));
        onHomeEmptyScreen = !hasRenderedTurns;
      }
      return onHomeEmptyScreen;
    };

    for (const footer of footers) {
      const leftSlot = footer.querySelector(':scope > div.flex.min-w-0.flex-1') || footer.firstElementChild;
      if (!leftSlot) continue;

      let cid = resolveComposerPaneCascadeId(footer);
      let ctx = null;
      if (cid && cid !== '__draft__') {
        ctx = data.cascadeContexts?.[cid] || (cid === data.activeCascadeId ? {
          cascadeId: cid,
          used: data.contextUsed,
          max: data.contextMax,
          pct: data.contextPct,
          model: data.activeModel,
          compacted: data.compacted,
          lastTps: data.lastTps,
          lastTtftMs: data.lastTtftMs,
          cacheHitRate: data.cacheHitRate,
        } : null);
      } else if (!cid && !checkHomeEmptyScreen() && data.contextMax > 0) {
        // Fallback when React Fiber cascadeId is unavailable inside an active conversation pane
        if (footers.length === 1) {
          cid = data.activeCascadeId || '';
          ctx = {
            cascadeId: cid,
            used: data.contextUsed,
            max: data.contextMax,
            pct: data.contextPct,
            model: data.activeModel,
            compacted: data.compacted,
            lastTps: data.lastTps,
            lastTtftMs: data.lastTtftMs,
            cacheHitRate: data.cacheHitRate,
          };
        }
      }

      let ch = Array.from(leftSlot.children).find((el) => el.hasAttribute?.(COMPOSER_ATTR));
      if (!ctx || Number(ctx.max || 0) <= 0 || Number(ctx.used || 0) <= 0 || cid === '__draft__') {
        if (ch) ch.style.display = 'none';
        continue;
      }

      if (!ch) {
        const created = createShadowHost('div', '', COMPOSER_CSS);
        ch = created.host;
        ch.setAttribute(COMPOSER_ATTR, '1');
        ch.setAttribute('translate', 'no');
        ch.classList.add('notranslate');
        ch.innerHTML = '';
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'cap';
        btn.id = 'cap';
        btn.innerHTML = `
          <svg class="cap-ring" viewBox="0 0 18 18" aria-hidden="true">
            <circle class="ring-track" cx="9" cy="9" r="${RING_R}" fill="none" stroke-width="2"></circle>
            <circle class="ring-fill" id="c-ring" cx="9" cy="9" r="${RING_R}" fill="none" stroke-width="2" stroke-linecap="round" transform="rotate(-90 9 9)"></circle>
          </svg>
          <span class="cap-pct" id="c-pct">0%</span>
          <span class="cap-sep" id="c-sep" style="display:none"></span>
          <span class="cap-tps" id="c-tps" style="display:none"></span>
        `;
        created.shadow.appendChild(btn);

        btn.addEventListener('click', (e) => {
          e.stopPropagation();
          const curCid = ch.getAttribute('data-cid') || '';
          openPopover(ch, 'context', 'up', curCid);
        });
        btn.addEventListener('mouseenter', () => {
          if (popoverOpen || !latestData) return;
          if (tipTimer) clearTimeout(tipTimer);
          const curCid = ch.getAttribute('data-cid') || '';
          const cur = (curCid && latestData.cascadeContexts?.[curCid]) || {
            used: latestData.contextUsed,
            max: latestData.contextMax,
            pct: latestData.contextPct,
            model: latestData.activeModel,
            compacted: latestData.compacted,
            lastTps: latestData.lastTps,
            lastTtftMs: latestData.lastTtftMs,
            cacheHitRate: latestData.cacheHitRate,
          };
          const pctVal = Number(cur.pct || 0);
          const tier = contextColorTier(pctVal, latestData.contextWarnPct, cur.compacted);
          const tps = Number(cur.lastTps || 0);
          showTooltip(
            ch,
            `上下文 · ${cur.model || latestData.activeModel || '当前模型'}`,
            cur.compacted ? '已压缩' : '',
            `${pctVal.toFixed(1)}% · ${fmtTok(cur.used)} / ${fmtTok(cur.max)}`,
            tier.cls === 'orange' ? 'warn' : tier.cls,
            `${tps > 0 ? `⚡ ${tps.toFixed(1)} tok/s · ` : ''}${cur.lastTtftMs ? `TTFT ${fmtMs(cur.lastTtftMs)} · ` : ''}缓存 ${Math.round(cur.cacheHitRate ?? latestData.cacheHitRate ?? 0)}%`
          );
        });
        btn.addEventListener('mouseleave', () => {
          if (tipTimer) clearTimeout(tipTimer);
          tipTimer = setTimeout(() => hideTooltip(false), 90);
        });

        try { leftSlot.appendChild(ch); } catch { continue; }
      } else if (ch.nextElementSibling) {
        try { leftSlot.appendChild(ch); } catch {}
      }

      activeSet.add(ch);
      ch.style.display = 'inline-flex';
      ch.setAttribute('data-cid', cid || '');

      const sr = ch.shadowRoot;
      const pctVal = Math.max(0, Math.min(100, Number(ctx.pct || 0)));
      const tier = contextColorTier(pctVal, data.contextWarnPct, ctx.compacted);
      setRingStroke(sr.getElementById('c-ring'), pctVal, tier.stroke);
      const pctEl = sr.getElementById('c-pct');
      pctEl.textContent = `${Math.round(pctVal)}%`;
      pctEl.className = 'cap-pct' + (tier.cls ? ' ' + tier.cls : '');

      const tps = Number(ctx.lastTps || data.lastTps || 0);
      const sepEl = sr.getElementById('c-sep');
      const tpsEl = sr.getElementById('c-tps');
      if (tps > 0) {
        sepEl.style.display = 'inline-block';
        tpsEl.style.display = 'inline-block';
        tpsEl.textContent = `${tps.toFixed(1)} t/s`;
        tpsEl.className = 'cap-tps' + (data.state === 'running' ? ' live' : '');
      } else {
        sepEl.style.display = 'none';
        tpsEl.style.display = 'none';
      }
    }

    // Remove stale orphaned composer hosts no longer inside a valid footer
    document.querySelectorAll(`[${COMPOSER_ATTR}]`).forEach((el) => {
      if (!activeSet.has(el) && !el.closest?.('.agy-composer-footer')) el.remove();
    });
  }

  // ---- Update Topbar Widgets ----
  function renderTopbar(host, data) {
    const s = host.shadowRoot;
    if (!s) return;

    const stCls = zhStateClass(data.state);
    const dot = s.getElementById('tb-dot');
    dot.className = 'dot' + (stCls ? ' ' + stCls : '');
    s.getElementById('tb-badge').textContent = zhBadge(data.badge);

    // Quota ring
    const q = pickCapsuleQuota(data);
    const qValEl = s.getElementById('tb-q-val');
    const qLblEl = s.getElementById('tb-q-lbl');
    const qAlert = s.getElementById('tb-q-alert');
    if (q) {
      const qTier = quotaColorTier(q.pct, q.exhausting);
      setRingStroke(s.getElementById('tb-q-ring'), q.pct, qTier.stroke);
      qLblEl.textContent = q.label;
      qValEl.textContent = `${Math.round(Math.max(0, Math.min(100, q.pct)))}%`;
      qValEl.className = 'val' + (qTier.cls === 'warn' || qTier.cls === 'danger' ? ' ' + qTier.cls : '');
      qAlert.classList.toggle('on', q.exhausting);
    } else {
      setRingStroke(s.getElementById('tb-q-ring'), 0, 'var(--agy-muted)');
      qLblEl.textContent = '配额';
      qValEl.textContent = '--';
      qValEl.className = 'val';
      qAlert.classList.remove('on');
    }

    // Context ring (isolated per URL conversation)
    const cid = getUrlCascadeId() || data.activeCascadeId;
    const c = (cid && data.cascadeContexts?.[cid]) || null;
    const cMax = Number(c?.max ?? data.contextMax ?? 0);
    const cPct = cMax > 0 ? Math.max(0, Math.min(100, Number(c?.pct ?? data.contextPct ?? 0))) : 0;
    const cComp = Boolean(c?.compacted ?? data.compacted);
    const cValEl = s.getElementById('tb-c-val');
    if (cMax > 0) {
      const cTier = contextColorTier(cPct, data.contextWarnPct, cComp);
      setRingStroke(s.getElementById('tb-c-ring'), cPct, cTier.stroke);
      cValEl.textContent = `${Math.round(cPct)}%`;
      cValEl.className = 'val' + (cTier.cls === 'orange' ? ' warn' : cTier.cls ? ' ' + cTier.cls : '');
    } else {
      setRingStroke(s.getElementById('tb-c-ring'), 0, 'var(--agy-muted)');
      cValEl.textContent = '空闲';
      cValEl.className = 'val';
    }

    // Generation Speed & Cost
    const tps = Number(c?.lastTps || data.lastTps || 0);
    s.getElementById('tb-tps').textContent = tps > 0 ? `${tps.toFixed(1)} tok/s` : '-- tok/s';
    s.getElementById('tb-cost').textContent = String(data.todayCostLabel || '$0.00');
  }

  // ---- Global Observers (DOM self-healing, ResizeObserver, Theme sync, Outside Click) ----
  function rebindDetachedAnchor() {
    if (!popoverOpen || !popoverAnchorEl || popoverAnchorEl.isConnected) return;
    if (popoverAnchorEl.hasAttribute?.(COMPOSER_ATTR)) {
      const cid = popoverAnchorEl.getAttribute('data-cid') || popoverCascadeId || '';
      const replacement = Array.from(document.querySelectorAll(`[${COMPOSER_ATTR}]`))
        .find((el) => el.isConnected && el.style.display !== 'none' && (!cid || el.getAttribute('data-cid') === cid));
      if (replacement) {
        popoverAnchorEl = replacement;
        return;
      }
      const fallback = document.getElementById(HOST_ID)?.shadowRoot?.getElementById('u-ctx');
      if (fallback && fallback.isConnected) popoverAnchorEl = fallback;
      return;
    }
    if (popoverAnchorEl.id) {
      const replacement = document.getElementById(HOST_ID)?.shadowRoot?.getElementById(popoverAnchorEl.id);
      if (replacement && replacement.isConnected) popoverAnchorEl = replacement;
    }
  }

  function scheduleRelayout() {
    if (relayoutRAF) return;
    relayoutRAF = requestAnimationFrame(() => {
      relayoutRAF = 0;
      applyThemeToAllHosts(false);
      if (!latestData) return;
      const host = document.getElementById(HOST_ID);
      if (host) {
        dockTopbarHost(host, latestData.position);
        renderTopbar(host, latestData);
      }
      syncComposerCapsules(latestData);
      if (popoverOpen) {
        rebindDetachedAnchor();
        positionPopoverOverlay();
      }
    });
  }

  function ensureDomObserverAttached() {
    if (!domObserver || !document.body || observedBodyEl === document.body) return;
    try {
      domObserver.disconnect();
      domObserver.observe(document.body, { childList: true, subtree: true });
      observedBodyEl = document.body;
    } catch {}
  }

  function ensureGlobalListeners() {
    if (abortCtrl) {
      ensureDomObserverAttached();
      return;
    }
    abortCtrl = new AbortController();
    const sig = abortCtrl.signal;

    if (typeof ResizeObserver !== 'undefined') {
      resizeObserver = new ResizeObserver(() => scheduleRelayout());
    }
    if (typeof MutationObserver !== 'undefined') {
      themeObserver = new MutationObserver(() => scheduleThemeSync());
      themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['style', 'class', 'data-theme'] });

      let lastDomRelayoutAt = 0;
      domObserver = new MutationObserver(() => {
        // Strict O(1) guard BEFORE any heavy querySelector / findTitlebarAndToolbar():
        // streaming LLM output fires dozens of childList mutations per second, so all
        // titlebar/toolbar lookups are deferred into throttled rAF via scheduleRelayout().
        const host = document.getElementById(HOST_ID);
        if (!host || !host.isConnected) {
          if (domRelayoutTimer) {
            clearTimeout(domRelayoutTimer);
            domRelayoutTimer = null;
          }
          lastDomRelayoutAt = Date.now();
          scheduleRelayout();
          return;
        }
        if (relayoutRAF || domRelayoutTimer) return;
        const now = Date.now();
        if (now - lastDomRelayoutAt >= 280) {
          lastDomRelayoutAt = now;
          scheduleRelayout();
        } else {
          // Trailing debounce ensures React remount bursts heal cleanly after throttling.
          domRelayoutTimer = setTimeout(() => {
            domRelayoutTimer = null;
            lastDomRelayoutAt = Date.now();
            scheduleRelayout();
          }, 160);
        }
      });
      ensureDomObserverAttached();
    }

    window.addEventListener('resize', () => scheduleRelayout(), { signal: sig });
    document.addEventListener('pointerdown', (e) => {
      if (!popoverOpen) return;
      const path = typeof e.composedPath === 'function' ? e.composedPath() : [];
      const ov = document.getElementById(OVERLAY_ID);
      const top = document.getElementById(HOST_ID);
      if ((ov && path.includes(ov)) || (top && path.includes(top))) return;
      for (const ch of document.querySelectorAll(`[${COMPOSER_ATTR}]`)) {
        if (path.includes(ch)) return;
      }
      popoverOpen = false;
      syncOverlayVisibility();
    }, { capture: true, signal: sig });

    window.addEventListener('keydown', (e) => {
      if (e.key === 'Escape' && popoverOpen) {
        popoverOpen = false;
        syncOverlayVisibility();
      }
    }, { signal: sig });
  }

  // ---- Lightweight HUD i18n (zh / en driven by data.lang) ----
  const HUD_EN_EXACT = {
    '上下文': 'Context',
    '轮次': 'Turns',
    '配额': 'Quota',
    '用量': 'Usage',
    '主窗口': 'Main',
    '运行中': 'Running',
    '待确认': 'Waiting',
    '空闲': 'Idle',
    '离线': 'Offline',
    '缓存': 'Cached',
    '离线快照': 'Cached',
    '受限': 'Limited',
    '刷新': 'Refresh',
    '侧栏': 'Sidecar',
    '打开侧栏': 'Open Sidecar',
    '控制台': 'Console',
    '打开控制台': 'Open Console',
    '当前配额': 'Quota',
    '其他账号': 'Other Accounts',
    '模型明细': 'Models',
    '分布': 'Distribution',
    '构成': 'Breakdown',
    '剩余空间': 'Free Space',
    '增长趋势': 'Growth',
    '最近轮次': 'Recent Turns',
    '12 周活跃': '12-Week Activity',
    '今日消费': 'Today',
    '速度': 'Speed',
    '首字': 'TTFT',
    '读取': 'Prefill',
    '缓存命中': 'Cache Hit',
    '缓存节省': 'Cache Saved',
    '输入 / 缓存': 'In / Cache',
    '思考 / 回复': 'Think / Out',
    '首字 / 生成': 'TTFT / Stream',
    '读取 / 命中': 'Prefill / Hit',
    '建议压缩上下文': 'Consider compacting',
    '上下文关注': 'Watch context',
    '近期出现缓存命中断崖，建议执行 /compact 止损': 'Cache hit dropped — consider /compact',
    '上下文体量偏高，建议执行 /compact 降低边际成本': 'High context size — consider /compact',
    '连续多轮未压缩且上下文较长，建议执行 /compact': 'Long uncompacted thread — consider /compact',
    '建议执行 /compact 保持上下文轻盈': 'Consider /compact to keep context lean',
    '已压缩': 'Compacted',
    '即将重置': 'Resetting',
    '重置': 'Reset',
    '少': 'Less',
    '多': 'More',
    '系统与工具': 'System & Tools',
    '规则与技能': 'Rules & Skills',
    '用户输入': 'User',
    '模型与思考': 'Model & Thinking',
    '工具输出': 'Tool Output',
    '暂无配额数据': 'No quota data',
    '暂无进行中会话': 'No active session',
    '暂无轮次记录': 'No turns yet',
    '暂无活跃记录': 'No activity yet',
    '暂无记录': 'No data',
  };

  function resolveHudLang(data) {
    const pref = String(data?.lang || 'auto').toLowerCase().trim();
    if (pref === 'en' || pref.startsWith('en-')) return 'en';
    if (pref === 'zh' || pref.startsWith('zh-')) return 'zh';
    const nav = (typeof navigator !== 'undefined' && navigator && navigator.language ? String(navigator.language) : 'zh').toLowerCase();
    return nav.startsWith('zh') ? 'zh' : 'en';
  }

  function translateHudText(raw) {
    if (!raw || !/[\u4e00-\u9fff]/.test(raw)) return raw;
    const trimmed = raw.trim();
    let out = HUD_EN_EXACT[trimmed];
    if (!out) {
      out = trimmed
        .replace(/^Gemini 周$/, 'Gemini W')
        .replace(/^Claude 周$/, 'Claude W')
        .replace(/^Gemini 日$/, 'Gemini D')
        .replace(/^Claude 日$/, 'Claude D')
        .replace(/^上下文已达 (\d+%)，建议执行 \/compact.*$/, 'Context at $1 — consider /compact')
        .replace(/膨胀 (\d+)/g, 'Spikes $1')
        .replace(/断崖 (\d+)/g, 'Busts $1')
        .replace(/浪费 /g, 'Waste ')
        .replace(/^剩余 ([\d.]+%)$/, 'Free $1')
        .replace(/^峰值 (.+)$/, 'Peak $1')
        .replace(/^约 ([\d.]+h)$/, '~$1')
        .replace(/5小时/g, '5h')
        .replace(/周配额/g, 'Weekly')
        .replace(/日配额/g, 'Daily')
        .replace(/月配额/g, 'Monthly')
        .replace(/台实例/g, ' VMs')
        .replace(/空闲/g, 'Idle')
        .replace(/运行中/g, 'Running')
        .replace(/待确认/g, 'Waiting')
        .replace(/离线/g, 'Offline')
        .replace(/小时/g, 'h')
        .replace(/分钟/g, 'm')
        .replace(/分/g, 'm')
        .replace(/天/g, 'd')
        .replace(/后重置/g, ' reset')
        .replace(/已用完/g, 'exhausted')
        .replace(/今日 /g, 'Today ')
        .replace(/约 /g, '~');
    }
    const lead = raw.match(/^\s*/)[0];
    const trail = raw.match(/\s*$/)[0];
    return lead + out + trail;
  }

  function localizeShadowTree(root, lang) {
    if (!root || lang !== 'en' || typeof document.createTreeWalker !== 'function' || typeof NodeFilter === 'undefined') return;
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
    let n;
    while ((n = walker.nextNode())) {
      if (n.nodeType === 3) {
        const p = n.parentElement;
        if (p && (p.tagName === 'STYLE' || p.tagName === 'SCRIPT')) continue;
        const next = translateHudText(n.nodeValue || '');
        if (next !== n.nodeValue) n.nodeValue = next;
      } else if (n.nodeType === 1 && n.hasAttribute('title')) {
        const cur = n.getAttribute('title') || '';
        const next = translateHudText(cur);
        if (next !== cur) n.setAttribute('title', next);
      }
    }
  }

  // ---- Public CDP Entrypoints ----
  window.__agymateHudUpdate = function(data) {
    if (!data) return;
    latestData = data;
    const hudLang = resolveHudLang(data);
    ensureGlobalListeners();
    applyThemeToAllHosts(true);
    const topHost = ensureTopbarHost(data.position);
    renderTopbar(topHost, data);
    if (topHost && topHost.shadowRoot) localizeShadowTree(topHost.shadowRoot, hudLang);
    syncComposerCapsules(data);
    if (hudLang === 'en') {
      for (const ch of document.querySelectorAll(`[${COMPOSER_ATTR}]`)) {
        if (ch.shadowRoot) localizeShadowTree(ch.shadowRoot, hudLang);
      }
    }
    if (popoverOpen) {
      rebindDetachedAnchor();
      renderPopover();
      const ov = document.getElementById(OVERLAY_ID);
      if (ov && ov.shadowRoot) localizeShadowTree(ov.shadowRoot, hudLang);
    }
  };

  window.__agymateHudRemove = function() {
    if (tipTimer) {
      clearTimeout(tipTimer);
      tipTimer = null;
    }
    if (domRelayoutTimer) {
      clearTimeout(domRelayoutTimer);
      domRelayoutTimer = null;
    }
    if (sidecarTimer) {
      clearTimeout(sidecarTimer);
      sidecarTimer = null;
    }
    if (relayoutRAF) {
      cancelAnimationFrame(relayoutRAF);
      relayoutRAF = 0;
    }
    if (themeRAF) {
      cancelAnimationFrame(themeRAF);
      themeRAF = 0;
    }
    popoverOpen = false;
    latestData = null;
    lastPopBodyKey = '';
    observedTitlebarEl = null;
    observedBodyEl = null;
    try { domObserver?.disconnect(); } catch {}
    try { themeObserver?.disconnect(); } catch {}
    try { resizeObserver?.disconnect(); } catch {}
    domObserver = themeObserver = resizeObserver = null;
    try { abortCtrl?.abort(); } catch {}
    abortCtrl = null;
    try {
      document.getElementById(HOST_ID)?.remove();
      document.getElementById(OVERLAY_ID)?.remove();
      document.querySelectorAll?.(`[${COMPOSER_ATTR}]`).forEach((el) => el.remove());
    } catch {}
    try { delete window.__agymateHudFp; } catch { window.__agymateHudFp = ''; }
  };
})();
