import Cocoa
import ApplicationServices
import Darwin
import Foundation
import IOKit.pwr_mgt

// MARK: - Subcommand: guardian (Event-Driven AXObserver + Sidebar Sweep Daemon)

final class GuardianController {
    let policyPath: String
    let stateDir: String
    let cliModeOverride: String?
    let cliSweepOverride: Double?
    let cliDebounceOverride: Int?
    let dryRun: Bool
    let exitIfLocked: Bool

    var policy: ApprovalPolicy
    var lastPolicyMtime: Date? = nil
    var isTrusted: Bool = false
    var activeLockFd: Int32 = -1
    var observer: AXObserver? = nil
    var observedAppElement: AXUIElement? = nil
    var observedPid: pid_t = 0
    var debounceTimer: Timer? = nil
    var debounceBurstStartedAt: CFAbsoluteTime? = nil
    var retryTimer: Timer? = nil
    var sweepTimer: Timer? = nil
    var launchReattachTimer: Timer? = nil
    var currentSweepInterval: Double = 2.0

    // 强引用持有信号源与工作区通知观察者，防止 swiftc -O 下 ARC 提前释放
    var sigTermSource: DispatchSourceSignal? = nil
    var sigIntSource: DispatchSourceSignal? = nil
    var workspaceObservers: [NSObjectProtocol] = []

    let startedAt = isoTimestampNow()
    var approvedTotal = 0
    var backupDismissedTotal = 0
    var blockedTotal = 0
    var circuitTrippedTotal = 0
    var lastEventAt: String? = nil
    var lastSweepAt: String? = nil

    // 熔断器（统一使用 normalizeCircuitKey）与会话级侧栏退避（避免已拦截会话反复切入切出）
    var clickHistory: [String: [TimeInterval]] = [:]
    var trippedUntil: [String: TimeInterval] = [:]
    var convBackoffUntil: [String: TimeInterval] = [:]

    static let observedNotifications: [String] = [
        kAXCreatedNotification,
        kAXWindowCreatedNotification,
        kAXSheetCreatedNotification,
        kAXFocusedUIElementChangedNotification,
        kAXLayoutChangedNotification,
        kAXTitleChangedNotification,
        kAXMainWindowChangedNotification,
    ]

    init(policyPath: String, stateDir: String, modeOverride: String?, sweepOverride: Double?, debounceOverride: Int?, dryRun: Bool = false, exitIfLocked: Bool = false) {
        self.policyPath = policyPath
        self.stateDir = stateDir
        self.cliModeOverride = modeOverride
        self.cliSweepOverride = sweepOverride
        self.cliDebounceOverride = debounceOverride
        self.dryRun = dryRun
        self.exitIfLocked = exitIfLocked
        self.policy = loadApprovalPolicy(path: policyPath)
        self.refreshPolicyIfNeeded(force: true)
    }

    deinit {
        cleanupResources()
        releaseActiveLock()
    }

    var guardianLockPath: String {
        return stateDir + "/guardian.lock"
    }

    var holdsActiveLock: Bool {
        return activeLockFd >= 0
    }

    // 仅在拥有 TCC 辅助功能权限时持有 guardian.lock，避免无权限 LaunchAgent 阻挡继承 TCC 的会话级 guardian 接管。
    @discardableResult
    func tryAcquireActiveLock() -> Bool {
        if activeLockFd >= 0 { return true }
        try? FileManager.default.createDirectory(atPath: stateDir, withIntermediateDirectories: true)
        let fd = open(guardianLockPath, O_CREAT | O_RDWR, 0o644)
        if fd < 0 { return false }
        if flock(fd, LOCK_EX | LOCK_NB) != 0 {
            close(fd)
            return false
        }
        activeLockFd = fd
        return true
    }

    func releaseActiveLock() {
        if activeLockFd >= 0 {
            flock(activeLockFd, LOCK_UN)
            close(activeLockFd)
            activeLockFd = -1
        }
    }

    func isActiveLockHeldByOther() -> Bool {
        if activeLockFd >= 0 { return false }
        try? FileManager.default.createDirectory(atPath: stateDir, withIntermediateDirectories: true)
        let fd = open(guardianLockPath, O_CREAT | O_RDWR, 0o644)
        if fd < 0 { return false }
        let locked = (flock(fd, LOCK_EX | LOCK_NB) != 0)
        if !locked {
            flock(fd, LOCK_UN)
        }
        close(fd)
        return locked
    }

