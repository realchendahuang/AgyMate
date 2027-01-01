'use strict';

(function () {
  const NS = (window.__agymate = window.__agymate || {});
  const {
    $,
    esc,
    isEnglishUI,
    fmtMoney,
    fmtTokens,
    localizePresetLabel,
  } = NS;
  const getState = () => NS.state || {};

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
  const rep = getState().telemetry?.report || {};
  const sum = rep.summary || {};
  const roi = rep.monthRoi || {};
  const dark = getState().recapTheme === 'dark';
  const hideProj = !!getState().recapRedact;
  const en = isEnglishUI();

  const pal = readRecapPalette(dark);
  const { bg, cardBg, recessed, border, ink, inkSub, inkMuted, accent, dotColor, heat, success, fontDisplay, fontSans, fontMono } = pal;

  const W = 800;
  const H = 460;
  const tr = (s, enFallback = '') => {
    const out = (window.AgyI18n && typeof window.AgyI18n.t === 'function') ? window.AgyI18n.t(s) : s;
    return (en && out === s && enFallback) ? enFallback : out;
  };
  const pLabelRaw = localizePresetLabel(rep.presetLabel, getState().preset);
  const pLabel = tr(pLabelRaw);
  const titleTxt = tr('Antigravity 用量复盘', 'Antigravity Usage Recap');
  const subTxt = `${pLabel} · ${tr('100% 本地只读遥测', 'Local Read-Only Telemetry')}`;

  const roiTxt = roi.subUsd > 0 && roi.roiMultiple > 0
    ? `${roi.roiMultiple.toFixed(1)}×`
    : fmtMoney(roi.allMonthUsd || sum.totalUsd || 0);
  const roiLbl = roi.subUsd > 0
    ? tr('本月回本倍率', 'Monthly ROI')
    : tr('本月累计', 'This Month');

  const kpis = [
    { k: tr(`${pLabel}等效费用`, 'Equivalent Value'), v: fmtMoney(sum.totalUsd || 0), sub: `${(sum.calls || 0).toLocaleString()} ${tr('次调用', 'calls')}`, accent: ink },
    { k: tr('缓存省下', 'Saved by Cache'), v: fmtMoney(sum.savedByCacheUsd || 0), sub: `${(sum.cacheHitRate || 0).toFixed(1)}% ${tr('命中率', 'hit rate')}`, accent: success },
    { k: tr('总 Tokens', 'Total Tokens'), v: fmtTokens(sum.totalTokens || 0), sub: `${fmtTokens(sum.inputTokens || 0)} in · ${fmtTokens(sum.outputTokens || 0)} out`, accent: ink },
    { k: roiLbl, v: roiTxt, sub: roi.subUsd > 0 ? `${fmtMoney(roi.allMonthUsd || 0)} / ${fmtMoney(roi.subUsd)}` : tr('月度汇总', 'All accounts'), accent },
  ];

  const kpiCards = kpis.map((item, idx) => {
    const x = 36 + idx * 184;
    return `
      <rect x="${x}" y="96" width="172" height="92" rx="14" fill="${cardBg}" stroke="${border}" stroke-width="1"/>
      <text x="${x + 14}" y="118" font-family="${esc(fontSans)}" font-size="12" font-weight="500" fill="${esc(inkMuted)}">${esc(item.k)}</text>
      <text x="${x + 14}" y="152" font-family="${esc(fontDisplay)}" font-size="24" font-weight="600" letter-spacing="-0.02em" fill="${esc(item.accent)}">${esc(item.v)}</text>
      <text x="${x + 14}" y="174" font-family="${esc(fontSans)}" font-size="12" fill="${esc(inkSub)}">${esc(item.sub)}</text>`;
  }).join('');

  const days = (getState().heatmap?.days || []).slice(-182);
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
    ? `${tr('活跃项目', 'Top Projects')}: ${topProj.map((w) => `${w.name} (${fmtMoney(w.totalUsd || 0)})`).join(' · ')}`
    : tr('隐私脱敏摘要 · 不含账号邮箱与本机路径', 'Privacy-safe summary · No account emails or local paths included');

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
    <text x="36" y="216" font-family="${esc(fontSans)}" font-size="12" font-weight="600" fill="${esc(inkMuted)}">${esc(tr('26 周活跃热力', '26-Week Activity'))}</text>
    ${hmCells || `<text x="36" y="264" font-family="${esc(fontSans)}" font-size="12" fill="${esc(inkMuted)}">${esc(tr('暂无热力数据', 'No activity data yet'))}</text>`}
    <text x="412" y="216" font-family="${esc(fontSans)}" font-size="12" font-weight="600" fill="${esc(inkMuted)}">${esc(tr('主力模型', 'Top Models'))}</text>
    ${modelRows || `<text x="412" y="252" font-family="${esc(fontSans)}" font-size="12" fill="${esc(inkMuted)}">${esc(tr('当前区间暂无模型记录', 'No model usage in this period'))}</text>`}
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

  Object.assign(NS, {
    readRecapPalette,
    buildRecapSVG,
    renderRecapPreview,
    svgToPngBlob,
  });
})();
