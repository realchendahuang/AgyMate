import Cocoa
import ApplicationServices
import Darwin
import Foundation
import IOKit.pwr_mgt

let kDisplaySleepAssertionName = "com.geminidock.ax-helper.prevent-idle-display-sleep"
let displaySleepAssertionLock = NSLock()
var displaySleepAssertionID: IOPMAssertionID = 0
var hasDisplaySleepAssertion = false

/// 幂等创建进程级防显示器空闲息屏断言（PreventUserIdleDisplaySleep），防止长 AX 操作中途再次熄屏。
/// 仅在已通过 fail-safe 安全校验的路径调用；进程退出时系统自动释放，不影响命令结束后按策略自动息屏。
@discardableResult
func acquireDisplaySleepAssertionIfNeeded() -> Bool {
    displaySleepAssertionLock.lock()
    defer { displaySleepAssertionLock.unlock() }
    if hasDisplaySleepAssertion {
        return true
    }
    var assertionID: IOPMAssertionID = 0
    let ret = IOPMAssertionCreateWithName(
        kIOPMAssertionTypePreventUserIdleDisplaySleep as CFString,
        IOPMAssertionLevel(kIOPMAssertionLevelOn),
        kDisplaySleepAssertionName as CFString,
        &assertionID
    )
    if ret == kIOReturnSuccess {
        displaySleepAssertionID = assertionID
        hasDisplaySleepAssertion = true
        return true
    }
    return false
}

/// 立即释放当前进程持有的防显示器空闲息屏断言（真密码锁屏/indeterminate 中止及进程退出前调用）。
func releaseDisplaySleepAssertion() {
    displaySleepAssertionLock.lock()
    defer { displaySleepAssertionLock.unlock() }
    guard hasDisplaySleepAssertion else { return }
    _ = IOPMAssertionRelease(displaySleepAssertionID)
    displaySleepAssertionID = 0
    hasDisplaySleepAssertion = false
}

/// 异步拉起 caffeinate -u -t <seconds>，重定向标准流避免阻塞调用方读取 stdout 管道或拖慢轮询首帧。
func spawnCaffeinateWake(seconds: Int = kWakeCaffeinateDurationSec) {
    let p = Process()
    p.executableURL = URL(fileURLWithPath: "/usr/bin/caffeinate")
    p.arguments = ["-u", "-t", String(seconds)]
    p.standardInput = FileHandle.nullDevice
    p.standardOutput = FileHandle.nullDevice
    p.standardError = FileHandle.nullDevice
    try? p.run()
}

/// 纯逻辑安全唤醒状态机：
/// - 入口严格 fail-safe（任何真锁屏或信号缺失均不触发唤醒与保活）；
/// - 仅在同时满足 !screenLocked && !displayAsleep 时才允许返回主窗口，防止息屏残留 AX 句柄绕过；
/// - 轮询中遇明确真密码锁屏信号（lockUIShowing==true / keybag!=0,2,3 / 宽限到期）零延迟中止并回调 onAbort；
/// - 仅对唤醒解盾过渡期的瞬态 nil 缺失做有界防抖（防抖期绝不调 stopSaver），超时仍按 fail-safe 中止并回调 onAbort；
/// - 黑屏态不于第 0 微秒耗尽 stopSaver，待亮屏或初始等待后在安全帧按节流间隔最多重试 maxStopSaverAttempts 次。
func runSafeWakeLoop<Window>(
    timeoutSec: Double = kWakePollTimeoutSec,
    fallbackStopSaverDelaySec: Double = kWakeFallbackStopSaverDelaySec,
    indeterminateDebounceSec: Double = kWakeTransientIndeterminateMaxSec,
    pollIntervalSec: Double = Double(kWakePollIntervalMs) / 1000.0,
    stopSaverRetryIntervalSec: Double = kWakeStopSaverRetryIntervalSec,
    maxStopSaverAttempts: Int = kWakeMaxStopSaverAttempts,
    maxPollIterations: Int? = nil,
    readSnapshot: () -> ScreenLockSleepSnapshot,
    getWindow: () -> Window?,
    spawnWake: () -> Void,
    stopSaver: () -> Void,
    sleepStep: (Double) -> Void,
    onAbort: () -> Void = {}
) -> WakeLoopOutcome<Window> {
    let initialSnap = readSnapshot()
    if initialSnap.isPasswordRequiredFailSafe {
        return .failed(MainWindowFailureContext(
            reason: .passwordLocked,
            snapshot: initialSnap,
            detail: initialSnap.definitivePasswordLockDetail ?? initialSnap.indeterminateDetail
        ))
    }
    if !initialSnap.screenLocked && !initialSnap.displayAsleep {
        if let mw = getWindow() {
            return .window(mw)
        }
        return .failed(MainWindowFailureContext(
            reason: .noMainWindow,
            snapshot: initialSnap,
            detail: nil
        ))
    }

    spawnWake()
    var stopSaverAttempts = 0
    var lastStopSaverTs: Double? = nil
    var triedFallbackStopSaver = false
    // 黑屏态不在屏幕尚未点亮的第 0 微秒耗尽 stopSaver；仅当屏幕已亮且处于免密屏保时立即尝试一次。
    if initialSnap.screenLocked && !initialSnap.isPasswordRequiredFailSafe && initialSnap.screenSaverRunning && !initialSnap.displayAsleep {
        stopSaver()
        stopSaverAttempts = 1
        lastStopSaverTs = initialSnap.timestamp
    }

    let safeTimeoutSec = (timeoutSec.isFinite && timeoutSec >= 0) ? timeoutSec : kWakePollTimeoutSec
    let safeFallbackSec = (fallbackStopSaverDelaySec.isFinite && fallbackStopSaverDelaySec >= 0) ? fallbackStopSaverDelaySec : kWakeFallbackStopSaverDelaySec
    let safeDebounceSec = (indeterminateDebounceSec.isFinite && indeterminateDebounceSec >= 0) ? indeterminateDebounceSec : kWakeTransientIndeterminateMaxSec
    let safeRetryIntervalSec = (stopSaverRetryIntervalSec.isFinite && stopSaverRetryIntervalSec >= 0) ? stopSaverRetryIntervalSec : kWakeStopSaverRetryIntervalSec
    let safeMaxStopAttempts = max(0, maxStopSaverAttempts)

    let startTs = initialSnap.timestamp
    let fallbackStopAt = startTs + safeFallbackSec
    let deadline = startTs + safeTimeoutSec
    var indeterminateSince: Double? = nil
    var iterations = 0

    while true {
        let snap = readSnapshot()
        if !snap.screenLocked && !snap.displayAsleep {
            indeterminateSince = nil
            if let mw = getWindow() {
                return .window(mw)
            }
        } else if !snap.screenLocked {
            // 屏幕未锁但显示器仍处于息屏状态：清零防抖计时并继续等待点亮，绝不凭残留 AX 句柄提前返回。
            indeterminateSince = nil
        } else {
            if let definitiveDetail = snap.definitivePasswordLockDetail {
                onAbort()
                return .failed(MainWindowFailureContext(
                    reason: .wakeAbortedPasswordLocked,
                    snapshot: snap,
                    detail: definitiveDetail
                ))
            }
            if let indetDetail = snap.indeterminateDetail {
                // 过渡期瞬态 nil（如 loginwindow 先清除 CGSSessionScreenLockedTime 再翻转 CGSSessionScreenIsLocked）做有界防抖，防抖期绝不调 stopSaver。
                if let since = indeterminateSince {
                    if snap.timestamp < since {
                        indeterminateSince = snap.timestamp
                    } else if snap.timestamp - since >= safeDebounceSec {
                        onAbort()
                        return .failed(MainWindowFailureContext(
                            reason: .wakeAbortedIndeterminate,
                            snapshot: snap,
                            detail: indetDetail
                        ))
                    }
                } else {
                    indeterminateSince = snap.timestamp
                }
            } else {
                indeterminateSince = nil
                if stopSaverAttempts < safeMaxStopAttempts {
                    if snap.screenSaverRunning {
                        let readyToStop = !snap.displayAsleep || snap.timestamp >= fallbackStopAt
                        let throttlePassed = lastStopSaverTs.map {
                            snap.timestamp >= $0 && (snap.timestamp - $0) >= safeRetryIntervalSec
                        } ?? true
                        if readyToStop && throttlePassed {
                            stopSaver()
                            stopSaverAttempts += 1
                            lastStopSaverTs = snap.timestamp
                        }
                    } else if !triedFallbackStopSaver && stopSaverAttempts == 0 && snap.timestamp >= fallbackStopAt {
                        stopSaver()
                        stopSaverAttempts += 1
                        triedFallbackStopSaver = true
                        lastStopSaverTs = snap.timestamp
                    }
                }
            }
        }
        iterations += 1
        if snap.timestamp >= deadline {
            break
        }
        if let maxIter = maxPollIterations, iterations >= maxIter {
            break
        }
        sleepStep(pollIntervalSec)
    }

    let finalSnap = readSnapshot()
    if !finalSnap.screenLocked && !finalSnap.displayAsleep, let mw = getWindow() {
        return .window(mw)
    }
    if let definitiveDetail = finalSnap.definitivePasswordLockDetail {
        onAbort()
        return .failed(MainWindowFailureContext(
            reason: .wakeAbortedPasswordLocked,
            snapshot: finalSnap,
            detail: definitiveDetail
        ))
    }
    if let indetDetail = finalSnap.indeterminateDetail {
        onAbort()
        return .failed(MainWindowFailureContext(
            reason: .wakeAbortedIndeterminate,
            snapshot: finalSnap,
            detail: indetDetail
        ))
    }
    if finalSnap.screenLocked {
        return .failed(MainWindowFailureContext(
            reason: .wakeTimeoutScreenLocked,
            snapshot: finalSnap,
            detail: nil
        ))
    }
    if finalSnap.displayAsleep {
        return .failed(MainWindowFailureContext(
            reason: .wakeTimeoutDisplayAsleep,
            snapshot: finalSnap,
            detail: nil
        ))
    }
    return .failed(MainWindowFailureContext(
        reason: .wakeTimeoutNoWindow,
        snapshot: finalSnap,
        detail: nil
    ))
}

