'use strict';

// ============================================================
// AgyMate 体检（Doctor）、缓存（Cache）、设置（Settings）与 AGY 更新助手模块
// 通过 window.__agymate 与 app.js 共享契约；不在顶层解构 app.js 后挂载符号
// ============================================================

(function () {
  const NS = (window.__agymate = window.__agymate || {});
  const {
    $,
    esc,
    numOr,
    humanizeError,
    getSwitch,
    setSwitch,
    fmtBytes,
    renderEmptyState,
    syncActiveTipAfterRender,
    showStatus,
    copyText,
    flashEl,
    setBtnBusy,
    openConfirmModal,
    openDetailModal,
    buildUpdaterCardHtml,
  } = NS;

  const getState = () => NS.state || {};
  const getSelectDefs = () => NS.SELECT_DEFS || {};
  const api = (...args) => NS.api(...args);
  const loadOverview = (...args) => NS.loadOverview(...args);
  const syncAllSelectLabels = (...args) => NS.syncAllSelectLabels(...args);

  let updaterInFlight = null;
  let updaterCheckedAt = 0;
  let updaterBusy = false;

  function maybeRefreshUpdater(force = false) {
    if (!updaterBusy && (force || Date.now() - updaterCheckedAt > 60000)) {
      loadUpdaterStatus(force);
    }
  }

  async function loadDoctor(notify = false) {
    try {
      getState().doctor = await api('/api/doctor');
      renderDoctor();
      if (notify) showStatus('环境体检已完成', 'ok');
    } catch (e) {
      showStatus('执行体检失败：' + humanizeError(e), 'err');
    }
  }

  function renderDoctor() {
    const rep = getState().doctor;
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

    const targets = getState().overview?.cdpTargets || [];
    const missingCDP = (getState().overview?.instances || []).filter((inst) => inst.running && !inst.cdpPort);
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
      getState().cache = await api(`/api/cache?keep=${keep}`);
      renderCache();
    } catch (e) {
      showStatus('扫描缓存失败：' + humanizeError(e), 'err');
    }
  }

  function getFilteredCacheItems(allItems) {
    return (allItems || []).filter((it) => {
      if (getState().cacheInst === 'all') return true;
      if (getState().cacheInst.startsWith('acct:')) {
        const target = getState().cacheInst.slice(5).toLowerCase();
        return (it.account || '').toLowerCase() === target;
      }
      return it.instanceId === getState().cacheInst;
    });
  }

  function renderCache() {
    const sum = getState().cache;
    const tbody = $('cache-body');
    const table = tbody?.closest('table');
    const wrap = tbody?.closest('.qt-wrap');
    const setCacheEmpty = (emptyHtml) => {
      if (table) table.hidden = Boolean(emptyHtml);
      if (!wrap) return;
      let emptyHost = wrap.querySelector('.cache-empty-host');
      if (emptyHtml) {
        if (!emptyHost) {
          emptyHost = document.createElement('div');
          emptyHost.className = 'cache-empty-host';
          wrap.appendChild(emptyHost);
        }
        emptyHost.innerHTML = emptyHtml;
        emptyHost.hidden = false;
      } else if (emptyHost) {
        emptyHost.hidden = true;
        emptyHost.innerHTML = '';
      }
    };

    if (!sum) {
      if ($('cache-kpis')) {
        $('cache-kpis').innerHTML = `
          <div class="kpi"><div class="kpi-head"><span class="kpi-label">总占用</span></div><div class="kpi-val"><b>--</b></div></div>
          <div class="kpi"><div class="kpi-head"><span class="kpi-label">可释放</span></div><div class="kpi-val"><b class="accent-text">--</b></div></div>
          <div class="kpi"><div class="kpi-head"><span class="kpi-label">保留条数</span></div><div class="kpi-val"><b>${Number($('cache-keep-input')?.value || 20)}</b></div></div>
          <div class="kpi"><div class="kpi-head"><span class="kpi-label">已扫描</span></div><div class="kpi-val"><b>0</b></div></div>
        `;
      }
      if (tbody) tbody.innerHTML = '';
      setCacheEmpty(renderEmptyState('暂无可清理缓存记录', '点击右上角「扫描」可检测各账号推理缓存与旧会话体积'));
      syncActiveTipAfterRender();
      return;
    }
    if ($('cache-kpis')) {
      $('cache-kpis').innerHTML = `
        <div class="kpi"><div class="kpi-head"><span class="kpi-label">总占用</span></div><div class="kpi-val"><b>${fmtBytes(sum.totalBytes)}</b></div></div>
        <div class="kpi"><div class="kpi-head"><span class="kpi-label">可释放</span></div><div class="kpi-val"><b class="accent-text">${fmtBytes(sum.reclaimableBytes)}</b></div></div>
        <div class="kpi"><div class="kpi-head"><span class="kpi-label">保留条数</span></div><div class="kpi-val"><b>${sum.keepCount}</b></div></div>
        <div class="kpi"><div class="kpi-head"><span class="kpi-label">已扫描</span></div><div class="kpi-val"><b>${(sum.items || []).length}</b></div></div>
      `;
    }

    const items = getFilteredCacheItems(sum.items).slice(0, 120);
    if (!items.length) {
      if (tbody) tbody.innerHTML = '';
      setCacheEmpty(renderEmptyState('暂无可清理缓存记录', '点击右上角「扫描」可检测各账号推理缓存与旧会话体积'));
    } else {
      setCacheEmpty('');
      if (tbody) {
        tbody.innerHTML = items.map((it) => `
          <tr>
            <td class="clip" data-no-i18n data-tip="${esc(it.instanceId)}">${esc(it.account || it.instanceId)}</td>
            <td class="clip" data-no-i18n data-tip="${esc(it.uuid)}">${esc(it.title || it.uuid)}</td>
            <td class="num">${fmtBytes(it.brainBytes)}</td>
            <td class="num">${fmtBytes(it.convBytes)}</td>
            <td class="num"><b>${fmtBytes(it.totalBytes)}</b></td>
            <td>${it.protected ? '<span class="badge pill ok">保留</span>' : '<span class="badge pill warn">可清理</span>'}</td>
          </tr>
        `).join('');
      }
    }
    syncActiveTipAfterRender();
  }

  // ---- 视图 6：系统设置 ----
  async function loadConfig(notifyLoaded = false) {
    try {
      const cfg = await api('/api/config?masked=1');
      getState().config = cfg;
      getState().cfgLang = cfg.language || window.AgyI18n?.getPref?.() || 'zh';
      if (window.AgyI18n && cfg.language && cfg.language !== 'auto') {
        window.AgyI18n.setPreference(cfg.language, { persist: false });
      }
      setSwitch('cfg-cdp-enabled', !!cfg.cdp?.enabled);
      setSwitch('cfg-cdp-hud', !!cfg.cdp?.windowHud);
      getState().cdpPos = cfg.cdp?.hudPosition || 'top-right';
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
      getState().cfgWhFormat = cfg.webhook?.format || 'auto';
      if ($('cfg-wh-secret')) $('cfg-wh-secret').value = cfg.webhook?.secret || '';

      getState().cfgPriceMode = cfg.pricing?.mode || 'std';
      getState().cfgPriceCur = cfg.pricing?.currency || 'USD';
      $('cfg-price-rate').value = cfg.pricing?.usdToCny ?? 7.20;
      $('cfg-price-sub').value = cfg.pricing?.ultraMonthlyUsd ?? 0;
      $('cfg-warn-quota').value = cfg.quotaWarnPct ?? 20;
      $('cfg-warn-ctx').value = cfg.contextWarnPct ?? 80;

      const offloadMode = cfg.dock?.offloadMode || (cfg.dock?.enabled === false ? 'off' : 'auto');
      getState().cfgDockOffloadMode = offloadMode;
      getState().cfgDockOverflow = cfg.dock?.slotOverflowPolicy || 'fallback';
      setSwitch('cfg-dock-enabled', offloadMode !== 'off');
      if ($('cfg-dock-maxrunning')) $('cfg-dock-maxrunning').value = cfg.dock?.maxRunning ?? 15;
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

  async function loadUpdaterStatus(refresh = false) {
    if (updaterInFlight) return updaterInFlight;
    const run = (async () => {
      try {
        const res = await api('/api/updater/status' + (refresh ? '?refresh=1' : ''));
        getState().updater = res?.updater || null;
        updaterCheckedAt = Date.now();
        getState().updaterError = '';
        renderUpdaterCards();
        if (refresh) showStatus('已完成 AGY 更新状态检测', 'ok');
      } catch (err) {
        getState().updaterError = humanizeError(err);
        renderUpdaterCards();
        if (refresh) showStatus('检测 AGY 更新状态失败：' + getState().updaterError, 'err');
      } finally {
        updaterInFlight = null;
      }
    })();
    updaterInFlight = run;
    return run;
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
      const cmd = getState().updater?.fixCommand || '';
      if (cmd) copyText(cmd, '权限修复命令');
      return;
    }
    if (updaterBusy || !['fix-permissions', 'apply'].includes(act)) return;
    const apply = act === 'apply';
    openConfirmModal({
      title: apply ? '一键安全更新 Antigravity' : '修复 Antigravity 目录权限',
      sub: apply ? `目标版本 ${getState().updater?.pendingVersion || ''}` : getState().updater?.appPath,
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
          if (getState().updaterError) throw new Error(getState().updaterError);
          const current = getState().updater;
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
            if (getState().overview) getState().overview.cdpTargets = res.targets;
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

  function wireSettingsViewsEvents(ctx) {
    const _api = (ctx && ctx.api) || api;
    const _loadOverview = (ctx && ctx.loadOverview) || loadOverview;
    void _api;
    void _loadOverview;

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

    $('updater-card-overview-host')?.addEventListener('click', handleUpdaterCardClick);
    $('updater-card-settings-host')?.addEventListener('click', handleUpdaterCardClick);

    // 体检页操作
    $('btn-doctor-rescan')?.addEventListener('click', async () => {
      const btn = $('btn-doctor-rescan');
      if (btn) btn.disabled = true;
      showStatus('正在重新执行环境体检…', 'busy');
      try {
        await loadDoctor(true);
      } finally {
        if (btn) btn.disabled = false;
      }
    });

    $('btn-doctor-fix')?.addEventListener('click', async () => {
      const btn = $('btn-doctor-fix');
      if (btn) btn.disabled = true;
      showStatus('正在执行安全修复…', 'busy');
      try {
        const res = await api('/api/doctor/fix', { method: 'POST', body: '{}' });
        getState().doctor = res.doctor;
        renderDoctor();
        const fixedList = res.fix?.fixed || [];
        showStatus(fixedList.length ? `修复完成：${fixedList.join('、')}` : '环境检查无异常，无需变更', 'ok');
      } catch (e) {
        showStatus('修复失败：' + humanizeError(e), 'err');
      } finally {
        if (btn) btn.disabled = false;
      }
    });

    $('btn-doctor-cdp')?.addEventListener('click', async () => {
      const btn = $('btn-doctor-cdp');
      if (btn) btn.disabled = true;
      try {
        const res = await syncCDPNow();
        if (getState().overview) getState().overview.cdpTargets = res.targets;
        renderDoctor();
        showStatus(`窗口浮窗重注完成（共 ${(res.targets || []).length} 个窗口）`, 'ok');
      } catch (e) {
        showStatus('重注浮窗失败：' + humanizeError(e), 'err');
      } finally {
        if (btn) btn.disabled = false;
      }
    });

    // 本地缓存扫描与中文确认清理弹窗
    $('btn-cache-scan').addEventListener('click', async () => {
      await loadCache();
      showStatus('缓存目录扫描完成', 'ok');
    });

    $('btn-cache-clean').addEventListener('click', async () => {
      const keepCount = Math.max(1, Number($('cache-keep-input').value || 20));
      if (!getState().cache || getState().cache.keepCount !== keepCount) {
        await loadCache();
      }
      const sum = getState().cache;
      const filtered = getFilteredCacheItems(sum?.items || []);
      const reclaimable = filtered.filter((it) => !it.protected);
      if (reclaimable.length === 0) {
        showStatus('暂无可清理的缓存', 'ok', 3000);
        return;
      }
      const estBytes = reclaimable.reduce((acc, it) => acc + Number(it.totalBytes || 0), 0);
      const scopeOpt = getSelectDefs()['cache-inst-filter'].options.find((o) => o.value === getState().cacheInst);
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
            body: JSON.stringify({ keepCount, instance: getState().cacheInst }),
          });
          getState().cache = res.scan;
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
            webhookFormat: getState().cfgWhFormat || 'auto',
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
      const base = getState().config || {};
      const next = {
        ...base,
        language: getState().cfgLang || 'auto',
        contextWarnPct: numOr('cfg-warn-ctx', 80),
        quotaWarnPct: numOr('cfg-warn-quota', 20),
        cdp: {
          enabled: getSwitch('cfg-cdp-enabled'),
          windowHud: getSwitch('cfg-cdp-hud'),
          hudPosition: getState().cdpPos || 'top-right',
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
          format: getState().cfgWhFormat || 'auto',
          secret: $('cfg-wh-secret')?.value.trim() || '',
        },
        pricing: {
          mode: getState().cfgPriceMode,
          currency: getState().cfgPriceCur,
          usdToCny: numOr('cfg-price-rate', 7.20),
          ultraMonthlyUsd: $('cfg-price-sub').value.trim() === '' ? 0 : Math.max(0, Number($('cfg-price-sub').value)),
        },
        paths: base.paths || {},
        dock: {
          enabled: (getState().cfgDockOffloadMode || 'auto') !== 'off' && getSwitch('cfg-dock-enabled'),
          offloadMode: getSwitch('cfg-dock-enabled') ? (getState().cfgDockOffloadMode || 'auto') : 'off',
          slotOverflowPolicy: getState().cfgDockOverflow || 'fallback',
          maxRunning: Math.min(15, Math.max(1, numOr('cfg-dock-maxrunning', 15))),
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
        getState().config = await api('/api/config', { method: 'PUT', body: JSON.stringify(next) });
        if (getState().dock) {
          getState().dock = Object.assign({}, getState().dock, {
            enabled: next.dock.enabled,
            offloadMode: next.dock.offloadMode,
            slotOverflowPolicy: next.dock.slotOverflowPolicy,
            maxRunning: next.dock.maxRunning,
          });
          if (typeof NS.syncDockOffloadControls === 'function') {
            NS.syncDockOffloadControls(getState().dock);
          }
        }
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
  }

  Object.assign(NS, {
    loadDoctor,
    renderDoctor,
    loadCache,
    getFilteredCacheItems,
    renderCache,
    loadConfig,
    loadUpdaterStatus,
    maybeRefreshUpdater,
    renderUpdaterCards,
    handleUpdaterCardClick,
    runUpdaterAction,
    showCDPTargetDetailModal,
    syncCDPNow,
    wireSettingsViewsEvents,
  });
})();