    func effectiveMode() -> String {
        if let ov = cliModeOverride, !ov.isEmpty { return ov }
        return policy.mode
    }

    func refreshPolicyIfNeeded(force: Bool = false) {
        let attrs = try? FileManager.default.attributesOfItem(atPath: policyPath)
        let mtime = attrs?[.modificationDate] as? Date
        if force || mtime != lastPolicyMtime {
            lastPolicyMtime = mtime
            policy = loadApprovalPolicy(path: policyPath)
            let desiredSweep = cliSweepOverride ?? policy.sweep_interval_sec
            if abs(desiredSweep - currentSweepInterval) > 0.1 || sweepTimer == nil {
                currentSweepInterval = max(0.5, desiredSweep)
                rescheduleSweepTimer()
            }
        }
    }

    func writeStatusFile() {
        // 若当前未持有锁且已有另一个可信 guardian 在岗，不覆盖它的 guardian.json
        if !holdsActiveLock && isActiveLockHeldByOther() {
            return
        }
        try? FileManager.default.createDirectory(atPath: stateDir, withIntermediateDirectories: true)
        let statusPath = stateDir + "/guardian.json"
        let tmpPath = stateDir + "/.guardian.json.tmp.\(getpid())"
        let stateStr: String = {
            if !isTrusted { return "waiting_tcc" }
            if !holdsActiveLock { return "standby" }
            return "running"
        }()
        var obj: [String: Any] = [
            "pid": Int(getpid()),
            "started_at": startedAt,
            "updated_at": isoTimestampNow(),
            "state": stateStr,
            "trusted": isTrusted,
            "mode": effectiveMode(),
            "dry_run": dryRun,
            "policy_path": policyPath,
            "sweep_interval_sec": currentSweepInterval,
            "debounce_ms": cliDebounceOverride ?? policy.debounce_ms,
            "gemini_pid": Int(observedPid),
            "ax_observer_active": observer != nil,
            "approved_total": approvedTotal,
            "backup_dismissed_total": backupDismissedTotal,
            "blocked_total": blockedTotal,
            "circuit_tripped_total": circuitTrippedTotal,
        ]
        if let le = lastEventAt { obj["last_event_at"] = le }
        if let ls = lastSweepAt { obj["last_sweep_at"] = ls }
        if let data = try? JSONSerialization.data(withJSONObject: obj, options: [.prettyPrinted, .sortedKeys]) {
            FileManager.default.createFile(atPath: tmpPath, contents: data)
            rename(tmpPath, statusPath)
        }
    }

    func removeStatusFile() {
        guard holdsActiveLock else { return }
        let statusPath = stateDir + "/guardian.json"
        try? FileManager.default.removeItem(atPath: statusPath)
    }

    func pruneExpiredCircuitState() {
        let now = Date().timeIntervalSince1970
        trippedUntil = trippedUntil.filter { $0.value > now }
        convBackoffUntil = convBackoffUntil.filter { $0.value > now }
        for (k, times) in clickHistory {
            let live = times.filter { now - $0 <= policy.circuit_breaker_window_sec }
            if live.isEmpty {
                clickHistory.removeValue(forKey: k)
            } else {
                clickHistory[k] = live
            }
        }
    }

    func isCircuitTripped(convId: String?, cardTitle: String?) -> Bool {
        let key = normalizeCircuitKey(convId: convId, cardTitle: cardTitle)
        let now = Date().timeIntervalSince1970
        if let until = trippedUntil[key], now < until {
            return true
        }
        return false
    }

    func isConvInBackoff(_ convId: String) -> Bool {
        let now = Date().timeIntervalSince1970
        if let until = convBackoffUntil[convId], now < until {
            return true
        }
        return false
    }