func wakeDisplayAndDismissGraceLockDetailed(_ axApp: AXUIElement) -> WakeLoopOutcome<AXUIElement> {
    let outcome = runSafeWakeLoop(
        readSnapshot: { readScreenLockSleepSnapshot() },
        getWindow: { getMainWindow(axApp) },
        spawnWake: {
            // 通过入口 fail-safe 校验后，组合进程级防空闲息屏断言（PreventUserIdleDisplaySleep）与短命 caffeinate -u：
            // caffeinate -u 负责点亮已灭屏幕，IOPMAssertion 负责覆盖整个长 AX 进程生命周期防止中途二次息屏。
            _ = acquireDisplaySleepAssertionIfNeeded()
            spawnCaffeinateWake(seconds: kWakeCaffeinateDurationSec)
        },
        stopSaver: { stopScreenSaverIfSafe() },
        sleepStep: { sec in usleep(useconds_t(max(0.0, sec) * 1_000_000.0)) },
        onAbort: { releaseDisplaySleepAssertion() }
    )
    if case .failed(let failure) = outcome, failure.reason != .wakeTimeoutNoWindow {
        releaseDisplaySleepAssertion()
    }
    return outcome
}

/// 统一安全唤醒：真密码锁屏绝不执行 caffeinate 或 SACScreenSaverStopNow；免密宽限期先唤醒显示器并按需停止屏保。
func wakeDisplayAndDismissGraceLockIfSafe(_ axApp: AXUIElement) -> AXUIElement? {
    if case .window(let mw) = wakeDisplayAndDismissGraceLockDetailed(axApp) {
        return mw
    }
    return nil
}

func snapshotFailureContext(_ snap: ScreenLockSleepSnapshot = readScreenLockSleepSnapshot()) -> MainWindowFailureContext {
    if snap.isPasswordRequiredFailSafe {
        return MainWindowFailureContext(
            reason: .passwordLocked,
            snapshot: snap,
            detail: snap.definitivePasswordLockDetail ?? snap.indeterminateDetail
        )
    }
    if snap.screenLocked {
        return MainWindowFailureContext(reason: .wakeTimeoutScreenLocked, snapshot: snap, detail: nil)
    }
    if snap.displayAsleep {
        return MainWindowFailureContext(reason: .wakeTimeoutDisplayAsleep, snapshot: snap, detail: nil)
    }
    return MainWindowFailureContext(reason: .noMainWindow, snapshot: snap, detail: nil)
}

func getMainWindowWithSafeWakeDetailed(_ axApp: AXUIElement) -> WakeLoopOutcome<AXUIElement> {
    // 入口先读原子锁屏/休眠快照：仅确认未锁屏且显示器已亮时才直接复用已有主窗口并挂上进程级防息屏保活，
    // 禁止在锁屏或显示器息屏时凭残留 AX 句柄绕过安全校验与唤醒流程。
    let entrySnap = readScreenLockSleepSnapshot()
    if entrySnap.isPasswordRequiredFailSafe {
        return .failed(MainWindowFailureContext(
            reason: .passwordLocked,
            snapshot: entrySnap,
            detail: entrySnap.definitivePasswordLockDetail ?? entrySnap.indeterminateDetail
        ))
    }
    if !entrySnap.screenLocked && !entrySnap.displayAsleep {
        if let mw = getMainWindow(axApp) {
            _ = acquireDisplaySleepAssertionIfNeeded()
            return .window(mw)
        }
        return .failed(MainWindowFailureContext(reason: .noMainWindow, snapshot: entrySnap, detail: nil))
    }
    switch wakeDisplayAndDismissGraceLockDetailed(axApp) {
    case .window(let mw):
        _ = acquireDisplaySleepAssertionIfNeeded()
        return .window(mw)
    case .failed(let failure):
        // 真密码锁屏拦截/中止严禁再兜底拿窗；仅对非真密码锁屏的超时/过渡中止复查一次尾帧是否已解盾亮屏。
        if failure.reason != .passwordLocked && failure.reason != .wakeAbortedPasswordLocked {
            let afterSnap = readScreenLockSleepSnapshot()
            if !afterSnap.screenLocked && !afterSnap.displayAsleep, let mw = getMainWindow(axApp) {
                _ = acquireDisplaySleepAssertionIfNeeded()
                return .window(mw)
            }
        }
        releaseDisplaySleepAssertion()
        return .failed(failure)
    }
}

/// 便捷封装：优先直接取主窗口；拿不到且处于免密护盾或显示器休眠时走安全唤醒。
func getMainWindowWithSafeWake(_ axApp: AXUIElement) -> AXUIElement? {
    if case .window(let mw) = getMainWindowWithSafeWakeDetailed(axApp) {
        return mw
    }
    return nil
}

