'use strict';

(function () {
  const NS = (window.__agymate = window.__agymate || {});
  const { $, esc, humanizeError } = NS;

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


let activePopField = null;
let activePopOptions = [];
let activePopOnPick = null;
let activePopFocusIdx = -1;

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


  function getActiveTipTarget() {
    return activeTipTarget;
  }

  function isModalBusy() {
    return modalBusy;
  }

  function setModalBusy(busy) {
    modalBusy = !!busy;
  }

  function runActiveConfirm() {
    if (activeConfirmAction) activeConfirmAction();
  }

  function handlePopKeydown(e) {
    const popHost = $('pop-host');
    if (!popHost || popHost.hidden || activePopOptions.length === 0) return false;
    if (e.key === 'Escape') {
      e.preventDefault();
      closePop(true);
      return true;
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      activePopFocusIdx = (activePopFocusIdx + 1) % activePopOptions.length;
      updatePopFocusVisual();
      return true;
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault();
      activePopFocusIdx = (activePopFocusIdx - 1 + activePopOptions.length) % activePopOptions.length;
      updatePopFocusVisual();
      return true;
    }
    if (e.key === 'Home') {
      e.preventDefault();
      activePopFocusIdx = 0;
      updatePopFocusVisual();
      return true;
    }
    if (e.key === 'End') {
      e.preventDefault();
      activePopFocusIdx = activePopOptions.length - 1;
      updatePopFocusVisual();
      return true;
    }
    if (e.key === 'Enter' || e.key === ' ') {
      if (activePopFocusIdx >= 0 && activePopFocusIdx < activePopOptions.length) {
        e.preventDefault();
        const picked = activePopOptions[activePopFocusIdx];
        const cb = activePopOnPick;
        closePop(true);
        if (picked && cb) cb(picked);
        return true;
      }
    }
    return false;
  }

  Object.assign(NS, {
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
  });
})();