    func recordApprovalEvent(_ ev: ApprovalEventResult) {
        lastEventAt = isoTimestampNow()
        if ev.decision == "dry_run" {
            writeStatusFile()
            return
        }
        let key = normalizeCircuitKey(convId: ev.conv_id, cardTitle: ev.card_title)
        let now = Date().timeIntervalSince1970
        if ev.decision == "approved" {
            approvedTotal += 1
            if ev.card_kind == "backup_limit" {
                backupDismissedTotal += 1
            }
            var hist = (clickHistory[key] ?? []).filter { now - $0 <= policy.circuit_breaker_window_sec }
            hist.append(now)
            clickHistory[key] = hist
            if hist.count >= policy.circuit_breaker_limit {
                trippedUntil[key] = now + policy.circuit_breaker_cooldown_sec
                clickHistory.removeValue(forKey: key)
                if let cid = ev.conv_id, !cid.isEmpty {
                    convBackoffUntil[cid] = now + policy.circuit_breaker_cooldown_sec
                }
                circuitTrippedTotal += 1
                let tripEv = ApprovalEventResult(
                    conv_id: ev.conv_id,
                    decision: "circuit_tripped",
                    card_kind: ev.card_kind,
                    card_title: ev.card_title,
                    subject: ev.subject,
                    button_clicked: nil,
                    reason: "clicked_\(hist.count)_times_in_\(Int(policy.circuit_breaker_window_sec))s",
                    payload_preview: ev.payload_preview,
                    ax_snapshot: ev.ax_snapshot
                )
                appendApprovalAudit(source: "guardian", event: tripEv, stateDirOverride: stateDir)
                sendMacOSBlockNotification(
                    title: "GeminiDock Guardian 触发防死循环熔断",
                    body: "同一卡片连续点击未消失，已冷却 \(Int(policy.circuit_breaker_cooldown_sec))s"
                )
            }
        } else if ev.decision == "blocked" || ev.decision == "ask_human" {
            blockedTotal += 1
            // 对人工确认/拦截卡片使用长冷却（至少 30 分钟），避免每 2 分钟重复刷审计日志与切换侧栏
            let humanCooldown = max(policy.circuit_breaker_cooldown_sec, 1800.0)
            trippedUntil[key] = now + humanCooldown
            if let cid = ev.conv_id, !cid.isEmpty {
                convBackoffUntil[cid] = now + humanCooldown
            }
        }
        writeStatusFile()
    }

    func detachObserver() {
        if let obs = observer {
            if let appEl = observedAppElement {
                for n in GuardianController.observedNotifications {
                    _ = AXObserverRemoveNotification(obs, appEl, n as CFString)
                }
            }
            CFRunLoopRemoveSource(CFRunLoopGetMain(), AXObserverGetRunLoopSource(obs), .commonModes)
        }
        observer = nil
        observedAppElement = nil
        observedPid = 0
    }

    func cleanupResources() {
        debounceTimer?.invalidate()
        debounceTimer = nil
        debounceBurstStartedAt = nil
        retryTimer?.invalidate()
        retryTimer = nil
        sweepTimer?.invalidate()
        sweepTimer = nil
        launchReattachTimer?.invalidate()
        launchReattachTimer = nil
        detachObserver()
        let wsNc = NSWorkspace.shared.notificationCenter
        for tok in workspaceObservers {
            wsNc.removeObserver(tok)
        }
        workspaceObservers.removeAll()
        sigTermSource?.cancel()
        sigTermSource = nil
        sigIntSource?.cancel()
        sigIntSource = nil
    }

    func attachObserverIfNeeded() {
        isTrusted = checkAccessibilityTrustedForGemini()
        if !isTrusted {
            if observer != nil {
                detachObserver()
            }
            if holdsActiveLock {
                removeStatusFile()
                releaseActiveLock()
            }
            return
        }
        if !tryAcquireActiveLock() {
            if observer != nil {
                detachObserver()
            }
            return
        }
        guard let app = getGeminiApp() else {
            if observer != nil {
                detachObserver()
                writeStatusFile()
            }
            return
        }
        let pid = app.processIdentifier
        if observer != nil && observedPid == pid && (kill(pid, 0) == 0 || errno == EPERM) { return }
        detachObserver()

        var obs: AXObserver?
        let err = AXObserverCreate(pid, guardianAXObserverCallback, &obs)
        guard err == .success, let created = obs else { return }
        let axApp = AXUIElementCreateApplication(pid)
        let refcon = Unmanaged.passUnretained(self).toOpaque()
        var registeredCount = 0
        for n in GuardianController.observedNotifications {
            let addErr = AXObserverAddNotification(created, axApp, n as CFString, refcon)
            if addErr == .success || addErr == .notificationAlreadyRegistered {
                registeredCount += 1
            }
        }
        guard registeredCount > 0 else { return }
        CFRunLoopAddSource(CFRunLoopGetMain(), AXObserverGetRunLoopSource(created), .commonModes)
        observer = created
        observedAppElement = axApp
        observedPid = pid
        writeStatusFile()
    }