func mainWindowUnavailableError(_ fallback: String, context: MainWindowFailureContext? = nil) -> String {
    let ctx = context ?? snapshotFailureContext()
    let snap = ctx.snapshot
    let stateText = snap.keybagLockState.map { String($0) } ?? "nil"
    switch ctx.reason {
    case .passwordLocked:
        let detail = ctx.detail ?? snap.definitivePasswordLockDetail ?? snap.indeterminateDetail ?? "Keybag 处于需密码状态"
        return "\(fallback)（macOS 当前处于真密码锁屏状态，keybag_lock_state=\(stateText)，\(detail)，已跳过自动唤醒；请解锁屏幕后重试）"
    case .wakeAbortedPasswordLocked:
        let detail = ctx.detail ?? snap.definitivePasswordLockDetail ?? "Keybag 处于需密码状态"
        return "\(fallback)（macOS 安全唤醒中途检测到真密码锁屏，keybag_lock_state=\(stateText)，\(detail)，已立即中止唤醒；请解锁屏幕后重试）"
    case .wakeAbortedIndeterminate:
        let detail = ctx.detail ?? snap.indeterminateDetail ?? "无法确认宽限状态"
        return "\(fallback)（macOS 免密唤醒过渡期连续无法确认锁屏宽限状态，keybag_lock_state=\(stateText)，\(detail)，已按 fail-safe 中止唤醒；请轻触屏幕或解锁后重试）"
    case .wakeTimeoutScreenLocked:
        return "\(fallback)（macOS 当前处于免密屏保/熄屏护盾态，尝试安全唤醒后仍未恢复；请轻触屏幕或解锁后重试）"
    case .wakeTimeoutDisplayAsleep:
        return "\(fallback)（macOS 显示器当前处于休眠/息屏状态，尝试安全唤醒后仍未亮起；请唤醒屏幕或运行 caffeinate -dimsu 后重试）"
    case .wakeTimeoutNoWindow:
        return "\(fallback)（macOS 屏幕已从息屏/护盾恢复，但 WindowServer 尚未暴露 Gemini 主窗口；请稍后重试或确认 Gemini 主窗口未被关闭）"
    case .noMainWindow:
        if snap.isPasswordRequiredFailSafe {
            let detail = snap.definitivePasswordLockDetail ?? snap.indeterminateDetail ?? "Keybag 处于需密码状态"
            return "\(fallback)（macOS 当前处于真密码锁屏状态，keybag_lock_state=\(stateText)，\(detail)，已跳过自动唤醒；请解锁屏幕后重试）"
        }
        if snap.screenLocked {
            return "\(fallback)（macOS 当前处于免密屏保/熄屏护盾态，尝试安全唤醒后仍未恢复；请轻触屏幕或解锁后重试）"
        }
        if snap.displayAsleep {
            return "\(fallback)（macOS 显示器当前处于休眠/息屏状态，请唤醒屏幕或运行 caffeinate -dimsu 后重试）"
        }
        return fallback
    }
}

func ensureMainWindowDetailed(_ axApp: AXUIElement, app: NSRunningApplication) -> WakeLoopOutcome<AXUIElement> {
    // 入口先读原子锁屏/休眠快照：严禁在锁屏或显示器息屏时凭残留 AX 窗口句柄绕过安全校验与唤醒。
    let entrySnap = readScreenLockSleepSnapshot()
    // 真密码锁屏绝不唤醒、不保活、不 open googlegemini://newchat，快速失败避免误亮屏或产生空草稿。
    if entrySnap.isPasswordRequiredFailSafe {
        return .failed(MainWindowFailureContext(
            reason: .passwordLocked,
            snapshot: entrySnap,
            detail: entrySnap.definitivePasswordLockDetail ?? entrySnap.indeterminateDetail
        ))
    }

    // 最小化、隐藏(⌘H)、压在别的窗口下、桌面最上但非前台四种状态在未锁屏且亮屏时均可直接拿到主窗口（严禁恢复/抬升），并挂上防息屏保活。
    if !entrySnap.screenLocked && !entrySnap.displayAsleep {
        if let mw = getMainWindow(axApp) {
            _ = acquireDisplaySleepAssertionIfNeeded()
            return .window(mw)
        }
    }

    // 免密屏保护盾或显示器休眠时先尝试安全唤醒；若唤醒后仍锁屏、仍休眠或中止，直接返回失败上下文防止盲目建空草稿。
    var wakeFailure: MainWindowFailureContext? = nil
    if entrySnap.screenLocked || entrySnap.displayAsleep {
        switch wakeDisplayAndDismissGraceLockDetailed(axApp) {
        case .window(let mw):
            _ = acquireDisplaySleepAssertionIfNeeded()
            return .window(mw)
        case .failed(let failure):
            if failure.reason != .wakeTimeoutNoWindow {
                if failure.reason != .passwordLocked && failure.reason != .wakeAbortedPasswordLocked {
                    let afterSnap = readScreenLockSleepSnapshot()
                    if !afterSnap.screenLocked && !afterSnap.displayAsleep, let mw = getMainWindow(axApp) {
                        _ = acquireDisplaySleepAssertionIfNeeded()
                        return .window(mw)
                    }
                }
                releaseDisplaySleepAssertion()
                return .failed(failure)
            }
            wakeFailure = failure
        }
    }

    // 建窗前二次守卫：确保不是在锁屏或息屏状态下盲目执行 open googlegemini://newchat，且绝不让旧 wakeFailure 覆盖最新锁屏/息屏状态。
    let preCreateSnap = readScreenLockSleepSnapshot()
    if preCreateSnap.isPasswordRequiredFailSafe {
        releaseDisplaySleepAssertion()
        return .failed(MainWindowFailureContext(
            reason: .passwordLocked,
            snapshot: preCreateSnap,
            detail: preCreateSnap.definitivePasswordLockDetail ?? preCreateSnap.indeterminateDetail
        ))
    }
    if preCreateSnap.screenLocked || preCreateSnap.displayAsleep {
        releaseDisplaySleepAssertion()
        return .failed(MainWindowFailureContext(
            reason: preCreateSnap.screenLocked ? .wakeTimeoutScreenLocked : .wakeTimeoutDisplayAsleep,
            snapshot: preCreateSnap,
            detail: nil
        ))
    }
    _ = acquireDisplaySleepAssertionIfNeeded()

    // 仅在真正完全没有主窗口（如用户 ⌘W 关窗或冷启动未建窗）时后台建窗，并立即保持隐藏或最小化，避免停留在屏幕上。
    let wasHidden = app.isHidden
    var created = false
    if let mb = axAttr(axApp, kAXMenuBarAttribute) {
        let openTitles = Set(["打开应用", "Open App", "Open Gemini"])
        if let openItem = axFind(mb as! AXUIElement, maxDepth: 4, pred: { openTitles.contains(axString($0, kAXTitleAttribute)) }) {
            axPress(openItem)
            created = waitUntil(timeoutSec: kWindowAppearTimeoutSec, intervalMs: 120) { getMainWindow(axApp) != nil }
        }
    }
    if !created {
        _ = runProcess("/usr/bin/open", ["-g", "googlegemini://newchat"])
        created = waitUntil(timeoutSec: 8.0, intervalMs: 150) { getMainWindow(axApp) != nil }
    }
    guard let mw = getMainWindow(axApp) else {
        releaseDisplaySleepAssertion()
        let failSnap = readScreenLockSleepSnapshot()
        if let wf = wakeFailure, !failSnap.screenLocked && !failSnap.displayAsleep {
            return .failed(wf)
        }
        return .failed(snapshotFailureContext(failSnap))
    }
    if wasHidden {
        _ = AXUIElementSetAttributeValue(axApp, kAXHiddenAttribute as CFString, kCFBooleanTrue)
    } else {
        _ = AXUIElementSetAttributeValue(mw, kAXMinimizedAttribute as CFString, kCFBooleanTrue)
    }
    return .window(getMainWindow(axApp) ?? mw)
}

