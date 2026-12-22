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

  // ---- Theme tokens (Tone UI v12.0 · TN-BRAND-111 Radix Sand & Pure Ink Standard) ----
  const THEME_VARS_CSS = `
    :host,
    :host(.dark),
    :host([data-theme="dark"]),
    :host([data-tone-mode="dark"]) {
      all: initial;
      /* Tone UI v12 Dark (Radix Sand #111110 canvas + #141413 subtle + #191918 surface) */
      --tone-bg: #111110;
      --tone-bg-subtle: #141413;
      --tone-bg-recessed: #141413;
      --tone-bg-surface: #191918;
      --tone-bg-elevated: #222220;
      --tone-bg-hover: rgba(240, 240, 236, 0.065);
      --tone-bg-active: rgba(240, 240, 236, 0.11);

      --tone-ink: #f0f0ec;
      --tone-ink-secondary: #d2d0c9;
      --tone-ink-muted: #b3b1a9;
      --tone-ink-faint: #929088;

      --tone-border: #252522;
      --tone-border-subtle: rgba(240, 240, 236, 0.06);
      --tone-border-strong: #43423d;
      --tone-border-control: #696760;
      --tone-control-track: rgba(240, 240, 236, 0.08);

      --tone-primary: #f0f0ec;
      --tone-primary-hover: #deded8;
      --tone-ink-on-primary: #111110;
      --tone-accent: #eeeeec;
      --tone-ink-on-accent: #111110;

      --tone-info: #70b8ff;
      --tone-info-ink: #70b8ff;
      --tone-info-soft: rgba(0, 112, 204, 0.16);
      --tone-success: #17785e;
      --tone-success-ink: #1fd8a4;
      --tone-success-soft: rgba(27, 127, 101, 0.16);
      --tone-warning: #ffc53d;
      --tone-warning-ink: #ffca16;
      --tone-warning-soft: rgba(255, 197, 61, 0.15);
      --tone-danger: #e5484d;
      --tone-danger-ink: #ff9592;
      --tone-danger-soft: rgba(207, 46, 51, 0.16);
      --tone-ai: #b1a9ff;
      --tone-ai-ink: #b1a9ff;
      --tone-ai-soft: rgba(91, 91, 214, 0.16);

      /* Tone UI 3-Neutral + Archival Chart Spectrum */
      --tone-chart-1: #0090ff;
      --tone-chart-2: #29a383;
      --tone-chart-3: #e54d2e;
      --tone-chart-4: #5b5bd6;
      --tone-chart-5: #a8a69e;

      /* Tone UI Monochrome Ink Activity Heatmap Scale */
      --tone-chart-seq-1: rgba(240, 240, 236, 0.08);
      --tone-chart-seq-2: rgba(238, 238, 236, 0.22);
      --tone-chart-seq-3: rgba(238, 238, 236, 0.44);
      --tone-chart-seq-4: rgba(238, 238, 236, 0.7);
      --tone-chart-seq-5: #eeeeec;

      /* Overlay-Only Pure CSS Glass (ToneGlass bar & floating tiers) */
      --tone-glass-bar-bg: rgba(17, 17, 16, 0.82);
      --tone-glass-bar-blur: 18px;
      --tone-glass-bar-border: rgba(240, 240, 236, 0.12);
      --tone-glass-bar-shadow: 0 10px 28px -6px rgba(0, 0, 0, 0.56), 0 0 0 1px rgba(240, 240, 236, 0.09);
      --tone-glass-floating-bg: rgba(21, 21, 20, 0.86);
      --tone-glass-floating-blur: 18px;
      --tone-glass-floating-saturate: 145%;
      --tone-glass-floating-border: rgba(240, 240, 236, 0.14);
      --tone-glass-floating-shadow: inset 0 1px 0 0 rgba(255, 255, 255, 0.09), 0 18px 42px -10px rgba(0, 0, 0, 0.64), 0 0 0 1px rgba(240, 240, 236, 0.08);

      --tone-shadow-card: inset 0 1px 0 rgba(255, 255, 255, 0.055), 0 2px 8px rgba(0, 0, 0, 0.36);
      --tone-shadow-popover: 0 10px 28px -6px rgba(0, 0, 0, 0.56), 0 0 0 1px rgba(240, 240, 236, 0.09);
      --tone-shadow-focus: 0 0 0 2px var(--tone-bg), 0 0 0 4px var(--tone-accent);
      --tone-specular-top: inset 0 1px 0 rgba(255, 255, 255, 0.055);

      --tone-radius-sm: 6px;
      --tone-radius-md: 10px;
      --tone-radius-lg: 16px;
      --tone-radius-pill: 9999px;
      --tone-corner-shape: superellipse(1.75);

      --tone-font-display: "Tone Display", "Instrument Sans", "Inter", "MiSans VF", "HarmonyOS Sans SC", -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei UI", sans-serif;
      --tone-font-sans: "Tone Sans", "Inter", "MiSans VF", "HarmonyOS Sans SC", -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei UI", sans-serif;
      --tone-font-mono: "Tone Mono", "IBM Plex Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
      --tone-text-xs: 12px;
      --tone-text-sm: 13px;
      --tone-text-caption: 14px;
      --tone-tracking-display: -0.02em;
      --tone-tracking-heading: -0.012em;

      --tone-dur-instant: 75ms;
      --tone-dur-press-in: 90ms;
      --tone-dur-micro: 110ms;
      --tone-dur-control: 150ms;
      --tone-dur-panel: 180ms;
      --tone-dur-press-out: 200ms;
      --tone-dur-surface: 220ms;
      --tone-ease-out: cubic-bezier(0.23, 1, 0.32, 1);
      --tone-ease-press-release: cubic-bezier(0.22, 1.04, 0.36, 1);

      /* Host IDE overlay stacking ceiling mapped onto Tone layering tokens */
      --tone-z-dock: 2147483000;
      --tone-z-tooltip: 2147483647;

      color-scheme: dark;
      font-family: var(--tone-font-sans);
      font-optical-sizing: auto;
      font-feature-settings: "cv02" 1, "cv03" 1, "cv04" 1;
      -webkit-font-smoothing: antialiased;
      -moz-osx-font-smoothing: grayscale;
      font-synthesis-weight: none;
    }
    :host([data-theme="light"]),
    :host([data-tone-mode="light"]) {
      /* Tone UI v12 Light (Radix Sand #f7f7f5 canvas + #f2f2ef subtle + #ffffff surface) */
      --tone-bg: #f7f7f5;
      --tone-bg-subtle: #f2f2ef;
      --tone-bg-recessed: #eeeeea;
      --tone-bg-surface: #ffffff;
      --tone-bg-elevated: #ffffff;
      --tone-bg-hover: rgba(26, 26, 23, 0.045);
      --tone-bg-active: rgba(26, 26, 23, 0.08);

      --tone-ink: #1a1a17;
      --tone-ink-secondary: #383733;
      --tone-ink-muted: #504f4a;
      --tone-ink-faint: #63625d;

      --tone-border: #e6e6e1;
      --tone-border-subtle: rgba(26, 26, 23, 0.055);
      --tone-border-strong: #d2d1cb;
      --tone-border-control: #8f8d86;
      --tone-control-track: rgba(26, 26, 23, 0.06);

      --tone-primary: #1a1a17;
      --tone-primary-hover: #2e2e2a;
      --tone-ink-on-primary: #fdfdfc;
      --tone-accent: #1a1a17;
      --tone-ink-on-accent: #fdfdfc;

      --tone-info: #0070cc;
      --tone-info-ink: #1d5796;
      --tone-info-soft: #f2f6fb;
      --tone-success: #1a7e64;
      --tone-success-ink: #156f57;
      --tone-success-soft: #eef8f3;
      --tone-warning: #d99b18;
      --tone-warning-ink: #8a4f00;
      --tone-warning-soft: #fcf8e3;
      --tone-danger: #ce2d32;
      --tone-danger-ink: #ce2d32;
      --tone-danger-soft: #fdf1f2;
      --tone-ai: #524ec2;
      --tone-ai-ink: #524ec2;
      --tone-ai-soft: #f4f4fd;

      /* Tone UI 3-Neutral + Archival Chart Spectrum */
      --tone-chart-1: #0070cc;
      --tone-chart-2: #1a7e64;
      --tone-chart-3: #e54d2e;
      --tone-chart-4: #5b5bd6;
      --tone-chart-5: #65645f;

      /* Tone UI Monochrome Ink Activity Heatmap Scale */
      --tone-chart-seq-1: #eeeeea;
      --tone-chart-seq-2: rgba(26, 26, 23, 0.18);
      --tone-chart-seq-3: rgba(26, 26, 23, 0.4);
      --tone-chart-seq-4: rgba(26, 26, 23, 0.68);
      --tone-chart-seq-5: #1a1a17;

      /* Overlay-Only Pure CSS Glass (ToneGlass bar & floating tiers) */
      --tone-glass-bar-bg: rgba(247, 247, 245, 0.86);
      --tone-glass-bar-blur: 18px;
      --tone-glass-bar-border: rgba(26, 26, 23, 0.08);
      --tone-glass-bar-shadow: 0 10px 28px -6px rgba(26, 26, 23, 0.11), 0 0 0 1px rgba(26, 26, 23, 0.08);
      --tone-glass-floating-bg: rgba(247, 247, 245, 0.88);
      --tone-glass-floating-blur: 18px;
      --tone-glass-floating-saturate: 170%;
      --tone-glass-floating-border: rgba(26, 26, 23, 0.08);
      --tone-glass-floating-shadow: inset 0 1px 0 0 rgba(255, 255, 255, 0.72), 0 20px 48px rgba(26, 26, 23, 0.105), 0 0 0 1px rgba(26, 26, 23, 0.08);

      --tone-shadow-card: 0 1px 2px rgba(26, 26, 23, 0.045), 0 4px 12px -2px rgba(26, 26, 23, 0.03);
      --tone-shadow-popover: 0 10px 28px -6px rgba(26, 26, 23, 0.11), 0 0 0 1px rgba(26, 26, 23, 0.08);
      --tone-specular-top: none;

      color-scheme: light;
    }
    @media (prefers-reduced-transparency: reduce) {
      :host,
      :host([data-theme="light"]),
      :host([data-tone-mode="light"]) {
        --tone-glass-bar-bg: var(--tone-bg);
        --tone-glass-floating-bg: var(--tone-bg);
      }
    }
    @media (prefers-contrast: more) {
      :host,
      :host([data-theme="light"]),
      :host([data-tone-mode="light"]) {
        --tone-border: var(--tone-border-control);
        --tone-border-subtle: var(--tone-border-control);
      }
    }
    *, *::before, *::after { box-sizing: border-box; }
    .tone-focus:focus-visible {
      outline: none;
      box-shadow: var(--tone-shadow-focus);
    }
  `;

  // ---- Top Header Toolbar Dock CSS (Tone UI v1.3 minimal toolbar units) ----
  const TOPBAR_CSS = `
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
      z-index: var(--tone-z-dock);
      padding: 2px 4px;
      border-radius: var(--tone-radius-md);
      corner-shape: var(--tone-corner-shape);
      background: var(--tone-glass-bar-bg);
      -webkit-backdrop-filter: blur(var(--tone-glass-bar-blur)) saturate(150%);
      backdrop-filter: blur(var(--tone-glass-bar-blur)) saturate(150%);
      box-shadow: var(--tone-glass-bar-shadow);
    }
    @media (prefers-reduced-transparency: reduce) {
      :host([data-dock="fixed"]) {
        -webkit-backdrop-filter: none;
        backdrop-filter: none;
      }
    }
    .tb {
      display: inline-flex;
      align-items: center;
      gap: 2px;
      height: 28px;
      font-size: var(--tone-text-xs);
      line-height: 1;
      color: var(--tone-ink);
      -webkit-font-smoothing: antialiased;
    }
    .unit {
      all: unset;
      display: inline-flex;
      align-items: center;
      gap: 5px;
      height: 26px;
      padding: 0 7px;
      border-radius: var(--tone-radius-sm);
      corner-shape: var(--tone-corner-shape);
      border: 1px solid transparent;
      color: var(--tone-ink-secondary);
      font-size: var(--tone-text-xs);
      font-weight: 500;
      font-variant-numeric: tabular-nums;
      white-space: nowrap;
      cursor: pointer;
      -webkit-app-region: no-drag;
      transition:
        background-color var(--tone-dur-instant) var(--tone-ease-out),
        color var(--tone-dur-micro) var(--tone-ease-out),
        transform var(--tone-dur-press-out) var(--tone-ease-press-release);
    }
    .unit:hover {
      background: var(--tone-bg-hover);
      color: var(--tone-ink);
    }
    .unit:active {
      transform: scale(0.98);
      transition-duration: var(--tone-dur-press-in);
    }
    .unit:focus-visible {
      outline: none;
      box-shadow: var(--tone-shadow-focus);
      color: var(--tone-ink);
    }
    .unit[data-active="true"] {
      background: var(--tone-bg-active);
      color: var(--tone-ink);
    }
    .dot {
      width: 6.5px;
      height: 6.5px;
      border-radius: var(--tone-radius-pill);
      flex: none;
      background: var(--tone-ink-faint);
      transition: background-color var(--tone-dur-control) var(--tone-ease-out);
    }
    .dot.running {
      background: var(--tone-success);
    }
    .dot.waiting {
      background: var(--tone-warning);
    }
    .dot.offline {
      background: var(--tone-border-strong);
    }
    .inst-lbl {
      font-size: var(--tone-text-xs);
      font-weight: 500;
      color: var(--tone-ink-secondary);
      max-width: 72px;
      overflow: hidden;
      text-overflow: ellipsis;
    }
    .unit:hover .inst-lbl, .unit[data-active="true"] .inst-lbl {
      color: var(--tone-ink);
    }
    .div {
      width: 1px;
      height: 12px;
      background: var(--tone-border-subtle);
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
      stroke: var(--tone-border);
    }
    .ring-fill {
      transition:
        stroke-dashoffset var(--tone-dur-surface) var(--tone-ease-out),
        stroke var(--tone-dur-control) var(--tone-ease-out);
    }
    .val {
      font-variant-numeric: tabular-nums;
      font-weight: 600;
      font-size: var(--tone-text-xs);
      color: var(--tone-ink);
    }
    .lbl {
      font-size: var(--tone-text-xs);
      color: var(--tone-ink-muted);
      font-weight: 500;
    }
    .val.ok { color: var(--tone-ink); }
    .val.warn { color: var(--tone-warning-ink); }
    .val.danger { color: var(--tone-danger-ink); }
    .val.compacted { color: var(--tone-ai-ink); }
    .bolt {
      display: inline-flex;
      align-items: center;
      color: var(--tone-ink-muted);
    }
    .icon-btn {
      padding: 0 6px;
      color: var(--tone-ink-muted);
    }
    .icon-btn:hover {
      color: var(--tone-ink);
    }
    .alert-pill {
      display: none;
      width: 5px;
      height: 5px;
      border-radius: var(--tone-radius-pill);
      background: var(--tone-danger-ink);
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

    @media (prefers-reduced-motion: reduce) {
      .unit, .dot, .ring-fill { transition-duration: 120ms !important; }
      .unit:active { transform: none !important; }
    }
  `;

  // ---- Composer Inline Ring + Pulse Capsule CSS ----
  const COMPOSER_CSS = `
    :host {
      display: inline-flex;
      align-items: center;
      margin-left: auto;
      margin-right: 4px;
      flex-shrink: 0;
      user-select: none;
      -webkit-user-select: none;
      -webkit-app-region: no-drag;
    }
    .cap {
      all: unset;
      display: inline-flex;
      align-items: center;
      gap: 5px;
      height: 24px;
      padding: 0 7px;
      border-radius: var(--tone-radius-sm);
      corner-shape: var(--tone-corner-shape);
      border: 1px solid transparent;
      color: var(--tone-ink-muted);
      font-size: var(--tone-text-xs);
      font-weight: 500;
      font-variant-numeric: tabular-nums;
      white-space: nowrap;
      cursor: pointer;
      transition:
        background-color var(--tone-dur-instant) var(--tone-ease-out),
        color var(--tone-dur-micro) var(--tone-ease-out),
        transform var(--tone-dur-press-out) var(--tone-ease-press-release);
    }
    .cap:hover, .cap[data-active="true"] {
      background: var(--tone-bg-hover);
      color: var(--tone-ink);
    }
    .cap:active {
      transform: scale(0.98);
      transition-duration: var(--tone-dur-press-in);
    }
    .cap:focus-visible {
      outline: none;
      box-shadow: var(--tone-shadow-focus);
      color: var(--tone-ink);
    }
    .cap-ring {
      width: 15px;
      height: 15px;
      flex: none;
      display: block;
    }
    .cap-ring .ring-track {
      stroke: var(--tone-border);
    }
    .cap-ring .ring-fill {
      transition:
        stroke-dashoffset var(--tone-dur-surface) var(--tone-ease-out),
        stroke var(--tone-dur-control) var(--tone-ease-out);
    }
    .cap-pct {
      font-weight: 600;
      color: var(--tone-ink);
    }
    .cap-pct.warn { color: var(--tone-warning-ink); }
    .cap-pct.orange { color: var(--tone-warning-ink); }
    .cap-pct.danger { color: var(--tone-danger-ink); }
    .cap-pct.compacted { color: var(--tone-ai-ink); }
    .cap-sep {
      width: 1px;
      height: 10px;
      background: var(--tone-border-subtle);
      flex: none;
    }
    .cap-tps {
      font-size: var(--tone-text-xs);
      color: var(--tone-ink-muted);
    }
    .cap-tps.live { color: var(--tone-ink); }

    @media (prefers-reduced-motion: reduce) {
      .cap, .cap-ring .ring-fill { transition-duration: 120ms !important; }
      .cap:active { transform: none !important; }
    }
  `;

  // ---- Overlay Portal CSS: ToneGlass Floating Tooltip + Unified 4-Tab Popover ----
  const OVERLAY_CSS = `
    :host {
      position: fixed;
      top: 0;
      left: 0;
      width: 0;
      height: 0;
      z-index: var(--tone-z-tooltip);
      pointer-events: none;
      display: block;
    }

    /* Overlay-Only Pure CSS Glass Tooltip (.tip) */
    .tip {
      position: fixed;
      min-width: 180px;
      max-width: 280px;
      padding: 8px 11px;
      border-radius: var(--tone-radius-md);
      corner-shape: var(--tone-corner-shape);
      background: var(--tone-glass-floating-bg);
      -webkit-backdrop-filter: blur(var(--tone-glass-floating-blur)) saturate(var(--tone-glass-floating-saturate));
      backdrop-filter: blur(var(--tone-glass-floating-blur)) saturate(var(--tone-glass-floating-saturate));
      box-shadow: var(--tone-shadow-popover);
      color: var(--tone-ink);
      font-size: var(--tone-text-xs);
      line-height: 1.5;
      font-variant-numeric: tabular-nums;
      pointer-events: none;
      opacity: 0;
      visibility: hidden;
      transform: translateY(3px);
      transition:
        opacity var(--tone-dur-micro) var(--tone-ease-out),
        transform var(--tone-dur-micro) var(--tone-ease-out),
        visibility var(--tone-dur-micro);
    }
    .tip.open {
      opacity: 1;
      visibility: visible;
      transform: translateY(0);
    }
    .tip-title {
      font-size: var(--tone-text-xs);
      color: var(--tone-ink-muted);
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
      margin-bottom: 2px;
    }
    .tip-hero {
      font-size: var(--tone-text-sm);
      font-weight: 500;
      color: var(--tone-ink);
      margin-bottom: 1px;
    }
    .tip-hero.warn { color: var(--tone-warning-ink); }
    .tip-hero.danger { color: var(--tone-danger-ink); }
    .tip-hero.compacted { color: var(--tone-ai-ink); }
    .tip-sub {
      font-size: var(--tone-text-xs);
      color: var(--tone-ink-secondary);
    }

    /* Unified 4-Tab ToneGlass Floating Overlay Popover */
    .pop {
      position: fixed;
      width: 416px;
      max-width: calc(100vw - 16px);
      border-radius: var(--tone-radius-lg);
      corner-shape: var(--tone-corner-shape);
      background: var(--tone-glass-floating-bg);
      -webkit-backdrop-filter: blur(var(--tone-glass-floating-blur)) saturate(var(--tone-glass-floating-saturate));
      backdrop-filter: blur(var(--tone-glass-floating-blur)) saturate(var(--tone-glass-floating-saturate));
      box-shadow: var(--tone-glass-floating-shadow);
      color: var(--tone-ink);
      display: flex;
      flex-direction: column;
      pointer-events: none;
      opacity: 0;
      visibility: hidden;
      transform: translateY(-4px) scale(0.985);
      transition:
        opacity var(--tone-dur-panel) var(--tone-ease-out),
        transform var(--tone-dur-panel) var(--tone-ease-out),
        visibility var(--tone-dur-panel);
      overflow: hidden;
    }
    @media (prefers-reduced-transparency: reduce) {
      .tip,
      .pop {
        -webkit-backdrop-filter: none;
        backdrop-filter: none;
      }
    }
    .pop.up {
      transform: translateY(4px) scale(0.985);
    }
    .pop.open {
      pointer-events: auto;
      -webkit-app-region: no-drag;
      opacity: 1;
      visibility: visible;
      transform: translateY(0) scale(1);
    }

    .pop-head {
      padding: 14px 16px 12px;
      border-bottom: 1px solid var(--tone-border-subtle);
      background: transparent;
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
      color: var(--tone-ink);
      flex: none;
    }
    .acct-meta {
      font-family: var(--tone-font-display);
      font-size: 15px;
      font-weight: 600;
      letter-spacing: var(--tone-tracking-heading);
      color: var(--tone-ink);
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
      min-width: 0;
    }
    .pill-tag {
      font-size: var(--tone-text-xs);
      font-weight: 500;
      color: var(--tone-ink-muted);
      white-space: nowrap;
      flex: none;
    }
    .state-tag {
      display: inline-flex;
      align-items: center;
      gap: 4.5px;
      height: 20px;
      font-size: var(--tone-text-xs);
      font-weight: 500;
      padding: 0 7px;
      border-radius: var(--tone-radius-pill);
      corner-shape: round;
      background: var(--tone-success-soft);
      color: var(--tone-success-ink);
      white-space: nowrap;
      flex: none;
    }
    .state-tag i {
      width: 5px;
      height: 5px;
      border-radius: var(--tone-radius-pill);
      background: currentColor;
      display: block;
      flex: none;
    }
    .state-tag.running { background: var(--tone-success-soft); color: var(--tone-success-ink); }
    .state-tag.waiting { background: var(--tone-warning-soft); color: var(--tone-warning-ink); }
    .state-tag.offline { background: var(--tone-bg-active); color: var(--tone-ink-muted); }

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
      border-radius: var(--tone-radius-sm);
      corner-shape: var(--tone-corner-shape);
      font-size: var(--tone-text-xs);
      font-weight: 500;
      color: var(--tone-ink-secondary);
      background: transparent;
      text-decoration: none;
      cursor: pointer;
      white-space: nowrap;
      transition:
        background-color var(--tone-dur-instant) var(--tone-ease-out),
        color var(--tone-dur-instant) var(--tone-ease-out),
        transform var(--tone-dur-press-out) var(--tone-ease-press-release);
    }
    .h-btn:focus-visible,
    .tab:focus-visible,
    .turn-sum:focus-visible {
      outline: none;
      box-shadow: var(--tone-shadow-focus);
    }
    .h-btn.icon-only {
      width: 26px;
      padding: 0;
      color: var(--tone-ink-muted);
    }
    .h-btn:hover {
      background: var(--tone-bg-hover);
      color: var(--tone-ink);
    }
    .h-btn:active {
      transform: scale(0.98);
      transition-duration: var(--tone-dur-press-in);
    }
    .h-btn.primary {
      margin-left: 3px;
      padding: 0 10px;
      background: var(--tone-primary);
      color: var(--tone-ink-on-primary);
      font-weight: 500;
    }
    .h-btn.primary:hover {
      background: var(--tone-primary-hover);
      color: var(--tone-ink-on-primary);
    }

    /* Tone UI Segmented Pill Tabs */
    .tabs {
      display: grid;
      grid-template-columns: repeat(4, minmax(0, 1fr));
      gap: 2px;
      padding: 3px;
      border-radius: var(--tone-radius-md);
      corner-shape: var(--tone-corner-shape);
      background: var(--tone-bg-subtle);
      border: 1px solid var(--tone-border);
    }
    .tab {
      all: unset;
      display: inline-flex;
      align-items: center;
      justify-content: center;
      height: 26px;
      padding: 0 6px;
      border-radius: var(--tone-radius-sm);
      corner-shape: var(--tone-corner-shape);
      font-size: var(--tone-text-xs);
      font-weight: 500;
      color: var(--tone-ink-muted);
      cursor: pointer;
      white-space: nowrap;
      overflow: hidden;
      text-overflow: ellipsis;
      transition:
        background-color var(--tone-dur-instant) var(--tone-ease-out),
        color var(--tone-dur-instant) var(--tone-ease-out),
        box-shadow var(--tone-dur-instant) var(--tone-ease-out);
    }
    .tab:hover {
      color: var(--tone-ink);
    }
    .tab.on {
      background: var(--tone-bg-elevated);
      color: var(--tone-ink);
      box-shadow: var(--tone-shadow-card);
    }

    .pop-body {
      padding: 16px 16px 18px;
      overflow-y: auto;
      overscroll-behavior: contain;
      display: flex;
      flex-direction: column;
      gap: 18px;
      font-size: var(--tone-text-xs);
      background: transparent;
    }
    .pop-body > * { flex: none; }
    .pop-body::-webkit-scrollbar { width: 6px; }
    .pop-body::-webkit-scrollbar-thumb {
      background: var(--tone-bg-active);
      border-radius: var(--tone-radius-pill);
    }

    /* Tone UI Opaque Neutral Card (strictly non-glass inside floating overlay) */
    .card {
      padding: 16px 16px 15px;
      border-radius: var(--tone-radius-lg);
      corner-shape: var(--tone-corner-shape);
      background: var(--tone-bg-surface);
      border: 1px solid var(--tone-border);
      box-shadow: var(--tone-shadow-card);
      display: flex;
      flex-direction: column;
      gap: 12px;
    }

    /* Borderless Editorial Section (zero border-in-border nesting) */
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
      font-size: var(--tone-text-sm);
      font-weight: 500;
      color: var(--tone-ink);
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
      min-width: 0;
    }
    .c-kicker {
      font-size: var(--tone-text-xs);
      font-weight: 500;
      color: var(--tone-ink-muted);
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
      min-width: 0;
    }
    .c-count {
      font-size: var(--tone-text-xs);
      color: var(--tone-ink-faint);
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
      font-size: var(--tone-text-xs);
      font-weight: 500;
      color: var(--tone-ink-faint);
      white-space: nowrap;
    }
    .mono {
      font-family: var(--tone-font-mono);
      font-variant-numeric: tabular-nums;
    }

    /* Semantic Badges */
    .badge-mini {
      display: inline-flex;
      align-items: center;
      gap: 4px;
      height: 20px;
      font-size: var(--tone-text-xs);
      font-weight: 500;
      padding: 0 7px;
      border-radius: var(--tone-radius-pill);
      corner-shape: round;
      background: var(--tone-bg-active);
      color: var(--tone-ink-secondary);
      white-space: nowrap;
      flex: none;
    }
    .badge-mini.info { background: var(--tone-info-soft); color: var(--tone-info-ink); }
    .badge-mini.ok { background: var(--tone-success-soft); color: var(--tone-success-ink); }
    .badge-mini.compacted { background: var(--tone-ai-soft); color: var(--tone-ai-ink); }
    .badge-mini.warn { background: var(--tone-warning-soft); color: var(--tone-warning-ink); }
    .badge-mini.danger { background: var(--tone-danger-soft); color: var(--tone-danger-ink); }

    /* Circular Quota Rings */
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
      border-radius: var(--tone-radius-sm);
      corner-shape: var(--tone-corner-shape);
      transition: background-color var(--tone-dur-instant) var(--tone-ease-out);
    }
    .ring-item:hover {
      background: var(--tone-bg-hover);
    }
    .ring-item.is-disabled {
      color: var(--tone-ink-faint);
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
      stroke: var(--tone-border);
      stroke-width: 3.25;
    }
    .q-ring-arc {
      fill: none;
      stroke: var(--tone-info);
      stroke-width: 3.25;
      stroke-linecap: round;
      transition: stroke-dashoffset var(--tone-dur-surface) var(--tone-ease-out);
    }
    .q-ring-arc.warn { stroke: var(--tone-warning); }
    .q-ring-arc.danger { stroke: var(--tone-danger); }
    .q-ring-arc.ctx { stroke: var(--tone-info); }
    .q-ring-arc.compacted { stroke: var(--tone-ai); }
    .q-ring-arc.muted { stroke: var(--tone-ink-faint); }
    .q-ring-arc.empty { stroke-opacity: 0; }
    .ring-pct {
      position: absolute;
      inset: 0;
      display: flex;
      align-items: center;
      justify-content: center;
      font-size: var(--tone-text-sm);
      font-weight: 500;
      font-variant-numeric: tabular-nums;
      color: var(--tone-ink);
      letter-spacing: var(--tone-tracking-heading);
    }
    .ring-pct.warn { color: var(--tone-warning-ink); }
    .ring-pct.danger { color: var(--tone-danger-ink); }
    .ring-pct.compacted { color: var(--tone-ai-ink); }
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
      font-size: var(--tone-text-xs);
      font-weight: 500;
      color: var(--tone-ink-secondary);
      white-space: nowrap;
    }
    .ring-sub {
      font-size: var(--tone-text-xs);
      color: var(--tone-ink-faint);
      font-variant-numeric: tabular-nums;
      white-space: nowrap;
    }
    .ring-sub.warn { color: var(--tone-warning-ink); font-weight: 500; }
    .ring-sub.danger { color: var(--tone-danger-ink); font-weight: 500; }

    .card-foot {
      padding-top: 10px;
      border-top: 1px solid var(--tone-border-subtle);
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
      font-size: var(--tone-text-xs);
      color: var(--tone-ink-muted);
      font-variant-numeric: tabular-nums;
    }
    .card-foot .warn { color: var(--tone-warning-ink); font-weight: 500; }
    .card-foot .danger { color: var(--tone-danger-ink); font-weight: 500; }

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
      font-family: var(--tone-font-display);
      font-size: 24px;
      font-weight: 600;
      letter-spacing: var(--tone-tracking-display);
      color: var(--tone-ink);
      font-variant-numeric: tabular-nums;
      line-height: 1.15;
    }
    .big-of {
      font-size: var(--tone-text-xs);
      color: var(--tone-ink-muted);
      font-variant-numeric: tabular-nums;
    }
    .seg-bar {
      height: 4px;
      border-radius: var(--tone-radius-pill);
      background: var(--tone-control-track);
      overflow: hidden;
      display: flex;
    }
    .seg-bar > span {
      height: 100%;
      transition: width var(--tone-dur-surface) var(--tone-ease-out);
    }

    /* 100-dot Usage Grid (20x5, borderless on Radix Sand) */
    .dot-grid {
      display: grid;
      grid-template-columns: repeat(20, 1fr);
      gap: 4px;
      padding: 2px 0;
    }
    .dot-cell {
      aspect-ratio: 1;
      border-radius: var(--tone-radius-pill);
      background: var(--tone-control-track);
    }
    .dot-cell.filled {
      box-shadow: none;
    }

    /* Hairline Breakdown List */
    .bd-list {
      display: flex;
      flex-direction: column;
      border-top: 1px solid var(--tone-border-subtle);
      border-bottom: 1px solid var(--tone-border-subtle);
    }
    .bd-row {
      display: grid;
      grid-template-columns: 8px 1fr auto 42px;
      align-items: center;
      gap: 8px;
      font-size: var(--tone-text-xs);
      padding: 7px 2px;
      border-bottom: 1px solid var(--tone-border-subtle);
      transition: background-color var(--tone-dur-instant) var(--tone-ease-out);
    }
    .bd-row:last-child { border-bottom: 0; }
    .bd-row:hover { background: var(--tone-bg-hover); }
    .bd-swatch { width: 7px; height: 7px; border-radius: 2px; }
    .bd-swatch.rnd { border-radius: var(--tone-radius-pill); }
    .bd-swatch.free { background: transparent; border: 1.5px solid var(--tone-ink-faint); }
    .bd-name { color: var(--tone-ink); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .bd-tok { font-variant-numeric: tabular-nums; font-weight: 500; color: var(--tone-ink); text-align: right; }
    .bd-pct { font-variant-numeric: tabular-nums; color: var(--tone-ink-muted); text-align: right; font-size: var(--tone-text-xs); }
    .bd-muted { color: var(--tone-ink-muted); }

    /* Tone UI 4-Column KPI Strip (Instrument Sans 600 Tabular Values) */
    .kpi-strip {
      display: grid;
      grid-template-columns: repeat(4, minmax(0, 1fr));
      border: 1px solid var(--tone-border);
      border-radius: var(--tone-radius-lg);
      corner-shape: var(--tone-corner-shape);
      background: var(--tone-bg-surface);
      box-shadow: var(--tone-shadow-card);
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
      border-left: 1px solid var(--tone-border-subtle);
    }
    .kpi-cell .k {
      font-size: var(--tone-text-xs);
      font-weight: 500;
      color: var(--tone-ink-muted);
      white-space: nowrap;
      overflow: hidden;
      text-overflow: ellipsis;
    }
    .kpi-cell .v {
      font-family: var(--tone-font-display);
      font-size: 16.5px;
      font-weight: 600;
      letter-spacing: var(--tone-tracking-heading);
      color: var(--tone-ink);
      font-variant-numeric: tabular-nums;
      white-space: nowrap;
      overflow: hidden;
      text-overflow: ellipsis;
    }

    /* Interactive Context Curve */
    .curve-svg {
      width: 100%;
      height: 82px;
      display: block;
      overflow: visible;
    }

    /* Hairline Disclosure & Turn List (zero outer boxes) */
    .turn-list {
      display: flex;
      flex-direction: column;
      border-top: 1px solid var(--tone-border-subtle);
      border-bottom: 1px solid var(--tone-border-subtle);
    }
    .turn-item {
      border-bottom: 1px solid var(--tone-border-subtle);
      background: transparent;
      overflow: hidden;
    }
    .turn-item:last-child { border-bottom: 0; }
    .turn-item.standalone {
      border-top: 1px solid var(--tone-border-subtle);
      border-bottom: 1px solid var(--tone-border-subtle);
    }
    .turn-sum {
      list-style: none;
      display: grid;
      grid-template-columns: 28px 1fr auto auto auto;
      align-items: center;
      gap: 7px;
      padding: 8px 2px;
      border-radius: var(--tone-radius-sm);
      cursor: pointer;
      font-size: var(--tone-text-xs);
      font-variant-numeric: tabular-nums;
      transition: background-color var(--tone-dur-instant) var(--tone-ease-out);
    }
    .turn-item.standalone > .turn-sum {
      grid-template-columns: 1fr auto auto;
      gap: 8px;
      padding: 9px 2px;
    }
    .turn-sum::-webkit-details-marker { display: none; }
    .turn-sum:hover { background: var(--tone-bg-hover); }
    .fold-chev {
      display: inline-flex;
      align-items: center;
      color: var(--tone-ink-faint);
      transition: transform var(--tone-dur-panel) var(--tone-ease-out);
    }
    details[open] > .turn-sum .fold-chev { transform: rotate(180deg); }
    .turn-idx { font-weight: 500; color: var(--tone-ink-faint); font-size: var(--tone-text-xs); }
    .turn-snip { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--tone-ink); }
    .turn-delta { font-size: var(--tone-text-xs); color: var(--tone-ink-muted); }
    .turn-tps { font-weight: 500; color: var(--tone-ink); font-size: var(--tone-text-xs); }
    .turn-detail {
      border-top: 1px solid var(--tone-border-subtle);
      padding: 9px 10px;
      background: var(--tone-bg-subtle);
      border-radius: 0 0 var(--tone-radius-sm) var(--tone-radius-sm);
      display: flex;
      flex-direction: column;
      gap: 6px;
      font-size: var(--tone-text-xs);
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
    .td-kv .k { color: var(--tone-ink-muted); min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .td-kv .v { color: var(--tone-ink); font-weight: 500; flex: none; }
    .tool-row {
      display: flex;
      justify-content: space-between;
      gap: 8px;
      font-size: var(--tone-text-xs);
      padding: 4px 7px;
      border-radius: var(--tone-radius-sm);
      background: var(--tone-bg-surface);
    }
    .tool-name { color: var(--tone-ink); flex: none; }
    .tool-sum { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--tone-ink-muted); }
    .tool-tok { font-variant-numeric: tabular-nums; color: var(--tone-ink-secondary); flex: none; }

    /* Other Accounts: Recessed Mini-Ring Grid */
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
      border-radius: var(--tone-radius-md);
      corner-shape: var(--tone-corner-shape);
      background: var(--tone-bg-surface);
      border: 1px solid var(--tone-border);
      min-width: 0;
      transition:
        background-color var(--tone-dur-instant) var(--tone-ease-out),
        border-color var(--tone-dur-instant) var(--tone-ease-out);
    }
    .acct-row:hover { background: var(--tone-bg-hover); border-color: var(--tone-border-strong); }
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
      font-size: var(--tone-text-xs);
      font-weight: 500;
      color: var(--tone-ink);
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .acct-pct {
      font-size: var(--tone-text-xs);
      font-weight: 500;
      font-variant-numeric: tabular-nums;
      color: var(--tone-ink-secondary);
      flex: none;
    }
    .acct-pct.warn { color: var(--tone-warning-ink); }
    .acct-pct.danger { color: var(--tone-danger-ink); }

    /* Model Quota Inline Row inside Disclosure */
    .mq-row {
      display: grid;
      grid-template-columns: minmax(0, 1fr) 44px 32px auto;
      align-items: center;
      gap: 8px;
      padding: 5px 2px;
      font-size: var(--tone-text-xs);
      font-variant-numeric: tabular-nums;
    }
    .mq-row + .mq-row { border-top: 1px solid var(--tone-border-subtle); }
    .mq-name {
      color: var(--tone-ink);
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .mq-bar {
      height: 3.5px;
      border-radius: var(--tone-radius-pill);
      background: var(--tone-control-track);
      overflow: hidden;
    }
    .mq-bar > i {
      display: block;
      height: 100%;
      border-radius: inherit;
      background: var(--tone-info);
    }
    .mq-bar > i.warn { background: var(--tone-warning); }
    .mq-bar > i.danger { background: var(--tone-danger); }
    .mq-pct {
      text-align: right;
      font-weight: 500;
      color: var(--tone-ink);
    }
    .mq-pct.warn { color: var(--tone-warning-ink); }
    .mq-pct.danger { color: var(--tone-danger-ink); }
    .mq-reset {
      color: var(--tone-ink-faint);
      font-size: var(--tone-text-xs);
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
      border-radius: var(--tone-radius-md);
      corner-shape: var(--tone-corner-shape);
      background: var(--tone-bg-subtle);
      border: 1px solid var(--tone-border);
      font-size: var(--tone-text-xs);
      color: var(--tone-ink-secondary);
    }
    .banner-row.burning {
      background: var(--tone-warning-soft);
      border-color: transparent;
      color: var(--tone-warning-ink);
    }
    .banner-row.burning .c-kicker {
      color: var(--tone-warning-ink);
    }
    .banner-val {
      font-family: var(--tone-font-sans);
      font-variant-numeric: tabular-nums;
      font-weight: 500;
      color: var(--tone-ink);
      font-size: var(--tone-text-xs);
    }
    .banner-row.burning .banner-val { color: var(--tone-warning-ink); }

    /* 12-week Tone Monochrome Ink Activity Heatmap */
    .hm-wrap {
      display: grid;
      grid-template-columns: repeat(12, 1fr);
      gap: 3.5px;
    }
    .hm-col { display: grid; grid-template-rows: repeat(7, 1fr); gap: 3.5px; }
    .hm-cell {
      aspect-ratio: 1;
      border-radius: 3px;
      background: var(--tone-chart-seq-1);
      cursor: pointer;
      transition: transform var(--tone-dur-instant) var(--tone-ease-out);
    }
    .hm-cell:hover { transform: scale(1.12); }
    .hm-cell[data-l="1"] { background: var(--tone-chart-seq-2); }
    .hm-cell[data-l="2"] { background: var(--tone-chart-seq-3); }
    .hm-cell[data-l="3"] { background: var(--tone-chart-seq-4); }
    .hm-cell[data-l="4"] { background: var(--tone-chart-seq-5); }
    .hm-legend {
      display: flex;
      align-items: center;
      justify-content: flex-end;
      gap: 4px;
      font-size: var(--tone-text-xs);
      color: var(--tone-ink-faint);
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
      color: var(--tone-ink-muted);
      font-size: var(--tone-text-xs);
    }

    @media (prefers-reduced-motion: reduce) {
      .tip, .pop, .h-btn, .tab, .q-ring-arc, .seg-bar > span, .fold-chev, .hm-cell {
        transition-duration: 120ms !important;
      }
      .h-btn:active, .hm-cell:hover { transform: none !important; }
    }

    @media (forced-colors: active) {
      .tip, .pop, .card, .kpi-strip, .h-btn {
        border: 1px solid CanvasText;
      }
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

  function resolveHubBaseURL() {
    const raw = String(latestData?.hubUrl || '').trim();
    return raw ? raw.replace(/#.*$/, '').replace(/\/+$/, '') : '';
  }

  function zhBadge(raw) {
    const s = String(raw || '').trim();
    if (!s || /^main$/i.test(s)) return currentLang === 'en' ? 'Main' : '主窗口';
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
    const s = String(state || '').toLowerCase();
    if (currentLang === 'en') {
      if (s === 'waiting' || s === 'waiting_approval') return 'Waiting';
      if (s === 'running') return 'Running';
      if (s === 'offline') return 'Offline';
      return 'Idle';
    }
    if (stateLabel && hasChinese(stateLabel)) return String(stateLabel).trim();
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
        ? (currentLang === 'en' ? 'W' : '周')
        : /day|daily|24\s*-?\s*h|日/i.test(winRaw)
          ? (currentLang === 'en' ? 'D' : '日')
          : /month|30\s*-?\s*d|月/i.test(winRaw)
            ? (currentLang === 'en' ? 'M' : '月')
            : '';
    if (grp && win) return `${grp} ${win}`;
    return grp || win || (currentLang === 'en' ? 'Quota' : '配额');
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
    const en = currentLang === 'en';
    if (/five\s*hour|5\s*-?\s*h(our)?s?|5\s*小时/i.test(combined)) return en ? '5h' : '5小时';
    if (/week(ly)?|7\s*-?\s*d(ay)?s?|周配额|周限额|每周/i.test(combined)) return en ? 'Weekly' : '周配额';
    if (/day|daily|24\s*-?\s*h|日配额/i.test(combined)) return en ? 'Daily' : '日配额';
    if (/month(ly)?|30\s*-?\s*d|月配额/i.test(combined)) return en ? 'Monthly' : '月配额';
    if (en) return 'Quota';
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
    if (pct >= 92) return { cls: 'danger', tone: 'danger', stroke: 'var(--tone-danger)' };
    if (pct >= (warnPct || 80)) return { cls: 'danger', tone: 'danger', stroke: 'var(--tone-danger)' };
    if (pct >= 60) return { cls: 'warn', tone: 'warn', stroke: 'var(--tone-warning)' };
    if (compacted) return { cls: 'compacted', tone: 'compacted', stroke: 'var(--tone-ai)' };
    return { cls: '', tone: 'ctx', stroke: 'var(--tone-info)' };
  }

  function quotaColorTier(pct, exhaustSoon) {
    if (pct < 0) return { cls: '', tone: '', stroke: 'var(--tone-ink-faint)' };
    if (pct <= 15) return { cls: 'danger', tone: 'danger', stroke: 'var(--tone-danger)' };
    if (pct <= 35 || exhaustSoon) return { cls: 'warn', tone: 'warn', stroke: 'var(--tone-warning)' };
    return { cls: 'ok', tone: '', stroke: 'var(--tone-info)' };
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
        const minsEmpty = Number(chosen.b.minutesUntilEmpty || 0);
        const hrsEmpty = Number(chosen.b.hoursUntilEmpty || 0);
        const soon = Boolean(chosen.b.exhaustsBeforeReset && (minsEmpty > 0 || hrsEmpty > 0) && (chosen.pct <= 50 || (minsEmpty > 0 ? minsEmpty <= 360 : hrsEmpty <= 6)));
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
  let currentLang = 'zh';
  let convCache = new Map(); // cascadeId -> { detail, context, fetchedAt }
  let convFetchCtrl = null;
  let convFetchSeq = 0;
  let composerCidCache = new WeakMap(); // footerEl -> { cid, urlCid, checkedAt }
  let lastObservedUrlCid = '';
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
  let lastTopbarFp = '';
  let lastTopbarLang = '';
  let lastComposerCount = -1;
  const sharedSheetCache = new Map();

  function getConstructedSheet(cssText) {
    if (typeof CSSStyleSheet === 'undefined') return null;
    let sheet = sharedSheetCache.get(cssText);
    if (!sheet) {
      sheet = new CSSStyleSheet();
      sheet.replaceSync(cssText);
      sharedSheetCache.set(cssText, sheet);
    }
    return sheet;
  }

  function createShadowHost(tag, id, css) {
    const host = document.createElement(tag);
    if (id) host.id = id;
    host.setAttribute('data-theme', currentTheme);
    host.setAttribute('data-tone-mode', currentTheme);
    const shadow = host.attachShadow({ mode: 'open' });
    let styled = false;
    try {
      if (typeof CSSStyleSheet !== 'undefined' && shadow.adoptedStyleSheets) {
        const baseSheet = getConstructedSheet(THEME_VARS_CSS);
        const partSheet = getConstructedSheet(css);
        if (baseSheet && partSheet) {
          shadow.adoptedStyleSheets = [baseSheet, partSheet];
          styled = true;
        }
      }
    } catch {}
    if (!styled) {
      const st = document.createElement('style');
      st.textContent = THEME_VARS_CSS + css;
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
      if (h.getAttribute?.('data-tone-mode') !== next) h.setAttribute?.('data-tone-mode', next);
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
    wrap.className = 'tone-app';
    wrap.innerHTML = `
      <div class="tip tone-glass-floating" id="tip" role="tooltip">
        <div class="tip-title"><span id="tip-t"></span><span id="tip-tag"></span></div>
        <div class="tip-hero" id="tip-hero"></div>
        <div class="tip-sub" id="tip-sub"></div>
      </div>
      <div class="pop tone-glass-floating" id="pop" role="dialog" aria-label="AgyMate">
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
                <circle cx="12" cy="12" r="1.25" fill="currentColor" fill-opacity="0.55"/>
              </svg>
              <span class="acct-meta" id="pop-acct">未登录</span>
              <span class="pill-tag" id="pop-badge">主窗口</span>
              <span class="tone-badge state-tag" id="pop-state"><i></i><span id="pop-state-txt">空闲</span></span>
            </div>
            <div class="head-acts">
              <button type="button" class="tone-btn tone-focus h-btn icon-only" id="pop-refresh" title="刷新" aria-label="刷新">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.55" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 4v5h-5"/></svg>
              </button>
              <button type="button" class="tone-btn tone-focus h-btn" id="pop-sidecar" title="打开侧栏">侧栏</button>
              <a class="tone-btn tone-focus h-btn primary" id="pop-console" href="#" target="_blank" rel="noopener noreferrer">控制台</a>
            </div>
          </div>
          <div class="tabs" role="tablist">
            <button type="button" class="tone-focus tab" data-tab="context">上下文</button>
            <button type="button" class="tone-focus tab" data-tab="turns">轮次</button>
            <button type="button" class="tone-focus tab" data-tab="quota">配额</button>
            <button type="button" class="tone-focus tab" data-tab="heatmap">用量</button>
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
    const hubURL = resolveHubBaseURL();
    try {
      const root = document.getElementById('root') || document.querySelector('#app, body > div');
      const fk = root ? Object.keys(root).find((k) => k.startsWith('__reactFiber$') || k.startsWith('__reactContainer$')) : null;
      if (fk) {
        const q = [root[fk]];
        const visited = new Set();
        let featCtx = null;
        while (q.length && visited.size < 4500) {
          const f = q.shift();
          if (!f || visited.has(f)) continue;
          visited.add(f);
          const v = f.memoizedProps?.value;
          if (v && typeof v === 'object') {
            if (typeof v.get === 'function' && Array.isArray(v.featureNames) && v.featureNames.length > 0 && !featCtx) {
              featCtx = v;
              break;
            }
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
    if (hubURL) window.open(hubURL + '/?mode=sidecar', '_blank', 'noopener,noreferrer');
  }

  // ---- Async Deep Conversation Fetch (/api/conversation) ----
  function maybeFetchConversation(cascadeId, force) {
    const hubURL = resolveHubBaseURL();
    if (typeof fetch !== 'function' || !hubURL || !cascadeId || cascadeId === '__draft__') return;
    const cached = convCache.get(cascadeId);
    if (!force && cached && Date.now() - cached.fetchedAt < 3500) return;

    if (convFetchCtrl) {
      try { convFetchCtrl.abort(); } catch {}
      convFetchCtrl = null;
    }
    const seq = ++convFetchSeq;
    const ctrl = typeof AbortController === 'function' ? new AbortController() : null;
    convFetchCtrl = ctrl;
    const timeoutId = ctrl ? setTimeout(() => {
      try { ctrl.abort(); } catch {}
    }, 6000) : null;

    const query = `cascadeId=${encodeURIComponent(cascadeId)}`
      + (latestData?.instanceId ? `&instance=${encodeURIComponent(latestData.instanceId)}` : '');

    fetch(`${hubURL}/api/conversation?${query}`, ctrl ? { mode: 'cors', signal: ctrl.signal } : { mode: 'cors' })
      .then((r) => (r.ok ? r.json() : null))
      .then((payload) => {
        if (seq !== convFetchSeq || !payload || !payload.ok) return;
        convCache.set(cascadeId, {
          fetchedAt: Date.now(),
          context: payload.context || null,
          detail: payload.detail || null,
        });
        if (popoverOpen && popoverCascadeId === cascadeId) renderPopover();
      })
      .catch(() => {})
      .finally(() => {
        if (timeoutId) clearTimeout(timeoutId);
        if (convFetchCtrl === ctrl) convFetchCtrl = null;
      });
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
    const H = 80;
    const padL = 4;
    const padR = 4;
    const padT = 8;
    const padB = 18;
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
      .map((p) => `<line x1="${p.x.toFixed(1)}" y1="${padT}" x2="${p.x.toFixed(1)}" y2="${padT + innerH}" stroke="var(--tone-ai)" stroke-width="1" stroke-dasharray="3 2"></line>`)
      .join('');
    const dots = pts
      .map((p, idx) => {
        const isLast = idx === pts.length - 1;
        const isBust = p.t.cacheBust && p.t.cacheBustReason !== 'compaction';
        const fill = isBust ? 'var(--tone-danger-ink)' : p.t.compacted ? 'var(--tone-ai)' : 'var(--tone-accent)';
        const r = (isBust || p.t.spike) ? 3.0 : (isLast ? 2.8 : 1.9);
        const flag = isBust ? ' · 缓存断崖' : (p.t.spike ? ' · 膨胀拐点' : '');
        return `<circle cx="${p.x.toFixed(1)}" cy="${p.y.toFixed(1)}" r="${r}" fill="${fill}"><title>第 ${p.t.turn} 轮 · ${fmtTok(p.t.promptTokens)}${p.t.tps ? ` · ${p.t.tps} t/s` : ''}${flag}</title></circle>`;
      })
      .join('');

    return `
      <svg class="curve-svg" viewBox="0 0 ${W} ${H}">
        <defs>
          <linearGradient id="agyCurveGrad" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stop-color="var(--tone-accent)" stop-opacity="0.16"></stop>
            <stop offset="100%" stop-color="var(--tone-accent)" stop-opacity="0.01"></stop>
          </linearGradient>
        </defs>
        <line x1="${padL}" y1="${(padT + innerH * 0.5).toFixed(1)}" x2="${W - padR}" y2="${(padT + innerH * 0.5).toFixed(1)}" stroke="var(--tone-border-subtle)" stroke-width="1" stroke-dasharray="2 3"></line>
        ${compactMarkers}
        <polygon points="${area}" fill="url(#agyCurveGrad)"></polygon>
        <polyline fill="none" stroke="var(--tone-accent)" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" points="${poly}"></polyline>
        ${dots}
        <text x="${padL}" y="${H - 2}" font-size="12" fill="var(--tone-ink-faint)">#${turns[0].turn}</text>
        <text x="${W - padR}" y="${H - 2}" font-size="12" text-anchor="end" fill="var(--tone-ink-faint)">#${turns[turns.length - 1].turn}</text>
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
      { id: 'system', lbl: '系统与工具', color: 'var(--tone-chart-5)', tok: segs.system },
      { id: 'custom', lbl: '规则与技能', color: 'var(--tone-chart-4)', tok: segs.custom },
      { id: 'user', lbl: '用户输入', color: 'var(--tone-chart-1)', tok: segs.user },
      { id: 'agent', lbl: '模型与思考', color: 'var(--tone-chart-2)', tok: segs.agent },
      { id: 'tool', lbl: '工具输出', color: 'var(--tone-chart-3)', tok: segs.tool },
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
      const col = segMeta.find((s) => s.id === cat)?.color || 'var(--tone-chart-5)';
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
      <div class="tone-card card" data-slot="card">
        <div class="card-h">
          <span class="c-title" data-no-i18n="1" title="${esc(title)}">${esc(title)}</span>
          ${tagTxt ? `<span class="tone-badge badge-mini ${badgeCls}"${compacted ? '' : ' data-no-i18n="1"'}>${esc(tagTxt)}</span>` : ''}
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
            <span class="bd-name bd-muted">剩余空间</span>
            <span class="bd-tok bd-muted">${fmtTok(freeTok)}</span>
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
            <span class="turn-snip" data-no-i18n="1" title="${esc(snip)}">${esc(snip)}</span>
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
              <div class="tool-row" data-no-i18n="1">
                <span class="mono tool-name">${esc(tl.name)}</span>
                <span class="tool-sum">${esc(tl.summary || '')}</span>
                <span class="tool-tok">${tl.tokens > 0 ? fmtTok(tl.tokens) : ''}</span>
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
        const minsEmpty = Number(b.minutesUntilEmpty || 0);
        const hrsEmpty = Number(b.hoursUntilEmpty || 0);
        const exhaustSoon = Boolean(!b.disabled && b.exhaustsBeforeReset && (minsEmpty > 0 || hrsEmpty > 0) && (pct <= 50 || (minsEmpty > 0 ? minsEmpty <= 360 : hrsEmpty <= 6)));
        const tier = quotaColorTier(pct, exhaustSoon);
        const resetShort = fmtResetShort(b.resetLeft);
        const resetLong = zhResetLeft(b.resetLeft);
        let etaShort = '';
        let etaLong = '';
        if (exhaustSoon) {
          if (minsEmpty > 0 && minsEmpty < 90) {
            etaShort = `余 ~${Math.max(1, Math.round(minsEmpty))}m`;
            etaLong = `${Math.max(1, Math.round(minsEmpty))}m`;
          } else if (hrsEmpty > 0 && hrsEmpty < 1.5) {
            const m = Math.max(1, Math.round(hrsEmpty * 60));
            etaShort = `余 ~${m}m`;
            etaLong = `${m}m`;
          } else {
            etaShort = `余 ~${hrsEmpty < 10 ? hrsEmpty.toFixed(1) : Math.round(hrsEmpty)}h`;
            etaLong = `${hrsEmpty.toFixed(1)}h`;
          }
        }
        const sub = b.disabled
          ? '受限'
          : exhaustSoon
            ? etaShort
            : (resetShort ? `${resetShort}↻` : (data.cachedQuota ? '缓存' : ''));
        const subCls = b.disabled ? '' : (exhaustSoon ? 'warn' : (pct <= 0.1 ? 'danger' : ''));
        const tipParts = [
          b.name || shortBucketLabel(b),
          pct <= 0.1 ? '已用完' : `${pct >= 99.95 ? '100' : pct.toFixed(1).replace(/\.0$/, '')}%`,
        ];
        if (resetLong) tipParts.push(resetLong);
        else if (data.cachedQuota) tipParts.push('离线快照');
        if (exhaustSoon && etaLong) {
          let clock = '';
          if (Number(b.exhaustAtUnix || 0) > 0) {
            try {
              clock = new Date(Number(b.exhaustAtUnix) * 1000).toLocaleTimeString(currentLang === 'en' ? 'en-US' : 'zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false });
            } catch {}
          }
          tipParts.push(`预计 ${etaLong} 后耗尽${clock ? ` (${clock})` : ''}`);
        }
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
        <div class="tone-card card" data-slot="card">
          ${hasCardHead ? `
            <div class="card-h">
              <span class="c-kicker">当前配额</span>
              <div class="card-head-right">
                ${planShort ? `<span class="plan-tag" title="${esc(data.planName || '')}">${esc(planShort)}</span>` : ''}
                ${data.cachedQuota ? '<span class="tone-badge badge-mini">离线快照</span>' : ''}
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
        <details class="turn-item standalone" data-detail-key="models">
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
                  <span class="mq-name" data-no-i18n="1">${esc(m.label)}</span>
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
          <span class="c-kicker">Colab</span>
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
            <i style="background:var(--tone-chart-seq-1)"></i>
            <i style="background:var(--tone-chart-seq-2)"></i>
            <i style="background:var(--tone-chart-seq-3)"></i>
            <i style="background:var(--tone-chart-seq-4)"></i>
            <i style="background:var(--tone-chart-seq-5)"></i>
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
    stTag.className = 'tone-badge state-tag ' + zhStateClass(data.state);
    s.getElementById('pop-state-txt').textContent = zhStateText(data.state, data.stateLabel);
    const plan = shortPlan(data.planName);
    const acctEl = s.getElementById('pop-acct');
    acctEl.textContent = shortAcctName(data.account);
    acctEl.title = [data.account || '未登录', plan].filter(Boolean).join(' · ');
    const baseHub = resolveHubBaseURL();
    const deepHash = activeTab === 'heatmap' ? '#telemetry' : (activeTab === 'context' || activeTab === 'turns') ? '#sessions' : '#overview';
    const consoleLink = s.getElementById('pop-console');
    if (baseHub) {
      consoleLink.href = baseHub + deepHash;
      consoleLink.style.display = '';
    } else {
      consoleLink.removeAttribute?.('href');
      consoleLink.style.display = 'none';
    }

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
    const key = currentLang + '|' + activeTab + '|' + cid + '|' + bodyHTML;
    if (key !== lastPopBodyKey) {
      const openTurns = new Set();
      const openDetails = new Set();
      bodyEl.querySelectorAll('details[data-turn][open]').forEach((d) => openTurns.add(d.getAttribute('data-turn')));
      bodyEl.querySelectorAll('details[data-detail-key][open]').forEach((d) => openDetails.add(d.getAttribute('data-detail-key')));
      lastPopBodyKey = key;
      bodyEl.innerHTML = bodyHTML;
      if (openTurns.size > 0) {
        bodyEl.querySelectorAll('details[data-turn]').forEach((d) => {
          if (openTurns.has(d.getAttribute('data-turn'))) d.open = true;
        });
      }
      if (openDetails.size > 0) {
        bodyEl.querySelectorAll('details[data-detail-key]').forEach((d) => {
          if (openDetails.has(d.getAttribute('data-detail-key'))) d.open = true;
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
      tb.className = 'tone-app tb';
      tb.innerHTML = `
        <button type="button" class="tone-btn tone-focus unit" id="u-inst" title="账号与状态">
          <span class="dot" id="tb-dot"></span>
          <span class="inst-lbl" id="tb-badge">主窗口</span>
        </button>
        <span class="div" id="d-1"></span>
        <button type="button" class="tone-btn tone-focus unit" id="u-quota" title="配额">
          <svg class="ring-svg" viewBox="0 0 18 18" aria-hidden="true">
            <circle class="ring-track" cx="9" cy="9" r="${RING_R}" fill="none" stroke-width="2"></circle>
            <circle class="ring-fill" id="tb-q-ring" cx="9" cy="9" r="${RING_R}" fill="none" stroke-width="2" stroke-linecap="round" transform="rotate(-90 9 9)"></circle>
          </svg>
          <span class="lbl" id="tb-q-lbl">5小时</span>
          <span class="val" id="tb-q-val">--</span>
          <span class="alert-pill" id="tb-q-alert"></span>
        </button>
        <button type="button" class="tone-btn tone-focus unit" id="u-ctx" title="上下文">
          <svg class="ring-svg" viewBox="0 0 18 18" aria-hidden="true">
            <circle class="ring-track" cx="9" cy="9" r="${RING_R}" fill="none" stroke-width="2"></circle>
            <circle class="ring-fill" id="tb-c-ring" cx="9" cy="9" r="${RING_R}" fill="none" stroke-width="2" stroke-linecap="round" transform="rotate(-90 9 9)"></circle>
          </svg>
          <span class="lbl">上下文</span>
          <span class="val" id="tb-c-val">--</span>
        </button>
        <span class="div" id="d-2"></span>
        <button type="button" class="tone-btn tone-focus unit" id="u-speed" title="生成速度">
          <span class="bolt" aria-hidden="true">
            <svg width="12" height="12" viewBox="0 0 24 24" fill="currentColor"><path d="M13 2 4 14h7l-1 8 10-12h-7l0-8z"/></svg>
          </span>
          <span class="val" id="tb-tps">-- t/s</span>
        </button>
        <button type="button" class="tone-btn tone-focus unit" id="u-cost" title="今日消费">
          <span class="val" id="tb-cost">$0.00</span>
        </button>
        <button type="button" class="tone-btn tone-focus unit icon-btn" id="u-console" title="打开控制台">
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
            const hubURL = resolveHubBaseURL();
            if (hubURL) window.open(hubURL, '_blank', 'noopener,noreferrer');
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
        tag: resolveHubBaseURL().replace(/^https?:\/\//, ''),
        hero: currentLang === 'en' ? 'Open Console' : '打开控制台',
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

      const nowMs = Date.now();
      let cachedCid = composerCidCache.get(footer);
      let cid;
      if (cachedCid && cachedCid.urlCid === urlCid && (cachedCid.cid || nowMs - cachedCid.checkedAt < 2000)) {
        cid = cachedCid.cid;
      } else {
        cid = resolveComposerPaneCascadeId(footer);
        composerCidCache.set(footer, { cid, urlCid, checkedAt: nowMs });
      }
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
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'tone-app tone-btn tone-focus cap';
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
            `${tps > 0 ? `${tps.toFixed(1)} t/s · ` : ''}${cur.lastTtftMs ? `TTFT ${fmtMs(cur.lastTtftMs)} · ` : ''}缓存 ${Math.round(cur.cacheHitRate ?? latestData.cacheHitRate ?? 0)}%`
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
    if (!s) return false;

    const stCls = zhStateClass(data.state);
    const badgeTxt = zhBadge(data.badge);
    const q = pickCapsuleQuota(data);
    const cid = getUrlCascadeId() || data.activeCascadeId;
    const c = (cid && data.cascadeContexts?.[cid]) || null;
    const cMax = Number(c?.max ?? data.contextMax ?? 0);
    const cPct = cMax > 0 ? Math.max(0, Math.min(100, Number(c?.pct ?? data.contextPct ?? 0))) : 0;
    const cComp = Boolean(c?.compacted ?? data.compacted);
    const tps = Number(c?.lastTps || data.lastTps || 0);
    const costTxt = String(data.todayCostLabel || '$0.00');

    const fp = [
      stCls, badgeTxt,
      q ? `${q.label}:${Math.round(q.pct)}:${q.exhausting ? 1 : 0}` : 'none',
      cMax > 0 ? `${Math.round(cPct)}:${cComp ? 1 : 0}:${data.contextWarnPct || 80}` : 'idle',
      tps > 0 ? tps.toFixed(1) : '--',
      costTxt,
    ].join('|');
    if (lastTopbarFp === fp) return false;
    lastTopbarFp = fp;

    const dot = s.getElementById('tb-dot');
    dot.className = 'dot' + (stCls ? ' ' + stCls : '');
    s.getElementById('tb-badge').textContent = badgeTxt;

    // Quota ring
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
      setRingStroke(s.getElementById('tb-q-ring'), 0, 'var(--tone-ink-muted)');
      qLblEl.textContent = '配额';
      qValEl.textContent = '--';
      qValEl.className = 'val';
      qAlert.classList.remove('on');
    }

    // Context ring (isolated per URL conversation)
    const cValEl = s.getElementById('tb-c-val');
    if (cMax > 0) {
      const cTier = contextColorTier(cPct, data.contextWarnPct, cComp);
      setRingStroke(s.getElementById('tb-c-ring'), cPct, cTier.stroke);
      cValEl.textContent = `${Math.round(cPct)}%`;
      cValEl.className = 'val' + (cTier.cls === 'orange' ? ' warn' : cTier.cls ? ' ' + cTier.cls : '');
    } else {
      setRingStroke(s.getElementById('tb-c-ring'), 0, 'var(--tone-ink-muted)');
      cValEl.textContent = '空闲';
      cValEl.className = 'val';
    }

    // Generation Speed & Cost
    s.getElementById('tb-tps').textContent = tps > 0 ? `${tps.toFixed(1)} t/s` : '-- t/s';
    s.getElementById('tb-cost').textContent = costTxt;
    return true;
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
      const liveComposerFooters = typeof document.getElementsByClassName === 'function'
        ? document.getElementsByClassName('agy-composer-footer')
        : null;
      domObserver = new MutationObserver(() => {
        // Strict O(1) guard BEFORE any heavy querySelector / findTitlebarAndToolbar():
        // streaming LLM output fires dozens of childList mutations per second. Skip relayout
        // completely unless our HUD detached, URL changed, composer count changed, or popover is open.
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
        const curUrlCid = getUrlCascadeId();
        const urlChanged = curUrlCid !== lastObservedUrlCid;
        if (urlChanged) lastObservedUrlCid = curUrlCid;
        const curFooterCount = liveComposerFooters ? liveComposerFooters.length : -1;
        const footerChanged = curFooterCount !== lastComposerCount;
        if (footerChanged) lastComposerCount = curFooterCount;
        if (!urlChanged && !footerChanged && !popoverOpen) {
          return;
        }
        if (relayoutRAF || domRelayoutTimer) return;
        const now = Date.now();
        const throttleMs = (popoverOpen || urlChanged || footerChanged) ? 280 : 900;
        if (urlChanged || footerChanged || now - lastDomRelayoutAt >= throttleMs) {
          lastDomRelayoutAt = now;
          scheduleRelayout();
        } else {
          // Trailing debounce ensures React remount bursts heal cleanly after throttling.
          domRelayoutTimer = setTimeout(() => {
            domRelayoutTimer = null;
            lastDomRelayoutAt = Date.now();
            scheduleRelayout();
          }, 220);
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
    // Exact static-label lookup + strictly anchored dynamic HUD tooltip patterns
    // (never broad substring substitutions that can corrupt user conversation titles).
    let translated = HUD_EN_EXACT[trimmed];
    if (!translated) {
      translated = trimmed
        .replace(/^余 ~(\d+m|[\d.]+h)$/, '~$1 left')
        .replace(/^约 ([\d.]+h)$/, '~$1 left')
        .replace(/^预计 (\d+m|[\d.]+h) 后耗尽 \(([^)]+)\)$/, 'Empty in ~$1 ($2)')
        .replace(/^预计 (\d+m|[\d.]+h) 后耗尽$/, 'Empty in ~$1')
        .replace(/^按当前速率预计 ([\d.]+) 小时用完$/, 'Empty in ~$1h at current pace')
        .replace(/^上下文 · (.+)$/, 'Context · $1')
        .replace(/^当前模型$/, 'Active model')
        .replace(/^已用完$/, 'Exhausted')
        .replace(/^Gemini 周$/, 'Gemini W')
        .replace(/^Claude 周$/, 'Claude W')
        .replace(/^Gemini 日$/, 'Gemini D')
        .replace(/^Claude 日$/, 'Claude D')
        .replace(/^最低 (\d+%)$/, 'Lowest $1')
        .replace(/^(.+)后重置$/, 'Resets in $1')
        .replace(/^(.*·\s*)?缓存 (\d+%)$/, (_, p, pct) => `${p || ''}Cache ${pct}`)
        .replace(/^(\d{4}-\d{2}-\d{2}) · (\d+) 次 · (.+)$/, '$1 · $2 calls · $3');
      if (translated === trimmed) return raw;
    }
    const lead = raw.match(/^\s*/)[0];
    const trail = raw.match(/\s*$/)[0];
    return lead + translated + trail;
  }

  function isSkippedI18nNode(el) {
    let cur = el;
    while (cur) {
      if (cur.nodeType === 1 && cur.hasAttribute && cur.hasAttribute('data-no-i18n')) return true;
      cur = cur.parentElement;
    }
    return false;
  }

  function localizeShadowTree(root, lang) {
    if (!root || lang !== 'en' || typeof document.createTreeWalker !== 'function' || typeof NodeFilter === 'undefined') return;
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
    let n;
    while ((n = walker.nextNode())) {
      if (n.nodeType === 3) {
        const p = n.parentElement;
        if (!p || p.tagName === 'STYLE' || p.tagName === 'SCRIPT' || isSkippedI18nNode(p)) continue;
        const next = translateHudText(n.nodeValue || '');
        if (next !== n.nodeValue) n.nodeValue = next;
      } else if (n.nodeType === 1 && n.hasAttribute('title') && !isSkippedI18nNode(n)) {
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
    const langChanged = hudLang !== currentLang;
    currentLang = hudLang;
    ensureGlobalListeners();
    applyThemeToAllHosts(false);
    const topHost = ensureTopbarHost(data.position);
    const topChanged = renderTopbar(topHost, data);
    if (hudLang === 'en' && topHost && topHost.shadowRoot && (topChanged || langChanged || lastTopbarLang !== hudLang)) {
      localizeShadowTree(topHost.shadowRoot, hudLang);
      lastTopbarLang = hudLang;
    } else if (hudLang !== 'en') {
      lastTopbarLang = hudLang;
    }
    syncComposerCapsules(data);
    if (hudLang === 'en' && (topChanged || langChanged)) {
      for (const ch of document.querySelectorAll(`[${COMPOSER_ATTR}]`)) {
        if (ch.shadowRoot) localizeShadowTree(ch.shadowRoot, hudLang);
      }
    }
    if (popoverOpen) {
      rebindDetachedAnchor();
      const prevPopKey = lastPopBodyKey;
      renderPopover();
      if (hudLang === 'en' && (lastPopBodyKey !== prevPopKey || langChanged)) {
        const ov = document.getElementById(OVERLAY_ID);
        if (ov && ov.shadowRoot) localizeShadowTree(ov.shadowRoot, hudLang);
      }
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
    if (convFetchCtrl) {
      try { convFetchCtrl.abort(); } catch {}
      convFetchCtrl = null;
    }
    convCache.clear();
    composerCidCache = new WeakMap();
    popoverOpen = false;
    popoverAnchorEl = null;
    tipTargetEl = null;
    latestData = null;
    lastPopBodyKey = '';
    lastTopbarFp = '';
    lastTopbarLang = '';
    lastComposerCount = -1;
    lastObservedUrlCid = '';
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