    func scheduleDebouncedVisibleCheck() {
        let now = CFAbsoluteTimeGetCurrent()
        let delaySec = max(0.02, Double(cliDebounceOverride ?? policy.debounce_ms) / 1000.0)
        // 上限封顶在 max(delaySec * 1.8, 0.09)s（默认 50ms -> 90ms），防止 SwiftUI 持续流式布局事件导致防抖饿死
        let maxWaitSec = max(delaySec * 1.8, 0.09)
        if debounceBurstStartedAt == nil {
            debounceBurstStartedAt = now
        }
        let elapsed = now - (debounceBurstStartedAt ?? now)
        let remainingToCap = max(0.0, maxWaitSec - elapsed)
        let waitSec = min(delaySec, remainingToCap)
        if waitSec <= 0.002 && debounceTimer != nil {
            return
        }
        debounceTimer?.invalidate()
        let timer = Timer(timeInterval: waitSec, repeats: false) { [weak self] _ in
            guard let self = self else { return }
            self.debounceTimer = nil
            self.debounceBurstStartedAt = nil
            self.runVisibleCheck()
        }
        RunLoop.main.add(timer, forMode: .common)
        debounceTimer = timer
    }

    func runVisibleCheck() {
        refreshPolicyIfNeeded()
        isTrusted = checkAccessibilityTrustedForGemini()
        if !isTrusted || !holdsActiveLock {
            writeStatusFile()
            return
        }
        let mode = effectiveMode()
        if mode == "pause" { return }
        if readScreenLockSleepSnapshot().isPasswordRequiredFailSafe { return }
        guard let app = getGeminiApp() else { return }

        let executed: Bool? = withNonBlockingDispatchLock(stateDir: stateDir) {
            let axApp = AXUIElementCreateApplication(app.processIdentifier)
            guard let mw = getMainWindow(axApp) else { return false }
            let sidebarItems = listSidebarConversations(mw)
            var curCid: String? = nil
            for it in sidebarItems {
                let sel = isElementOrRowSelected(it.element)
                if sel.btnSelected || sel.btnValueSelected || sel.parentRowSelected {
                    curCid = it.id
                    break
                }
            }
            let managedIds: Set<String>? = (mode == "managed") ? loadManagedConversationIds(stateDir: stateDir) : nil
            let visibleAllowedByScope: Bool = {
                guard let allowSet = managedIds else { return true }
                guard let cid = curCid else { return false }
                return allowSet.contains(cid)
            }()

            var acted = false
            if visibleAllowedByScope {
                let act = discoverWindowActionables(mw)
                if let backupBtn = act.backupContinueButton,
                   !isCircuitTripped(convId: curCid, cardTitle: "backup_limit") {
                    if let ev = dismissBackupLimitButton(
                        backupBtn,
                        label: act.backupButtonLabel ?? "继续",
                        dryRun: dryRun,
                        source: "guardian-event",
                        convId: curCid,
                        stateDirOverride: stateDir
                    ) {
                        recordApprovalEvent(ev)
                        acted = true
                    }
                }
                if let card = act.confirmationCard,
                   !isCircuitTripped(convId: curCid, cardTitle: card.title) {
                    if let ev = approveDiscoveredCard(
                        card,
                        policy: policy,
                        dryRun: dryRun,
                        source: "guardian-event",
                        convId: curCid,
                        modeOverride: cliModeOverride,
                        stateDirOverride: stateDir
                    ) {
                        recordApprovalEvent(ev)
                        acted = true
                    }
                }
            }

            // 若有后台侧栏会话进入 needs_attention 且用户未在前台操作 Gemini，事件驱动立即处理，不等 2s 兜底扫
            let hasActionableBgAttention = sidebarItems.contains { it in
                guard it.id != curCid else { return false }
                guard isSidebarItemNeedsAttention(it.desc) else { return false }
                if let allowSet = managedIds, !allowSet.contains(it.id) { return false }
                return !isConvInBackoff(it.id)
            }
            if hasActionableBgAttention &&
               !isUserActivelyUsingGeminiForeground(idleThresholdSec: policy.respect_foreground_idle_sec) {
                let res = sweepAndApproveConversations(
                    axApp: axApp,
                    policy: policy,
                    scope: mode == "managed" ? "managed" : "all",
                    explicitConvIds: nil,
                    dryRun: dryRun,
                    respectForeground: true,
                    source: "guardian-event-sidebar",
                    stateDir: stateDir,
                    modeOverride: cliModeOverride,
                    shouldSkip: { [weak self] cid, title in
                        guard let self = self else { return false }
                        if title == "__sidebar__" {
                            return self.isConvInBackoff(cid)
                        }
                        return self.isCircuitTripped(convId: cid, cardTitle: title)
                    },
                    onEvent: { [weak self] ev in
                        self?.recordApprovalEvent(ev)
                    }
                )
                if !res.events.isEmpty {
                    acted = true
                }
            }
            return acted
        }
        if executed == nil {
            retryTimer?.invalidate()
            let timer = Timer(timeInterval: 0.12, repeats: false) { [weak self] _ in
                self?.retryTimer = nil
                self?.runVisibleCheck()
            }
            RunLoop.main.add(timer, forMode: .common)
            retryTimer = timer
        }
    }