func ensureMainWindow(_ axApp: AXUIElement, app: NSRunningApplication) -> AXUIElement? {
    if case .window(let mw) = ensureMainWindowDetailed(axApp, app: app) {
        return mw
    }
    return nil
}

func dismissStaleDialogs(_ axApp: AXUIElement) {
    if let mw = getMainWindow(axApp),
       let menu = axFind(mw, maxDepth: 15, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }) {
        axCancel(menu)
        _ = waitUntil(timeoutSec: 1.5, intervalMs: 50) {
            guard let w = getMainWindow(axApp) else { return true }
            return axFind(w, maxDepth: 15, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }) == nil
        }
    }
    if let panel = getOpenPanel(axApp) {
        if let cancelBtn = axFind(panel, maxDepth: 6, pred: { axString($0, "AXIdentifier") == "CancelButton" }) {
            axPress(cancelBtn)
            _ = waitUntil(timeoutSec: 2.0) { getOpenPanel(axApp) == nil }
        }
    }
    if let mw = getMainWindow(axApp) {
        if let sheet = axFind(mw, maxDepth: 4, pred: { axString($0, kAXRoleAttribute) == "AXSheet" }) {
            if let cancelBtn = axFind(sheet, maxDepth: 6, pred: {
                axString($0, "AXIdentifier") == "action-button-2" ||
                axString($0, kAXDescriptionAttribute) == "取消" ||
                axString($0, kAXDescriptionAttribute) == "Cancel"
            }) {
                axPress(cancelBtn)
                _ = waitUntil(timeoutSec: 2.0) {
                    axFind(mw, maxDepth: 4, pred: { axString($0, kAXRoleAttribute) == "AXSheet" }) == nil
                }
            }
        }
    }
}

func findComposerTextArea(_ mw: AXUIElement) -> AXUIElement? {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 20 : 16
    let matchPreferred: (AXUIElement) -> Bool = { el in
        guard axString(el, kAXRoleAttribute) == "AXTextArea" else { return false }
        let desc = axString(el, kAXDescriptionAttribute)
        let help = axString(el, kAXHelpAttribute)
        return desc.contains("分配任务") || desc.contains("接下来做什么") || desc.contains("问问") ||
               desc.contains("Assign") || desc.contains("Ask") || desc.lowercased().contains("what's next") ||
               help.contains("Gemini") || !desc.isEmpty
    }
    if let hit = axFind(root, maxDepth: depthLimit, pred: matchPreferred)
        ?? axFind(root, maxDepth: depthLimit, pred: { axString($0, kAXRoleAttribute) == "AXTextArea" }) {
        return hit
    }
    if root !== mw {
        return axFind(mw, maxDepth: 20, pred: matchPreferred)
            ?? axFind(mw, maxDepth: 20, pred: { axString($0, kAXRoleAttribute) == "AXTextArea" })
    }
    return nil
}

func findStopButton(_ mw: AXUIElement) -> AXUIElement? {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 18 : 14
    return axFind(root, maxDepth: depthLimit, pred: { axString($0, "AXIdentifier") == "stop_button" })
}

func findSendButton(_ mw: AXUIElement) -> AXUIElement? {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 18 : 14
    return axFind(root, maxDepth: depthLimit, pred: { axString($0, "AXIdentifier") == "send_button" })
}

func findFolderButton(_ mw: AXUIElement) -> AXUIElement? {
    return axFind(mw, maxDepth: 15, pred: { el in
        guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
        let d = axString(el, kAXDescriptionAttribute)
        return d == "文件夹" || d == "Folders" || d == "Folder"
    })
}

func hasRemoveFolderButton(_ mw: AXUIElement) -> Bool {
    return axFind(mw, maxDepth: 15, pred: { el in
        guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
        let h = axString(el, kAXHelpAttribute)
        let d = axString(el, kAXDescriptionAttribute)
        return h == "移除此选择" || h == "Remove this selection" || (d == "移除" && h.contains("选择"))
    }) != nil
}

func hasExactFolderChip(_ mw: AXUIElement, expectedName: String) -> Bool {
    guard hasRemoveFolderButton(mw) else { return false }
    return axFind(mw, maxDepth: 15, pred: { el in
        guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
        let d = axString(el, kAXDescriptionAttribute)
        let h = axString(el, kAXHelpAttribute)
        return d == expectedName && h == expectedName
    }) != nil
}

func hasSelectedFolderChip(_ mw: AXUIElement, expectedName: String) -> Bool {
    return axFind(mw, maxDepth: 15, pred: { el in
        guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
        let d = axString(el, kAXDescriptionAttribute)
        let h = axString(el, kAXHelpAttribute)
        return (d == expectedName && h == expectedName) || h == "移除此选择" || h == "Remove this selection"
    }) != nil
}

func isInTaskMode(_ mw: AXUIElement) -> Bool {
    if findFolderButton(mw) != nil { return true }
    if hasRemoveFolderButton(mw) { return true }
    if let ta = findComposerTextArea(mw) {
        let d = axString(ta, kAXDescriptionAttribute)
        if d.contains("分配任务") || d.lowercased().contains("assign") || d.lowercased().contains("task") {
            return true
        }
    }
    if let btn = axFind(mw, maxDepth: 15, pred: { axString($0, "AXIdentifier") == "chat-input-mode-assign" }) {
        let h = axString(btn, kAXHelpAttribute)
        if h.contains("切换到对话") || h.lowercased().contains("switch to chat") {
            return true
        }
    }
    return false
}

// MARK: - Zero-Popup Sidebar Mounted Conversation Reuse Engine

struct SidebarConvItem {
    var id: String
    var desc: String
    var element: AXUIElement
}

func findSplitGroupChildren(_ mw: AXUIElement) -> [AXUIElement] {
    guard let split = axFind(mw, maxDepth: 4, pred: { axString($0, kAXRoleAttribute) == "AXSplitGroup" }) else {
        return []
    }
    return axChildren(split)
}

func findSplitGroupPanes(_ mw: AXUIElement) -> [AXUIElement] {
    // AXSplitGroup 子节点为 [Sidebar AXGroup, AXSplitter, Content AXGroup]；
    // 过滤掉 AXSplitter，避免把分割线误当成内容区容器（否则 ?? mw 兜底不生效且 stop_button 检测恒为 false）。
    return findSplitGroupChildren(mw).filter { axString($0, kAXRoleAttribute) != "AXSplitter" }
}

func findSidebarContainer(_ mw: AXUIElement) -> AXUIElement? {
    let panes = findSplitGroupPanes(mw)
    if panes.count >= 2 { return panes[0] }
    if let first = panes.first,
       axFind(first, maxDepth: 4, pred: {
           axString($0, kAXRoleAttribute) == "AXOutline" || axString($0, "AXIdentifier") == "sidebar_toggle"
       }) != nil {
        return first
    }
    return nil
}

func findContentContainer(_ mw: AXUIElement) -> AXUIElement? {
    let panes = findSplitGroupPanes(mw)
    if panes.count >= 2 { return panes.last }
    if let only = panes.first,
       axFind(only, maxDepth: 4, pred: { axString($0, kAXRoleAttribute) == "AXOutline" }) == nil {
        return only
    }
    return nil
}

func listSidebarConversations(_ mw: AXUIElement, filterIds: Set<String>? = nil) -> [SidebarConvItem] {
    let root = findSidebarContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 16 : 12
    var items: [SidebarConvItem] = []
    var seen: Set<String> = []
    let targetCount = filterIds?.count ?? Int.max
    func walk(_ el: AXUIElement, depth: Int) {
        if seen.count >= targetCount { return }
        let attrs = axSidebarNodeAttrs(el)
        if attrs.role == "AXMenu" || attrs.role == "AXScrollBar" { return }
        if attrs.role == "AXButton" {
            if attrs.id.hasPrefix("sidebar.conversation.") {
                if let filter = filterIds {
                    if filter.contains(attrs.id) && !seen.contains(attrs.id) {
                        seen.insert(attrs.id)
                        items.append(SidebarConvItem(id: attrs.id, desc: attrs.desc, element: el))
                    }
                } else {
                    items.append(SidebarConvItem(id: attrs.id, desc: attrs.desc, element: el))
                }
            }
            return
        }
        if depth >= depthLimit { return }
        for c in axChildren(el) {
            walk(c, depth: depth + 1)
            if seen.count >= targetCount { return }
        }
    }
    walk(root, depth: 0)
    return items
}

func listSidebarConversationIds(_ mw: AXUIElement) -> Set<String> {
    let root = findSidebarContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 16 : 12
    var ids: Set<String> = []
    func walk(_ el: AXUIElement, depth: Int) {
        let attrs = axSidebarNodeAttrs(el)
        if attrs.role == "AXMenu" || attrs.role == "AXScrollBar" { return }
        if attrs.role == "AXButton" {
            if attrs.id.hasPrefix("sidebar.conversation.") {
                ids.insert(attrs.id)
            }
            return
        }
        if depth >= depthLimit { return }
        for c in axChildren(el) {
            walk(c, depth: depth + 1)
        }
    }
    walk(root, depth: 0)
    return ids
}

func findFirstNewSidebarConversationId(_ mw: AXUIElement, beforeIds: Set<String>) -> String? {
    let root = findSidebarContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 16 : 12
    func walk(_ el: AXUIElement, depth: Int) -> String? {
        let attrs = axSidebarNodeAttrs(el)
        if attrs.role == "AXMenu" || attrs.role == "AXScrollBar" { return nil }
        if attrs.role == "AXButton" {
            if attrs.id.hasPrefix("sidebar.conversation.") && !beforeIds.contains(attrs.id) {
                return attrs.id
            }
            return nil
        }
        if depth >= depthLimit { return nil }
        for c in axChildren(el) {
            if let hit = walk(c, depth: depth + 1) {
                return hit
            }
        }
        return nil
    }
    return walk(root, depth: 0)
}

func findSidebarConversationById(_ mw: AXUIElement, convId: String) -> SidebarConvItem? {
    let root = findSidebarContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 16 : 12
    guard let btn = axFind(root, maxDepth: depthLimit, pred: { el in
        axString(el, kAXRoleAttribute) == "AXButton" &&
        axString(el, "AXIdentifier") == convId
    }) else {
        return nil
    }
    return SidebarConvItem(
        id: convId,
        desc: axString(btn, kAXDescriptionAttribute),
        element: btn
    )
}

func hasAnySidebarConversation(_ mw: AXUIElement) -> Bool {
    let root = findSidebarContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 16 : 12
    return axFind(root, maxDepth: depthLimit, pred: { el in
        axString(el, kAXRoleAttribute) == "AXButton" &&
        axString(el, "AXIdentifier").hasPrefix("sidebar.conversation.")
    }) != nil
}

func ensureSidebarVisible(_ axApp: AXUIElement) -> Bool {
    guard let mw = getMainWindow(axApp) else { return false }
    if hasAnySidebarConversation(mw) { return true }
    if let toggle = axFind(mw, maxDepth: 10, pred: { axString($0, "AXIdentifier") == "sidebar_toggle" }) {
        axPress(toggle)
        return waitUntil(timeoutSec: kSidebarToggleTimeoutSec, intervalMs: 80) {
            guard let w = getMainWindow(axApp) else { return false }
            return hasAnySidebarConversation(w)
        }
    }
    return false
}

func isSidebarItemNeedsAttention(_ desc: String) -> Bool {
    let lower = desc.lowercased()
    return desc.contains("需要注意") || lower.contains("needs attention")
}

func isSidebarItemBusy(_ desc: String) -> Bool {
    let lower = desc.lowercased()
    if desc.contains("进行中") || desc.contains("正在") {
        return true
    }
    if lower.contains("in progress") || lower.contains("running") {
        return true
    }
    return false
}

func isSidebarItemBusyOrNeedsAttention(_ desc: String) -> Bool {
    return isSidebarItemBusy(desc) || isSidebarItemNeedsAttention(desc)
}

func isValidDeletableConversationId(_ cid: String) -> Bool {
    let trimmed = cid.trimmingCharacters(in: .whitespacesAndNewlines)
    let prefix = "sidebar.conversation."
    guard trimmed.hasPrefix(prefix), trimmed.count > prefix.count else { return false }
    if trimmed.contains("notebooks/") || trimmed.contains(" ") { return false }
    return true
}

func isDeleteMenuItem(title: String, desc: String) -> Bool {
    let t = title.trimmingCharacters(in: .whitespacesAndNewlines)
    let d = desc.trimmingCharacters(in: .whitespacesAndNewlines)
    let tl = t.lowercased()
    let dl = d.lowercased()
    if t.contains("笔记本") || d.contains("笔记本") || tl.contains("notebook") || dl.contains("notebook") {
        return false
    }
    let exactSet = Set(["删除", "删除对话", "delete", "delete chat", "delete conversation"])
    return exactSet.contains(t) || exactSet.contains(d) || exactSet.contains(tl) || exactSet.contains(dl)
}

func isDeleteConfirmButton(id: String, title: String, desc: String, enabled: Bool?) -> Bool {
    if enabled == false { return false }
    let idTrim = id.trimmingCharacters(in: .whitespacesAndNewlines)
    let idLower = idTrim.lowercased()
    let t = title.trimmingCharacters(in: .whitespacesAndNewlines)
    let d = desc.trimmingCharacters(in: .whitespacesAndNewlines)
    let tl = t.lowercased()
    let dl = d.lowercased()
    let cancelVals = Set(["取消", "cancel"])
    if cancelVals.contains(t) || cancelVals.contains(d) || cancelVals.contains(tl) || cancelVals.contains(dl) ||
       idLower == "tab_stop_取消" || idLower == "tab_stop_cancel" {
        return false
    }
    if idTrim == "tab_stop_删除" || idLower == "tab_stop_delete" ||
       idTrim == "tab_stop_确认" || idLower == "tab_stop_confirm" {
        return true
    }
    let confirmVals = Set(["删除", "删除对话", "确认删除", "确认", "确定", "delete", "delete chat", "delete conversation", "confirm"])
    return confirmVals.contains(t) || confirmVals.contains(d) || confirmVals.contains(tl) || confirmVals.contains(dl)
}