    func runPeriodicSweep() {
        refreshPolicyIfNeeded()
        pruneExpiredCircuitState()
        attachObserverIfNeeded()
        lastSweepAt = isoTimestampNow()
        if !isTrusted || !holdsActiveLock {
            writeStatusFile()
            return
        }
        let mode = effectiveMode()
        if mode == "pause" {
            writeStatusFile()
            return
        }
        if readScreenLockSleepSnapshot().isPasswordRequiredFailSafe {
            writeStatusFile()
            return
        }
        guard let app = getGeminiApp() else {
            writeStatusFile()
            return
        }

        _ = withNonBlockingDispatchLock(stateDir: stateDir) {
            let axApp = AXUIElementCreateApplication(app.processIdentifier)
            _ = sweepAndApproveConversations(
                axApp: axApp,
                policy: policy,
                scope: mode == "managed" ? "managed" : "all",
                explicitConvIds: nil,
                dryRun: dryRun,
                respectForeground: true,
                source: "guardian-sweep",
                stateDir: stateDir,
                modeOverride: cliModeOverride,
                shouldSkip: { [weak self] cid, title in
                    guard let self = self else { return false }
                    if title == "__sidebar__" {
                        return self.isConvInBackoff(cid)
                    }
                    return self.isCircuitTripped(convId: cid, cardTitle: title)
                },
                onEvent: { [weak self] ev in
                    self?.recordApprovalEvent(ev)
                }
            )
        }
        writeStatusFile()
    }

    func rescheduleSweepTimer() {
        sweepTimer?.invalidate()
        sweepTimer = Timer.scheduledTimer(withTimeInterval: currentSweepInterval, repeats: true) { [weak self] _ in
            self?.runPeriodicSweep()
        }
    }

    func installSignalHandlers() {
        signal(SIGTERM, SIG_IGN)
        signal(SIGINT, SIG_IGN)
        let shutdownHandler: () -> Void = { [weak self] in
            self?.cleanupResources()
            self?.removeStatusFile()
            self?.releaseActiveLock()
            exit(0)
        }
        let termSrc = DispatchSource.makeSignalSource(signal: SIGTERM, queue: .main)
        let intSrc = DispatchSource.makeSignalSource(signal: SIGINT, queue: .main)
        termSrc.setEventHandler(handler: shutdownHandler)
        intSrc.setEventHandler(handler: shutdownHandler)
        termSrc.resume()
        intSrc.resume()
        self.sigTermSource = termSrc
        self.sigIntSource = intSrc
    }