func listSidebarNotebooks(_ mw: AXUIElement) -> (notebooks: [NotebookInfo], expanded: Bool?) {
    let root = findSidebarContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 16 : 12
    var notebooks: [NotebookInfo] = []
    var seen: Set<String> = []
    var expanded: Bool? = nil
    func walk(_ el: AXUIElement, depth: Int) {
        let attrs = axSidebarNodeAttrs(el)
        if attrs.role == "AXMenu" || attrs.role == "AXScrollBar" { return }
        if attrs.role == "AXButton" {
            if attrs.id.hasPrefix("notebooks/") && !seen.contains(attrs.id) {
                seen.insert(attrs.id)
                notebooks.append(NotebookInfo(id: attrs.id, title: attrs.desc))
            } else if attrs.desc == "笔记本" || attrs.desc.lowercased() == "notebooks" {
                let val = axString(el, kAXValueAttribute).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                if val.contains("已展开") || val.contains("expanded") {
                    expanded = true
                } else if val.contains("已收起") || val.contains("collapsed") {
                    expanded = false
                }
            }
            return
        }
        if depth >= depthLimit { return }
        for c in axChildren(el) {
            walk(c, depth: depth + 1)
        }
    }
    walk(root, depth: 0)
    return (notebooks, expanded)
}

func listSidebarFeatures(_ mw: AXUIElement) -> [String] {
    let root = findSidebarContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 16 : 12
    let known = Set(["库", "图片", "视频", "已排定", "自定义", "智能体", "library", "images", "videos", "scheduled", "customizations", "gems"])
    var features: [String] = []
    var seen: Set<String> = []
    func walk(_ el: AXUIElement, depth: Int) {
        let attrs = axSidebarNodeAttrs(el)
        if attrs.role == "AXMenu" || attrs.role == "AXScrollBar" { return }
        if attrs.role == "AXButton" {
            if !attrs.id.hasPrefix("sidebar.conversation.") && !attrs.id.hasPrefix("notebooks/") {
                let d = attrs.desc.trimmingCharacters(in: .whitespacesAndNewlines)
                if !d.isEmpty && (known.contains(d) || known.contains(d.lowercased())) && !seen.contains(d) {
                    seen.insert(d)
                    features.append(d)
                }
            }
            return
        }
        if depth >= depthLimit { return }
        for c in axChildren(el) {
            walk(c, depth: depth + 1)
        }
    }
    walk(root, depth: 0)
    return features
}


func collectNonSidebarTexts(_ el: AXUIElement, maxDepth: Int = 20, depth: Int = 0, out: inout [String]) {
    if depth > maxDepth { return }
    let role = axString(el, kAXRoleAttribute)
    // 跳过侧边栏列表，避免把其他会话的标题误当成当前会话正文
    if role == "AXOutline" { return }
    if role == "AXHeading" || role == "AXStaticText" {
        let d = axString(el, kAXDescriptionAttribute)
        let v = axString(el, kAXValueAttribute)
        if !d.isEmpty { out.append(d) }
        if !v.isEmpty && v != d { out.append(v) }
    }
    for c in axChildren(el) {
        collectNonSidebarTexts(c, maxDepth: maxDepth, depth: depth + 1, out: &out)
    }
}

func conversationMatchesMountDir(_ mw: AXUIElement, mountCanonical: String, allConnected: [String]) -> Bool {
    let mountBase = URL(fileURLWithPath: mountCanonical).lastPathComponent
    guard hasExactFolderChip(mw, expectedName: mountBase) else { return false }

    var texts: [String] = []
    collectNonSidebarTexts(mw, maxDepth: 20, out: &texts)
    let joined = texts.joined(separator: "\n")

    // 严禁借用用户自己的普通聊天：仅允许复用带有 gemini-app-run 特征的自动化任务会话
    let isAutomatedTaskConv = joined.contains(".gemini-task/") ||
        joined.contains("项目工作目录是 ") ||
        joined.contains("[gapp-pool]") ||
        joined.contains("绝对路径 ")
    if !isAutomatedTaskConv {
        return false
    }

    // 检查是否存在同 basename 的其他已连接目录（如 ~/work 与 ~/Projects/work）
    let sameBaseOthers = allConnected.filter { other in
        other != mountCanonical && URL(fileURLWithPath: other).lastPathComponent == mountBase
    }

    let mountMarkers = [
        mountCanonical + "/",
        mountCanonical + "）",
        mountCanonical + ")",
        "mount=" + mountCanonical,
    ]
    let hasPositivePath = mountMarkers.contains { joined.contains($0) }

    for other in sameBaseOthers {
        let otherMarkers = [
            other + "/",
            other + "）",
            other + ")",
            "mount=" + other,
        ]
        if otherMarkers.contains(where: { joined.contains($0) }) && !hasPositivePath {
            return false
        }
    }

    if !sameBaseOthers.isEmpty {
        // 同名目录消歧：必须命中完整路径证据，防止挂错目录
        return hasPositivePath
    }
    return true
}

func conversationBodyHasMountPath(_ mw: AXUIElement, mountCanonical: String) -> Bool {
    var texts: [String] = []
    collectNonSidebarTexts(mw, maxDepth: 20, out: &texts)
    let joined = texts.joined(separator: "\n")
    let mountMarkers = [
        mountCanonical + "/",
        mountCanonical + "）",
        mountCanonical + ")",
        "mount=" + mountCanonical,
    ]
    return mountMarkers.contains { joined.contains($0) }
}

func isConversationIdleAndReady(_ mw: AXUIElement) -> Bool {
    // 若正在生成（存在 stop_button），绝不复用，防止串话
    if findStopButton(mw) != nil {
        return false
    }
    if findBackupLimitContinueButton(mw) != nil {
        return false
    }
    guard let ta = findComposerTextArea(mw) else { return false }
    if let enabled = axBool(ta, kAXEnabledAttribute), !enabled {
        return false
    }
    return true
}

func axDouble(_ el: AXUIElement, _ name: String) -> Double? {
    if let n = axAttr(el, name) as? NSNumber { return n.doubleValue }
    if let d = axAttr(el, name) as? Double { return d }
    if let s = axAttr(el, name) as? String, let d = Double(s) { return d }
    return nil
}

func axParent(_ el: AXUIElement) -> AXUIElement? {
    guard let obj = axAttr(el, kAXParentAttribute) else { return nil }
    return (obj as! AXUIElement)
}

func isElementOrRowSelected(_ btn: AXUIElement) -> (btnSelected: Bool, btnValueSelected: Bool, parentRowSelected: Bool) {
    let btnSel = (axBool(btn, kAXSelectedAttribute) == true)
    let valSel = (axBool(btn, kAXValueAttribute) == true) || (axString(btn, kAXValueAttribute) == "1")
    var rowSel = false
    var cur: AXUIElement? = btn
    for _ in 0..<3 {
        guard let parent = cur.flatMap({ axParent($0) }) else { break }
        let role = axString(parent, kAXRoleAttribute)
        if role == "AXRow" || role == "AXCell" || role == "AXGroup" {
            if axBool(parent, kAXSelectedAttribute) == true {
                rowSel = true
                break
            }
        }
        if role == "AXOutline" || role == "AXScrollArea" { break }
        cur = parent
    }
    return (btnSel, valSel, rowSel)
}

/// 纯函数：当侧栏按钮 AXPress 失败（如 AXError -25205，常见于会话本就是当前选中项）时，判断是否已选中并可安全继续。
func shouldProceedAfterSidebarPressFailure(
    pressErrRaw: Int32,
    btnSelected: Bool,
    btnValueSelected: Bool,
    parentRowSelected: Bool,
    otherSidebarSelected: Bool,
    bodyMatchesMount: Bool
) -> Bool {
    if pressErrRaw == AXError.success.rawValue { return true }
    if btnSelected || btnValueSelected || parentRowSelected { return true }
    if !otherSidebarSelected && bodyMatchesMount { return true }
    return false
}

func isSidebarConversationAlreadySelected(
    _ btn: AXUIElement,
    convId: String,
    window mw: AXUIElement,
    mountCanonical: String,
    allConnected: [String]
) -> Bool {
    let sel = isElementOrRowSelected(btn)
    if sel.btnSelected || sel.btnValueSelected || sel.parentRowSelected {
        return true
    }
    let otherSelected = listSidebarConversations(mw).contains { item in
        if item.id == convId { return false }
        let other = isElementOrRowSelected(item.element)
        return other.btnSelected || other.btnValueSelected || other.parentRowSelected
    }
    let bodyMatches = findComposerTextArea(mw) != nil &&
        conversationMatchesMountDir(mw, mountCanonical: mountCanonical, allConnected: allConnected) &&
        conversationBodyHasMountPath(mw, mountCanonical: mountCanonical)
    return shouldProceedAfterSidebarPressFailure(
        pressErrRaw: AXError.actionUnsupported.rawValue,
        btnSelected: sel.btnSelected,
        btnValueSelected: sel.btnValueSelected,
        parentRowSelected: sel.parentRowSelected,
        otherSidebarSelected: otherSelected,
        bodyMatchesMount: bodyMatches
    )
}

func findSidebarScrollArea(_ mw: AXUIElement) -> AXUIElement? {
    if let sidebar = findSidebarContainer(mw) {
        if let area = axFind(sidebar, maxDepth: 6, pred: { axString($0, kAXRoleAttribute) == "AXScrollArea" }) {
            return area
        }
    }
    return axFind(mw, maxDepth: 14, pred: { el in
        guard axString(el, kAXRoleAttribute) == "AXScrollArea" else { return false }
        return axFind(el, maxDepth: 4, pred: { axString($0, kAXRoleAttribute) == "AXOutline" }) != nil
    })
}

func findSidebarVerticalScrollBar(_ mw: AXUIElement) -> AXUIElement? {
    guard let area = findSidebarScrollArea(mw) else { return nil }
    if let obj = axAttr(area, kAXVerticalScrollBarAttribute) {
        return (obj as! AXUIElement)
    }
    return axFind(area, maxDepth: 3, pred: { el in
        axString(el, kAXRoleAttribute) == "AXScrollBar" &&
        axString(el, kAXOrientationAttribute) == "AXVerticalOrientation"
    })
}

func readSidebarScrollPos(_ mw: AXUIElement) -> Double? {
    guard let sb = findSidebarVerticalScrollBar(mw) else { return nil }
    return axDouble(sb, kAXValueAttribute)
}

@discardableResult
func setSidebarScrollPos(_ mw: AXUIElement, value: Double) -> Bool {
    guard let sb = findSidebarVerticalScrollBar(mw) else { return false }
    let clamped = min(1.0, max(0.0, value))
    return AXUIElementSetAttributeValue(sb, kAXValueAttribute as CFString, NSNumber(value: clamped) as CFTypeRef) == .success
}

struct SidebarScrollSearchResult {
    var item: SidebarConvItem?
    var scrolled: Bool
    var scrollBefore: Double?
}

/// 在侧边栏查找目标会话：先查当前可视区；找不到时用 AXVerticalScrollBar 逐屏扫描（绝不截屏、不抢焦点、不切前台）。
/// 调用方结束操作后须调用 restoreSidebarScrollPosition 还原滚动位置。
func findSidebarConversationWithScroll(_ axApp: AXUIElement, convId: String) -> SidebarScrollSearchResult {
    guard let mw = getMainWindow(axApp) else {
        return SidebarScrollSearchResult(item: nil, scrolled: false, scrollBefore: nil)
    }
    let scrollBefore = readSidebarScrollPos(mw)
    if let direct = findSidebarConversationById(mw, convId: convId) {
        return SidebarScrollSearchResult(item: direct, scrolled: false, scrollBefore: scrollBefore)
    }
    guard let origPos = scrollBefore else {
        return SidebarScrollSearchResult(item: nil, scrolled: false, scrollBefore: nil)
    }

    // 生成全量扫描位置序列：先从当前位置向下到底，再从顶部回到当前位置，覆盖 [0.0, 1.0] 全范围
    var targets: [Double] = []
    var pos = origPos + kSidebarScrollStep
    while pos < 1.0 && targets.count < kSidebarMaxScrollSteps {
        targets.append(pos)
        pos += kSidebarScrollStep
    }
    if origPos < 1.0 && targets.count < kSidebarMaxScrollSteps {
        targets.append(1.0)
    }
    if origPos > 0.0 && targets.count < kSidebarMaxScrollSteps {
        var topPos = 0.0
        while topPos < origPos && targets.count < kSidebarMaxScrollSteps {
            targets.append(topPos)
            topPos += kSidebarScrollStep
        }
    }

    var didScroll = false
    for target in targets {
        guard let wNow = getMainWindow(axApp) else { break }
        if !setSidebarScrollPos(wNow, value: target) { break }
        didScroll = true
        usleep(kSidebarScrollSettleUs)
        guard let wAfter = getMainWindow(axApp) else { break }
        if let found = findSidebarConversationById(wAfter, convId: convId) {
            _ = AXUIElementPerformAction(found.element, "AXScrollToVisible" as CFString)
            return SidebarScrollSearchResult(item: found, scrolled: didScroll, scrollBefore: scrollBefore)
        }
    }
    return SidebarScrollSearchResult(item: nil, scrolled: didScroll, scrollBefore: scrollBefore)
}

func restoreSidebarScrollPosition(_ axApp: AXUIElement, scrollBefore: Double?, didScroll: Bool) -> Double? {
    guard let mw = getMainWindow(axApp) else { return nil }
    if didScroll, let orig = scrollBefore {
        _ = setSidebarScrollPos(mw, value: orig)
        usleep(kSidebarScrollRestoreUs)
        if let wAfter = getMainWindow(axApp) {
            return readSidebarScrollPos(wAfter)
        }
    }
    return readSidebarScrollPos(mw)
}

struct ReuseSelectionOutcome {
    var ok: Bool
    var convId: String?
    var skippedBusyCount: Int
    var preferredBusyCount: Int
    var invalidRegisteredConvIds: [String]
    var error: String?
}