    func start() {
        let wsNc = NSWorkspace.shared.notificationCenter
        let t1 = wsNc.addObserver(forName: NSWorkspace.didLaunchApplicationNotification, object: nil, queue: .main) { [weak self] note in
            if let app = note.userInfo?[NSWorkspace.applicationUserInfoKey] as? NSRunningApplication,
               app.bundleIdentifier == kGeminiBundleID {
                guard let self = self else { return }
                self.attachObserverIfNeeded()
                self.launchReattachTimer?.invalidate()
                let timer = Timer(timeInterval: 0.6, repeats: false) { [weak self] _ in
                    guard let self = self else { return }
                    self.launchReattachTimer = nil
                    self.attachObserverIfNeeded()
                    self.runVisibleCheck()
                }
                RunLoop.main.add(timer, forMode: .common)
                self.launchReattachTimer = timer
            }
        }
        let t2 = wsNc.addObserver(forName: NSWorkspace.didTerminateApplicationNotification, object: nil, queue: .main) { [weak self] note in
            if let app = note.userInfo?[NSWorkspace.applicationUserInfoKey] as? NSRunningApplication,
               app.bundleIdentifier == kGeminiBundleID {
                self?.detachObserver()
                self?.writeStatusFile()
            }
        }
        workspaceObservers = [t1, t2]
        attachObserverIfNeeded()
        rescheduleSweepTimer()
        writeStatusFile()
        Timer.scheduledTimer(withTimeInterval: 0.4, repeats: false) { [weak self] _ in
            self?.runPeriodicSweep()
        }
    }
}

func guardianAXObserverCallback(
    _ observer: AXObserver,
    _ element: AXUIElement,
    _ notification: CFString,
    _ refcon: UnsafeMutableRawPointer?
) {
    guard let raw = refcon else { return }
    let controller = Unmanaged<GuardianController>.fromOpaque(raw).takeUnretainedValue()
    controller.scheduleDebouncedVisibleCheck()
}


func handleCmdGuardian(cmd: String, args: [String]) {
    if cmd == "guardian" {
        var modeOverride: String? = nil
        var policyPathArg: String? = nil
        var stateDirArg: String? = nil
        var sweepOverride: Double? = nil
        var debounceOverride: Int? = nil
        var dryRun = false
        var exitIfLocked = false
        var i = 1
        while i < args.count {
            if args[i] == "--mode", i + 1 < args.count {
                modeOverride = args[i + 1]; i += 2
            } else if args[i] == "--policy", i + 1 < args.count {
                policyPathArg = args[i + 1]; i += 2
            } else if args[i] == "--state-dir", i + 1 < args.count {
                stateDirArg = args[i + 1]; i += 2
            } else if args[i] == "--sweep-sec", i + 1 < args.count {
                sweepOverride = Double(args[i + 1]); i += 2
            } else if args[i] == "--debounce-ms", i + 1 < args.count {
                debounceOverride = Int(args[i + 1]); i += 2
            } else if args[i] == "--dry-run" {
                dryRun = true; i += 1
            } else if args[i] == "--exit-if-locked" {
                exitIfLocked = true; i += 1
            } else {
                i += 1
            }
        }

        // 不在无 TCC 权限时直接 exit(10) 导致 launchd 死循环重启；进入 waiting_tcc 零 CPU 静默等待授权后自动拉起 AXObserver。
        // 同时仅在具备 TCC 权限时持有 guardian.lock，允许继承宿主 TCC 权限的会话级 guardian 随时接管。
        let stateDir = resolveStateDirPath(stateDirArg)
        let policyPath = resolveDefaultPolicyPath(policyPathArg)
        try? FileManager.default.createDirectory(atPath: stateDir, withIntermediateDirectories: true)

        let controller = GuardianController(
            policyPath: policyPath,
            stateDir: stateDir,
            modeOverride: modeOverride,
            sweepOverride: sweepOverride,
            debounceOverride: debounceOverride,
            dryRun: dryRun,
            exitIfLocked: exitIfLocked
        )
        if exitIfLocked {
            if !checkAccessibilityTrustedForGemini() {
                emitAndExit(JSONResult(ok: false, code: 10, error: "缺少辅助功能权限", trusted: false))
            }
            if !controller.tryAcquireActiveLock() {
                emitAndExit(JSONResult(ok: true, code: 0, message: "已有可信 guardian 在运行，跳过重复启动"))
            }
        }
        controller.installSignalHandlers()
        controller.start()
        withExtendedLifetime(controller) {
            RunLoop.main.run()
        }
        controller.cleanupResources()
        controller.removeStatusFile()
        controller.releaseActiveLock()
        exit(0)
    }

}