/// 纯零弹窗复用已挂载指定父目录的空闲会话：只做 AXPress 侧边栏切换与 AX 校验，绝不触发 ConnectedFolderNSMenu。
func selectReusableMountedConversation(
    _ axApp: AXUIElement,
    mountCanonical: String,
    preferredConvIds: [String],
    excludedConvIds: Set<String>
) -> ReuseSelectionOutcome {
    guard ensureSidebarVisible(axApp), let mw = getMainWindow(axApp) else {
        return ReuseSelectionOutcome(
            ok: false,
            convId: nil,
            skippedBusyCount: 0,
            preferredBusyCount: 0,
            invalidRegisteredConvIds: [],
            error: "未能展开或读取 Gemini 侧边栏会话列表"
        )
    }

    let mountBase = URL(fileURLWithPath: mountCanonical).lastPathComponent
    let allConnected = readAuthorizedConnectedFolders()
    let allItems = listSidebarConversations(mw)
    var byId: [String: SidebarConvItem] = [:]
    for it in allItems { byId[it.id] = it }

    var skippedBusy = 0
    var preferredBusy = 0
    var invalidRegistered: [String] = []
    var orderedCandidates: [(item: SidebarConvItem, registered: Bool)] = []
    var seen: Set<String> = []

    // 1. 优先尝试池中已登记、空闲且轮数最少的会话
    for cid in preferredConvIds {
        if excludedConvIds.contains(cid) {
            continue
        }
        guard let it = byId[cid] else { continue }
        if isSidebarItemBusyOrNeedsAttention(it.desc) {
            skippedBusy += 1
            preferredBusy += 1
            continue
        }
        orderedCandidates.append((it, true))
        seen.insert(cid)
    }

    // 2. 其次扫描侧边栏其他未排除的空闲自动化会话（仅限最多 kMaxReuseScanCandidates 条）
    var extraCount = 0
    for it in allItems {
        if seen.contains(it.id) { continue }
        if excludedConvIds.contains(it.id) {
            continue
        }
        if isSidebarItemBusyOrNeedsAttention(it.desc) {
            skippedBusy += 1
            continue
        }
        orderedCandidates.append((it, false))
        seen.insert(it.id)
        extraCount += 1
        if extraCount >= kMaxReuseScanCandidates { break }
    }

    for cand in orderedCandidates {
        // 每次点击前重新定位该按钮，防止列表重排导致句柄失效
        guard let wNow = getMainWindow(axApp),
              let btnNow = axFind(wNow, maxDepth: 16, pred: {
                  axString($0, kAXRoleAttribute) == "AXButton" &&
                  axString($0, "AXIdentifier") == cand.item.id
              }) else {
            continue
        }
        if isSidebarItemBusyOrNeedsAttention(axString(btnNow, kAXDescriptionAttribute)) {
            skippedBusy += 1
            if cand.registered { preferredBusy += 1 }
            continue
        }
        let pressErr = axPress(btnNow)
        if pressErr != .success {
            let alreadySelected = isSidebarConversationAlreadySelected(
                btnNow,
                convId: cand.item.id,
                window: wNow,
                mountCanonical: mountCanonical,
                allConnected: allConnected
            )
            if !alreadySelected { continue }
        }

        let settled = waitUntil(timeoutSec: kConvSwitchTimeoutSec, intervalMs: 60) {
            guard let w2 = getMainWindow(axApp),
                  findComposerTextArea(w2) != nil else { return false }
            if let curBtn = findSidebarConversationById(w2, convId: cand.item.id) {
                let st = isElementOrRowSelected(curBtn.element)
                return st.btnSelected || st.btnValueSelected || st.parentRowSelected
            }
            return false
        }
        if !settled { continue }
        usleep(120_000) // 依据: 等待右侧正文与目录芯片完成渲染; 实测: 80-120ms 稳定

        guard let wCheck = getMainWindow(axApp) else { continue }
        if !isConversationIdleAndReady(wCheck) {
            skippedBusy += 1
            if cand.registered { preferredBusy += 1 }
            continue
        }
        if cand.registered {
            if hasExactFolderChip(wCheck, expectedName: mountBase) {
                return ReuseSelectionOutcome(
                    ok: true,
                    convId: cand.item.id,
                    skippedBusyCount: skippedBusy,
                    preferredBusyCount: preferredBusy,
                    invalidRegisteredConvIds: invalidRegistered,
                    error: nil
                )
            }
            invalidRegistered.append(cand.item.id)
        } else {
            if conversationMatchesMountDir(wCheck, mountCanonical: mountCanonical, allConnected: allConnected) &&
               conversationBodyHasMountPath(wCheck, mountCanonical: mountCanonical) {
                return ReuseSelectionOutcome(
                    ok: true,
                    convId: cand.item.id,
                    skippedBusyCount: skippedBusy,
                    preferredBusyCount: preferredBusy,
                    invalidRegisteredConvIds: invalidRegistered,
                    error: nil
                )
            }
        }
    }

    let invalidHint = invalidRegistered.isEmpty ? "" : "，已登记槽位目录不匹配 \(invalidRegistered.count) 个"
    return ReuseSelectionOutcome(
        ok: false,
        convId: nil,
        skippedBusyCount: skippedBusy,
        preferredBusyCount: preferredBusy,
        invalidRegisteredConvIds: invalidRegistered,
        error: "未找到已挂载 \(mountCanonical) 的空闲可复用会话（忙碌 \(skippedBusy) 个\(invalidHint)）。为避免弹出 ConnectedFolderNSMenu 导致浮窗与抢焦点，默认派发禁止弹窗建槽；请先一次性执行 `gemini-app-run prepare-pool --dir \(mountCanonical)` 预建会话槽位，或显式加 `--allow-folder-menu`。"
    )
}


// MARK: - Dump AX Tree

func dumpAXTree(_ el: AXUIElement, depth: Int = 0, maxDepth: Int = 18) {
    if depth > maxDepth { return }
    let indent = String(repeating: "  ", count: depth)
    let role = axString(el, kAXRoleAttribute)
    let sub = axString(el, kAXSubroleAttribute)
    let id = axString(el, "AXIdentifier")
    let title = axString(el, kAXTitleAttribute)
    let desc = axString(el, kAXDescriptionAttribute)
    let help = axString(el, kAXHelpAttribute)
    let val = axAttr(el, kAXValueAttribute).map { "\($0)".replacingOccurrences(of: "\n", with: "\\n") } ?? ""
    var parts = [role]
    if !sub.isEmpty { parts.append("sub=\(sub)") }
    if !id.isEmpty { parts.append("id=\(id)") }
    if !title.isEmpty { parts.append("title=\(title.prefix(60))") }
    if !desc.isEmpty { parts.append("desc=\(desc.prefix(60))") }
    if !help.isEmpty { parts.append("help=\(help.prefix(40))") }
    if !val.isEmpty && !val.hasPrefix("<AX") { parts.append("val=\(val.prefix(60))") }
    let acts = axActions(el).filter { !$0.contains("\n") }
    if !acts.isEmpty { parts.append("acts=\(acts.joined(separator: ","))") }
    print("\(indent)- \(parts.joined(separator: " | "))")
    for c in axChildren(el) {
        dumpAXTree(c, depth: depth + 1, maxDepth: maxDepth)
    }
}


func isRenameMenuItem(title: String, desc: String) -> Bool {
    let t = title.trimmingCharacters(in: .whitespacesAndNewlines)
    let d = desc.trimmingCharacters(in: .whitespacesAndNewlines)
    let tl = t.lowercased()
    let dl = d.lowercased()
    return t == "重命名" || d == "重命名" || tl == "rename" || dl == "rename" ||
           t.contains("重命名") || d.contains("重命名") || tl.contains("rename") || dl.contains("rename")
}

func isRenameConfirmButton(id: String, title: String, desc: String, enabled: Bool?) -> Bool {
    if enabled == false { return false }
    let idTrim = id.trimmingCharacters(in: .whitespacesAndNewlines)
    if idTrim == "tab_stop_确认" || idTrim.lowercased() == "tab_stop_confirm" || idTrim.lowercased() == "tab_stop_save" {
        return true
    }
    let d = desc.trimmingCharacters(in: .whitespacesAndNewlines)
    let t = title.trimmingCharacters(in: .whitespacesAndNewlines)
    let vals = Set([d, t, d.lowercased(), t.lowercased()])
    return !vals.isDisjoint(with: ["确认", "重命名", "确定", "保存", "完成", "confirm", "rename", "ok", "save", "done"])
}

func isMatchingConversationContextMenu(
    menuId: String,
    hasRenameItem: Bool,
    frameWidth: Double,
    targetConvId: String,
    inTargetCell: Bool
) -> Bool {
    if inTargetCell {
        if !menuId.isEmpty && menuId != targetConvId { return false }
        return menuId == targetConvId || hasRenameItem
    }
    if menuId == targetConvId && hasRenameItem { return true }
    return frameWidth > 0 && hasRenameItem
}

