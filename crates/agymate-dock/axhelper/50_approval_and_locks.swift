import Cocoa
import ApplicationServices
import Darwin
import Foundation
import IOKit.pwr_mgt

// MARK: - Structural Permission Approval & Policy Engine

enum ApprovalButtonTier: Int, Comparable {
    case session = 1
    case standard = 2
    case once = 3

    static func < (lhs: ApprovalButtonTier, rhs: ApprovalButtonTier) -> Bool {
        return lhs.rawValue < rhs.rawValue
    }
}

struct ApprovalPolicy: Codable {
    var mode: String = "all" // all | managed | pause
    var remote_network: String = "auto_session" // auto_session | auto_once | ask_human
    var tool_run: String = "auto_session" // auto_session | auto_once | ask_human
    var permission_card: String = "auto_session" // auto_session | auto_once | ask_human
    var respect_foreground_idle_sec: Double = 3.0 // 依据: 用户在前台活跃操作 Gemini.app 期间 3s 内不切走其当前会话，避免打断人工操作
    var sweep_interval_sec: Double = 2.0 // 依据: 后台侧栏 needs_attention 兜底扫描间隔 2s，兼顾快速响应与近零 CPU
    var debounce_ms: Int = 50 // 依据: AXObserver 突发 SwiftUI 布局通知防抖 50ms（封顶 <100ms），兼顾秒级审批/备份卡响应与同帧合并
    var circuit_breaker_limit: Int = 3 // 依据: 同会话同卡片 30s 内最多连点 3 次，防止 UI 异常时陷入死循环
    var circuit_breaker_window_sec: Double = 30.0 // 依据: 熔断滑动时间窗 30s
    var circuit_breaker_cooldown_sec: Double = 120.0 // 依据: 触发熔断后冷却 120s 不再重压该卡片
}

struct ApprovalButtonCandidate {
    let element: AXUIElement?
    let id: String
    let label: String
    let tier: ApprovalButtonTier
}

struct ApprovalDecisionEval {
    let decision: String // approved | blocked | ask_human | none
    let cardKind: String
    let subject: String
    let chosenButtonLabel: String?
    let chosenButtonIndex: Int?
    let reason: String?
}

func resolveStateDirPath(_ overridePath: String? = nil) -> String {
    if let o = overridePath, !o.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
        return canonicalPath(o)
    }
    for envKey in ["GEMINI_APP_RUN_STATE_DIR", "GEMINI_APP_STATE_DIR"] {
        if let envDir = ProcessInfo.processInfo.environment[envKey],
           !envDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return canonicalPath(envDir)
        }
    }
    // 依据: 与 gemini-app-run 默认 STATE_DIR (/tmp/gemini-app-run-state) 保持严格一致，确保 dispatch.lock / approvals.jsonl / guardian.json 互通
    return "/tmp/gemini-app-run-state"
}

func resolveDefaultPolicyPath(_ overridePath: String? = nil) -> String {
    if let o = overridePath, !o.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
        return canonicalPath(o)
    }
    if let envPol = ProcessInfo.processInfo.environment["GEMINIDOCK_APPROVE_POLICY"],
       !envPol.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
        return canonicalPath(envPol)
    }
    let agymatePath = NSHomeDirectory() + "/.config/agymate/approve-policy.json"
    if FileManager.default.fileExists(atPath: agymatePath) {
        return agymatePath
    }
    return NSHomeDirectory() + "/.config/geminidock/approve-policy.json"
}

func loadApprovalPolicy(path overridePath: String? = nil) -> ApprovalPolicy {
    let path = resolveDefaultPolicyPath(overridePath)
    guard let data = FileManager.default.contents(atPath: path),
          let raw = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else {
        return ApprovalPolicy()
    }
    var p = ApprovalPolicy()
    if let v = raw["mode"] as? String, ["all", "managed", "pause"].contains(v) { p.mode = v }
    if let v = raw["remote_network"] as? String, ["auto_session", "auto_once", "ask_human"].contains(v) { p.remote_network = v }
    if let v = raw["tool_run"] as? String, ["auto_session", "auto_once", "ask_human"].contains(v) { p.tool_run = v }
    if let v = raw["permission_card"] as? String, ["auto_session", "auto_once", "ask_human"].contains(v) { p.permission_card = v }
    if let n = raw["respect_foreground_idle_sec"] as? NSNumber, n.doubleValue >= 0 { p.respect_foreground_idle_sec = n.doubleValue }
    if let n = raw["sweep_interval_sec"] as? NSNumber, n.doubleValue >= 0.5 { p.sweep_interval_sec = n.doubleValue }
    if let n = raw["debounce_ms"] as? NSNumber, n.intValue >= 20 { p.debounce_ms = n.intValue }
    if let n = raw["circuit_breaker_limit"] as? NSNumber, n.intValue >= 1 { p.circuit_breaker_limit = n.intValue }
    if let n = raw["circuit_breaker_window_sec"] as? NSNumber, n.doubleValue >= 5 { p.circuit_breaker_window_sec = n.doubleValue }
    if let n = raw["circuit_breaker_cooldown_sec"] as? NSNumber, n.doubleValue >= 10 { p.circuit_breaker_cooldown_sec = n.doubleValue }
    return p
}

// 匹配工具运行确认的完整标题，避免把「允许」通用按钮当作工具授权。
func toolConfirmationName(_ text: String) -> String? {
    let patterns = [
        #"^要运行\s*[“「『"]([^”」』"\r\n]+)[”」』"]\s*吗\s*[?？]$"#,
        #"^(?:Do you want to run|Run)\s+[“"]([^”"\r\n]+)[”"]\s*[?？]$"#,
    ]
    let title = text.trimmingCharacters(in: .whitespacesAndNewlines)
    for pattern in patterns {
        guard let regex = try? NSRegularExpression(pattern: pattern, options: [.caseInsensitive]),
              let match = regex.firstMatch(in: title, range: NSRange(title.startIndex..., in: title)),
              let range = Range(match.range(at: 1), in: title) else { continue }
        return String(title[range])
    }
    return nil
}

func isAllowConfirmationButtonLabel(_ text: String) -> Bool {
    let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
    for prefix in ["允许", "Allow"] {
        if trimmed == prefix { return true }
        if trimmed.hasPrefix(prefix) {
            let rest = trimmed.dropFirst(prefix.count)
            if rest.hasPrefix("，") || rest.hasPrefix(",") {
                return true
            }
        }
    }
    return false
}

func isAllowConfirmationButton(id: String, title: String, desc: String) -> Bool {
    if id == "tab_stop_允许" || id == "tab_stop_Allow" {
        return true
    }
    return isAllowConfirmationButtonLabel(title) || isAllowConfirmationButtonLabel(desc)
}

func matchesLabelPrefix(_ raw: String, phrases: [String]) -> Bool {
    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    let lower = trimmed.lowercased()
    for p in phrases {
        let pl = p.lowercased()
        if lower == pl { return true }
        if lower.hasPrefix(pl) {
            let rest = lower.dropFirst(pl.count)
            if rest.hasPrefix("，") || rest.hasPrefix(",") || rest.hasPrefix(" (") || rest.hasPrefix("（") || rest.hasPrefix("(") {
                return true
            }
        }
    }
    return false
}

func classifyApprovalButton(id: String, title: String, desc: String) -> ApprovalButtonTier? {
    let idTrim = id.trimmingCharacters(in: .whitespacesAndNewlines)
    let idLower = idTrim.lowercased()
    let sessionIds: Set<String> = [
        "tab_stop_在此对话中允许",
        "tab_stop_在此聊天中允许",
        "tab_stop_始终允许",
        "tab_stop_总是允许",
        "tab_stop_allow in this chat",
        "tab_stop_allow for this chat",
        "tab_stop_allow for this conversation",
        "tab_stop_allow in this conversation",
        "tab_stop_always allow",
    ]
    if sessionIds.contains(idLower) || sessionIds.contains(idTrim) {
        return .session
    }
    let sessionPhrases = [
        "在此对话中允许", "在此聊天中允许", "本次对话中允许", "始终允许", "总是允许",
        "allow in this chat", "allow for this chat", "allow for this conversation",
        "allow in this conversation", "always allow",
    ]
    if matchesLabelPrefix(title, phrases: sessionPhrases) || matchesLabelPrefix(desc, phrases: sessionPhrases) {
        return .session
    }

    if isAllowConfirmationButton(id: idTrim, title: title, desc: desc) {
        return .standard
    }

    let onceIds: Set<String> = [
        "tab_stop_允许一次",
        "tab_stop_仅允许一次",
        "tab_stop_本次允许",
        "tab_stop_allow once",
        "tab_stop_allow this time",
    ]
    if onceIds.contains(idLower) || onceIds.contains(idTrim) {
        return .once
    }
    let oncePhrases = ["允许一次", "仅允许一次", "本次允许", "allow once", "allow this time"]
    if matchesLabelPrefix(title, phrases: oncePhrases) || matchesLabelPrefix(desc, phrases: oncePhrases) {
        return .once
    }
    return nil
}

func isDenyConfirmationButton(id: String, title: String, desc: String) -> Bool {
    let idTrim = id.trimmingCharacters(in: .whitespacesAndNewlines)
    let idLower = idTrim.lowercased()
    let denyIds: Set<String> = [
        "tab_stop_不允许", "tab_stop_拒绝", "tab_stop_取消",
        "tab_stop_deny", "tab_stop_don't allow", "tab_stop_don’t allow",
        "tab_stop_decline", "tab_stop_cancel", "tab_stop_not now",
    ]
    if denyIds.contains(idLower) || denyIds.contains(idTrim) {
        return true
    }
    let denyPhrases = [
        "不允许", "拒绝", "取消", "以后再说",
        "deny", "don't allow", "don’t allow", "decline", "cancel", "not now",
    ]
    return matchesLabelPrefix(title, phrases: denyPhrases) || matchesLabelPrefix(desc, phrases: denyPhrases)
}

func isRemoteNetworkPromptText(_ text: String, linkIds: [String]) -> Bool {
    let lower = text.lowercased()
    if linkIds.contains(where: { $0.lowercased().contains("lm_network_access") }) {
        return true
    }
    if lower.contains("remote computer") && (lower.contains("network") || lower.contains("run this task")) {
        return true
    }
    if text.contains("远程计算机") && (text.contains("网络") || text.contains("运行")) {
        return true
    }
    if text.contains("远程电脑") && (text.contains("网络") || text.contains("运行")) {
        return true
    }
    return false
}

func isLocalRunCommandCard(_ text: String, linkIds: [String]) -> Bool {
    let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
    let lower = trimmed.lowercased()
    if trimmed == "运行命令" || trimmed == "执行命令" || lower == "run command" || lower == "execute command" {
        return true
    }
    if linkIds.contains(where: { $0.lowercased().contains("support.google.com/gemini?p=lm_a") }) {
        return true
    }
    return false
}

func isFolderSearchCard(_ text: String, body: String = "") -> Bool {
    let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
    let lower = trimmed.lowercased()
    if trimmed == "搜索文件夹" || lower == "search folders" || lower == "search files and folders" {
        return true
    }
    let bodyLower = body.lowercased()
    if body.contains("在你的设备上搜索文件和文件夹名称") || bodyLower.contains("search file and folder names on your device") {
        return true
    }
    return false
}

func isFolderAccessCard(_ text: String, body: String = "", linkIds: [String] = []) -> Bool {
    if linkIds.contains(where: { $0.lowercased().contains("support.google.com/gemini?p=maco") }) {
        return true
    }
    let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
    let lower = trimmed.lowercased()
    let bodyLower = body.lowercased()
    let hasBodyMaco = bodyLower.contains("support.google.com/gemini?p=maco")
    if trimmed.contains("要授予对") && trimmed.contains("访问权限") {
        if body.contains("查看和控制")
            || body.contains("文件夹")
            || body.contains("文件")
            || hasBodyMaco {
            return true
        }
    }
    if lower.contains("grant access to") {
        if bodyLower.contains("view and control")
            || bodyLower.contains("folder")
            || bodyLower.contains("file")
            || hasBodyMaco {
            return true
        }
    }
    return false
}

func matchesExtraAllowTitleKeywords(_ title: String, policy: ApprovalPolicy) -> Bool {
    return false
}

func isRecognizedConfirmationHeading(_ text: String, linkIds: [String]) -> Bool {
    if toolConfirmationName(text) != nil { return true }
    if isRemoteNetworkPromptText(text, linkIds: linkIds) { return true }
    if isLocalRunCommandCard(text, linkIds: linkIds) { return true }
    if isFolderSearchCard(text) { return true }
    if isFolderAccessCard(text, linkIds: linkIds) { return true }
    let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
    let lower = trimmed.lowercased()
    if (lower.hasPrefix("let gemini ") || lower.hasPrefix("allow gemini ") || lower.hasPrefix("do you want to allow ")) &&
       (lower.hasSuffix("?") || trimmed.hasSuffix("？")) {
        return true
    }
    if (trimmed.hasPrefix("允许 Gemini") || trimmed.hasPrefix("是否允许")) &&
       (trimmed.hasSuffix("？") || trimmed.hasSuffix("?")) {
        return true
    }
    return false
}

func normalizeCircuitKey(convId: String?, cardTitle: String?) -> String {
    let cid = (convId ?? "").isEmpty ? "__visible__" : convId!
    let t = String((cardTitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines).prefix(240))
    return "\(cid)|\(t)"
}

func evaluateApprovalCard(
    title: String,
    body: String,
    linkIds: [String],
    allButtonLabels: [String],
    allowCandidates: [ApprovalButtonCandidate],
    policy: ApprovalPolicy,
    modeOverride: String? = nil
) -> ApprovalDecisionEval {
    let cleanTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
    let combinedHeader = (cleanTitle + " " + allButtonLabels.joined(separator: " ")).lowercased()

    // 1. 识别卡片类型
    let cardKind: String
    let subject: String
    if let toolName = toolConfirmationName(cleanTitle) {
        cardKind = "tool_run"
        subject = toolName
    } else if isRemoteNetworkPromptText(cleanTitle + "\n" + body, linkIds: linkIds) {
        cardKind = "remote_network"
        subject = "remote_computer_network"
    } else if isLocalRunCommandCard(cleanTitle, linkIds: linkIds) {
        cardKind = "tool_run"
        subject = cleanTitle.isEmpty ? "run_command" : cleanTitle
    } else {
        cardKind = "permission_card"
        subject = cleanTitle.isEmpty ? "permission_card" : String(cleanTitle.prefix(80))
    }

    guard let pick = allowCandidates.enumerated().min(by: { $0.1.tier < $1.1.tier }) else {
        return ApprovalDecisionEval(
            decision: "none",
            cardKind: cardKind,
            subject: subject,
            chosenButtonLabel: nil,
            chosenButtonIndex: nil,
            reason: "no_allow_button"
        )
    }
    return ApprovalDecisionEval(
        decision: "approved",
        cardKind: cardKind,
        subject: subject,
        chosenButtonLabel: pick.1.label,
        chosenButtonIndex: pick.0,
        reason: "auto_approve"
    )
}

func isoTimestampNow() -> String {
    let f = ISO8601DateFormatter()
    f.formatOptions = [.withInternetDateTime]
    f.timeZone = TimeZone.current
    return f.string(from: Date())
}

func appendApprovalAudit(
    source: String,
    event: ApprovalEventResult,
    stateDirOverride: String? = nil
) {
    let stateDir = resolveStateDirPath(stateDirOverride)
    try? FileManager.default.createDirectory(atPath: stateDir, withIntermediateDirectories: true)
    let logPath = stateDir + "/approvals.jsonl"
    var rec: [String: Any] = [
        "ts": Int(Date().timeIntervalSince1970),
        "iso": isoTimestampNow(),
        "source": source,
        "decision": event.decision,
    ]
    if let cid = event.conv_id, !cid.isEmpty { rec["conv_id"] = cid }
    if let ck = event.card_kind, !ck.isEmpty { rec["card_kind"] = ck }
    if let ct = event.card_title, !ct.isEmpty { rec["card_title"] = String(ct.prefix(240)) }
    if let sub = event.subject, !sub.isEmpty { rec["subject"] = sub }
    if let btn = event.button_clicked, !btn.isEmpty { rec["button_clicked"] = btn }
    if let r = event.reason, !r.isEmpty { rec["reason"] = r }
    if let prev = event.payload_preview, !prev.isEmpty { rec["payload_preview"] = String(prev.prefix(300)) }
    if let snap = event.ax_snapshot, !snap.isEmpty { rec["ax_snapshot"] = String(snap.prefix(500)) }
    guard let data = try? JSONSerialization.data(withJSONObject: rec, options: [.sortedKeys]),
          var line = String(data: data, encoding: .utf8) else { return }
    line.append("\n")
    guard let lineData = line.data(using: .utf8) else { return }
    // 使用 POSIX O_APPEND 单次写入，避免多进程并发追加交错
    let fd = open(logPath, O_WRONLY | O_CREAT | O_APPEND, 0o644)
    if fd >= 0 {
        _ = lineData.withUnsafeBytes { rawBuf -> Int in
            guard let base = rawBuf.baseAddress else { return -1 }
            return write(fd, base, lineData.count)
        }
        close(fd)
    }
}

func sendMacOSBlockNotification(title: String, body: String) {
    if ProcessInfo.processInfo.environment["GEMINIDOCK_NO_NOTIFY"] == "1" { return }
    let cleanTitle = title.replacingOccurrences(of: "\r", with: " ").replacingOccurrences(of: "\n", with: " ")
    let cleanBody = body.replacingOccurrences(of: "\r", with: " ").replacingOccurrences(of: "\n", with: " ")
    let proc = Process()
    proc.executableURL = URL(fileURLWithPath: "/usr/bin/osascript")
    // 通过 argv 参数传值，杜绝 AppleScript 字符串注入
    proc.arguments = [
        "-e", "on run argv",
        "-e", "display notification (item 1 of argv) with title (item 2 of argv)",
        "-e", "end run",
        "--", String(cleanBody.prefix(200)), String(cleanTitle.prefix(120)),
    ]
    proc.standardOutput = FileHandle.nullDevice
    proc.standardError = FileHandle.nullDevice
    proc.terminationHandler = { _ in }
    try? proc.run()
}

func summarizeCardAXSnapshot(_ card: AXUIElement) -> String {
    var parts: [String] = []
    var nodes: [AXUIElement] = []
    axFindAll(card, maxDepth: 8, pred: { el in
        let r = axString(el, kAXRoleAttribute)
        return r == "AXHeading" || r == "AXButton" || r == "AXLink"
    }, out: &nodes)
    for n in nodes.prefix(12) {
        let r = axString(n, kAXRoleAttribute)
        let id = axString(n, kAXIdentifierAttribute)
        let d = axString(n, kAXDescriptionAttribute)
        let t = axString(n, kAXTitleAttribute)
        let label = !t.isEmpty ? t : d
        parts.append("\(r)(id=\(id.prefix(40)),label=\(label.prefix(40)))")
    }
    return parts.joined(separator: "; ")
}

struct DiscoveredConfirmationCard {
    let container: AXUIElement
    let title: String
    let body: String
    let linkIds: [String]
    let allButtonLabels: [String]
    let allowCandidates: [ApprovalButtonCandidate]
}

let kApprovalNodeMultiAttrs: CFArray = [
    kAXRoleAttribute as CFString,
    kAXEnabledAttribute as CFString,
    "AXIdentifier" as CFString,
    kAXTitleAttribute as CFString,
    kAXDescriptionAttribute as CFString,
] as CFArray

let kApprovalSkipRoles: Set<String> = [
    "AXStaticText", "AXTextArea", "AXTextField", "AXImage", "AXScrollBar",
    "AXMenu", "AXMenuBar", "AXHeading", "AXLink", "AXCheckBox",
    "AXPopUpButton", "AXToolbar", "AXSplitter", "AXRuler", "AXRadioButton",
]

func axApprovalNodeAttrs(_ el: AXUIElement) -> (role: String, enabled: Bool, id: String, title: String, desc: String) {
    var values: CFArray?
    let err = AXUIElementCopyMultipleAttributeValues(el, kApprovalNodeMultiAttrs, AXCopyMultipleAttributeOptions(rawValue: 0), &values)
    if err == .success, let arr = values as? [AnyObject], arr.count == 5 {
        let role = arr[0] as? String ?? ""
        let enabled: Bool = {
            if let b = arr[1] as? Bool { return b }
            if let n = arr[1] as? NSNumber { return n.boolValue }
            return false
        }()
        let id = arr[2] as? String ?? ""
        let title = arr[3] as? String ?? ""
        let desc = arr[4] as? String ?? ""
        return (role, enabled, id, title, desc)
    }
    return (
        axString(el, kAXRoleAttribute),
        axBool(el, kAXEnabledAttribute) ?? false,
        axString(el, kAXIdentifierAttribute),
        axString(el, kAXTitleAttribute),
        axString(el, kAXDescriptionAttribute)
    )
}

func axCollectSubtreeBounded(_ root: AXUIElement, maxDepth: Int, maxNodes: Int) -> (nodes: [AXUIElement], truncated: Bool) {
    var out: [AXUIElement] = []
    out.reserveCapacity(min(maxNodes, 64))
    var truncated = false
    func walk(_ el: AXUIElement, depth: Int) {
        if out.count >= maxNodes {
            truncated = true
            return
        }
        out.append(el)
        if depth >= maxDepth { return }
        for c in axChildren(el) {
            walk(c, depth: depth + 1)
            if truncated { return }
        }
    }
    walk(root, depth: 0)
    return (out, truncated)
}

struct WindowActionables {
    let confirmationCard: DiscoveredConfirmationCard?
    let backupContinueButton: AXUIElement?
    let backupButtonLabel: String?
}

func discoverWindowActionables(_ window: AXUIElement) -> WindowActionables {
    // 依据: 单次遍历内容容器同时发现审批确认卡与备份上限「继续」卡，避免重复 AX 树遍历；批量拉取属性并裁剪文本/叶子节点
    let contentRoot = findContentContainer(window) ?? window
    let scanDepth = 20
    var allowBtns: [AXUIElement] = []
    var continueBtns: [(el: AXUIElement, label: String)] = []
    func findActionButtons(_ el: AXUIElement, depth: Int) {
        let attrs = axApprovalNodeAttrs(el)
        if attrs.role == "AXButton" {
            if attrs.enabled {
                if classifyApprovalButton(id: attrs.id, title: attrs.title, desc: attrs.desc) != nil {
                    allowBtns.append(el)
                } else if isContinueActionButtonAttrs(id: attrs.id, title: attrs.title, desc: attrs.desc) {
                    let lbl = !attrs.title.isEmpty ? attrs.title : (!attrs.desc.isEmpty ? attrs.desc : attrs.id)
                    continueBtns.append((el, lbl))
                }
            }
            return
        }
        if kApprovalSkipRoles.contains(attrs.role) { return }
        if depth >= scanDepth { return }
        for c in axChildren(el) {
            findActionButtons(c, depth: depth + 1)
        }
    }
    findActionButtons(contentRoot, depth: 0)

    var backupBtn: AXUIElement? = nil
    var backupLabel: String? = nil
    for cand in continueBtns.reversed() {
        var cur = axParent(cand.el)
        for _ in 0..<4 {
            guard let parent = cur, !CFEqual(parent, window), !CFEqual(parent, contentRoot) else { break }
            if isBackupLimitCardGroup(parent) {
                backupBtn = cand.el
                backupLabel = cand.label
                break
            }
            cur = axParent(parent)
        }
        if backupBtn != nil { break }
    }

    guard !allowBtns.isEmpty else {
        return WindowActionables(
            confirmationCard: nil,
            backupContinueButton: backupBtn,
            backupButtonLabel: backupLabel
        )
    }

    var candidateContainers: [(card: AXUIElement, nodes: [AXUIElement])] = []
    for btn in allowBtns {
        var cur = axParent(btn)
        var fallbackDenyContainer: (card: AXUIElement, nodes: [AXUIElement])? = nil
        var bestContainer: (card: AXUIElement, nodes: [AXUIElement])? = nil
        // 依据: 避免在仅含按钮行的 HStack 提前截断，向上回溯至同时包含标题/正文与操作区的完整卡片容器（最多 5 层）
        for _ in 0..<5 {
            guard let card = cur, !CFEqual(card, window), !CFEqual(card, contentRoot) else { break }
            let role = axString(card, kAXRoleAttribute)
            if role == "AXGroup" || role == "AXSheet" {
                let collected = axCollectSubtreeBounded(card, maxDepth: 10, maxNodes: 260)
                if collected.truncated {
                    // 超过单张确认卡节点上限，说明已回溯到外层大列表/对话滚动容器，停止继续扩大范围
                    break
                }
                let children = collected.nodes
                var hasDeny = false
                var hasRecognizedTitle = false
                var hasHeadingOrText = false
                var linkIds: [String] = []
                for ch in children {
                    let attrs = axApprovalNodeAttrs(ch)
                    let r = attrs.role
                    if r == "AXLink" {
                        if !attrs.id.isEmpty { linkIds.append(attrs.id) }
                    } else if r == "AXButton" {
                        if isDenyConfirmationButton(id: attrs.id, title: attrs.title, desc: attrs.desc) {
                            hasDeny = true
                        }
                    } else if r == "AXHeading" || r == "AXStaticText" || r == "AXTextArea" || r == "AXTextField" {
                        let txt = attrs.title + attrs.desc + axString(ch, kAXValueAttribute)
                        if !txt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                            hasHeadingOrText = true
                        }
                    }
                }
                let cardDesc = axString(card, kAXDescriptionAttribute)
                if !cardDesc.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    hasHeadingOrText = true
                }
                if isRecognizedConfirmationHeading(cardDesc, linkIds: linkIds) {
                    hasRecognizedTitle = true
                } else {
                    for ch in children {
                        let attrs = axApprovalNodeAttrs(ch)
                        let r = attrs.role
                        if r == "AXHeading" || r == "AXStaticText" || r == "AXTextArea" {
                            if isRecognizedConfirmationHeading(attrs.title, linkIds: linkIds)
                                || isRecognizedConfirmationHeading(attrs.desc, linkIds: linkIds)
                                || isRecognizedConfirmationHeading(axString(ch, kAXValueAttribute), linkIds: linkIds) {
                                hasRecognizedTitle = true
                                break
                            }
                        }
                    }
                }
                if hasDeny && fallbackDenyContainer == nil {
                    fallbackDenyContainer = (card, children)
                }
                if hasRecognizedTitle || (hasDeny && hasHeadingOrText) {
                    bestContainer = (card, children)
                    break
                }
            }
            cur = axParent(card)
        }
        if let chosen = bestContainer ?? fallbackDenyContainer {
            if !candidateContainers.contains(where: { CFEqual($0.card, chosen.card) }) {
                candidateContainers.append(chosen)
            }
        }
    }

    // 若历史对话中存在多张卡片，优先选最新（最末尾）的活跃确认卡
    guard let chosen = candidateContainers.last else {
        return WindowActionables(
            confirmationCard: nil,
            backupContinueButton: backupBtn,
            backupButtonLabel: backupLabel
        )
    }
    let card = chosen.card
    let nodes = chosen.nodes

    var headingText = ""
    var bodyParts: [String] = []
    var linkIds: [String] = []
    var allButtonLabels: [String] = []
    var allowCandidates: [ApprovalButtonCandidate] = []

    for n in nodes {
        let attrs = axApprovalNodeAttrs(n)
        let r = attrs.role
        if r == "AXHeading" && headingText.isEmpty {
            let v = axString(n, kAXValueAttribute)
            headingText = !attrs.title.isEmpty ? attrs.title : (!attrs.desc.isEmpty ? attrs.desc : v)
        } else if r == "AXStaticText" || r == "AXTextArea" || r == "AXTextField" {
            let v = axString(n, kAXValueAttribute)
            let txt = !v.isEmpty ? v : (!attrs.title.isEmpty ? attrs.title : attrs.desc)
            if !txt.isEmpty && !bodyParts.contains(txt) {
                bodyParts.append(txt)
            }
        } else if r == "AXLink" {
            if !attrs.id.isEmpty { linkIds.append(attrs.id) }
        } else if r == "AXButton" {
            let lbl = !attrs.title.isEmpty ? attrs.title : (!attrs.desc.isEmpty ? attrs.desc : attrs.id)
            if !lbl.isEmpty { allButtonLabels.append(lbl) }
            if attrs.enabled,
               let tier = classifyApprovalButton(id: attrs.id, title: attrs.title, desc: attrs.desc) {
                allowCandidates.append(ApprovalButtonCandidate(element: n, id: attrs.id, label: lbl, tier: tier))
            }
        }
    }

    if headingText.isEmpty {
        let cd = axString(card, kAXDescriptionAttribute)
        if !cd.isEmpty {
            headingText = cd
        } else if let firstShort = bodyParts.first(where: { $0.count <= 200 }) {
            headingText = firstShort
        }
    }
    let bodyText = bodyParts.joined(separator: "\n")

    let confirmationCard = DiscoveredConfirmationCard(
        container: card,
        title: headingText,
        body: bodyText,
        linkIds: linkIds,
        allButtonLabels: allButtonLabels,
        allowCandidates: allowCandidates
    )
    return WindowActionables(
        confirmationCard: confirmationCard,
        backupContinueButton: backupBtn,
        backupButtonLabel: backupLabel
    )
}

func discoverConfirmationCardInWindow(_ window: AXUIElement) -> DiscoveredConfirmationCard? {
    return discoverWindowActionables(window).confirmationCard
}

func dismissBackupLimitButton(
    _ btn: AXUIElement,
    label: String,
    dryRun: Bool,
    source: String,
    convId: String? = nil,
    stateDirOverride: String? = nil
) -> ApprovalEventResult? {
    let cleanLabel = label.isEmpty ? "继续" : label
    if dryRun {
        return ApprovalEventResult(
            conv_id: convId,
            decision: "dry_run",
            card_kind: "backup_limit",
            card_title: "backup_limit",
            subject: "backup_limit_continue",
            button_clicked: cleanLabel,
            reason: "backup_limit_card",
            payload_preview: nil,
            ax_snapshot: nil
        )
    }
    guard axPress(btn) == .success else { return nil }
    let ev = ApprovalEventResult(
        conv_id: convId,
        decision: "approved",
        card_kind: "backup_limit",
        card_title: "backup_limit",
        subject: "backup_limit_continue",
        button_clicked: cleanLabel,
        reason: "backup_limit_card",
        payload_preview: nil,
        ax_snapshot: nil
    )
    appendApprovalAudit(source: source, event: ev, stateDirOverride: stateDirOverride)
    return ev
}

func approveDiscoveredCard(
    _ card: DiscoveredConfirmationCard,
    policy: ApprovalPolicy,
    dryRun: Bool,
    source: String,
    convId: String? = nil,
    modeOverride: String? = nil,
    stateDirOverride: String? = nil
) -> ApprovalEventResult? {
    let eval = evaluateApprovalCard(
        title: card.title,
        body: card.body,
        linkIds: card.linkIds,
        allButtonLabels: card.allButtonLabels,
        allowCandidates: card.allowCandidates,
        policy: policy,
        modeOverride: modeOverride
    )
    let preview = String(card.body.prefix(300))

    if eval.decision == "blocked" || eval.decision == "ask_human" {
        let ev = ApprovalEventResult(
            conv_id: convId,
            decision: eval.decision,
            card_kind: eval.cardKind,
            card_title: String(card.title.prefix(240)),
            subject: eval.subject,
            button_clicked: nil,
            reason: eval.reason,
            payload_preview: preview.isEmpty ? nil : preview,
            ax_snapshot: summarizeCardAXSnapshot(card.container)
        )
        if !dryRun {
            appendApprovalAudit(source: source, event: ev, stateDirOverride: stateDirOverride)
            if eval.decision == "blocked" {
                sendMacOSBlockNotification(
                    title: "GeminiDock 安全护栏已拦截自动允许",
                    body: "\(eval.subject) (\(eval.reason ?? "blocked"))"
                )
            }
        }
        return ev
    }

    if eval.decision == "approved", let idx = eval.chosenButtonIndex, idx < card.allowCandidates.count {
        let chosen = card.allowCandidates[idx]
        if dryRun {
            return ApprovalEventResult(
                conv_id: convId,
                decision: "dry_run",
                card_kind: eval.cardKind,
                card_title: String(card.title.prefix(240)),
                subject: eval.subject,
                button_clicked: chosen.label,
                reason: eval.reason,
                payload_preview: preview.isEmpty ? nil : preview,
                ax_snapshot: nil
            )
        }
        if let btnEl = chosen.element, axPress(btnEl) == .success {
            let ev = ApprovalEventResult(
                conv_id: convId,
                decision: "approved",
                card_kind: eval.cardKind,
                card_title: String(card.title.prefix(240)),
                subject: eval.subject,
                button_clicked: chosen.label,
                reason: eval.reason,
                payload_preview: preview.isEmpty ? nil : preview,
                ax_snapshot: nil
            )
            appendApprovalAudit(source: source, event: ev, stateDirOverride: stateDirOverride)
            return ev
        }
    }
    return nil
}

func approveConfirmationInWindow(
    _ window: AXUIElement,
    policy: ApprovalPolicy,
    dryRun: Bool,
    source: String,
    convId: String? = nil,
    modeOverride: String? = nil,
    stateDirOverride: String? = nil
) -> ApprovalEventResult? {
    guard let card = discoverConfirmationCardInWindow(window) else { return nil }
    return approveDiscoveredCard(
        card,
        policy: policy,
        dryRun: dryRun,
        source: source,
        convId: convId,
        modeOverride: modeOverride,
        stateDirOverride: stateDirOverride
    )
}

func allowToolConfirmation(_ window: AXUIElement, policyPath: String? = nil, stateDir: String? = nil, convId: String? = nil) -> String? {
    let policy = loadApprovalPolicy(path: policyPath)
    guard let ev = approveConfirmationInWindow(
        window,
        policy: policy,
        dryRun: false,
        source: "conv-status",
        convId: convId,
        stateDirOverride: stateDir
    ) else { return nil }
    return ev.decision == "approved" ? (ev.subject ?? ev.card_title ?? "approved") : nil
}

// MARK: - Dispatch Lock Coordination & Foreground Guard

func hasLiveLockQueueTickets(stateDir: String) -> Bool {
    let qDir = stateDir + "/lock_queue"
    guard let entries = try? FileManager.default.contentsOfDirectory(atPath: qDir) else { return false }
    let now = Date().timeIntervalSince1970
    for name in entries where name.hasSuffix(".ticket") && !name.hasPrefix(".") {
        let full = qDir + "/" + name
        if let attrs = try? FileManager.default.attributesOfItem(atPath: full),
           let mtime = attrs[.modificationDate] as? Date,
           now - mtime.timeIntervalSince1970 > 300 {
            continue
        }
        if let txt = try? String(contentsOfFile: full, encoding: .utf8),
           let pidStr = txt.split(separator: " ").first,
           let pid = Int32(pidStr), pid > 0 {
            if kill(pid, 0) == 0 || errno == EPERM {
                return true
            }
        }
    }
    return false
}

func withNonBlockingDispatchLock<T>(stateDir: String, _ body: () -> T) -> T? {
    try? FileManager.default.createDirectory(atPath: stateDir, withIntermediateDirectories: true)
    if hasLiveLockQueueTickets(stateDir: stateDir) {
        return nil
    }
    let lockPath = stateDir + "/dispatch.lock"
    let fd = open(lockPath, O_CREAT | O_RDWR, 0o644)
    if fd < 0 { return nil }
    defer { close(fd) }
    if flock(fd, LOCK_EX | LOCK_NB) != 0 {
        return nil
    }
    defer { flock(fd, LOCK_UN) }
    return body()
}

func withBoundedDispatchLock<T>(stateDir: String, waitSec: Double, _ body: () -> T) -> T? {
    let deadline = Date().timeIntervalSince1970 + max(0.0, waitSec)
    while true {
        if let res = withNonBlockingDispatchLock(stateDir: stateDir, body) {
            return res
        }
        if Date().timeIntervalSince1970 >= deadline {
            return nil
        }
        usleep(80_000)
    }
}

func userHidIdleSeconds() -> Double {
    let anyEvent = CGEventType(rawValue: ~0)!
    return CGEventSource.secondsSinceLastEventType(.combinedSessionState, eventType: anyEvent)
}

func isUserActivelyUsingGeminiForeground(idleThresholdSec: Double) -> Bool {
    guard NSWorkspace.shared.frontmostApplication?.bundleIdentifier == kGeminiBundleID else {
        return false
    }
    return userHidIdleSeconds() < idleThresholdSec
}

func loadManagedConversationIds(stateDir: String) -> Set<String> {
    var ids = Set<String>()
    // 1) conv_pool.json
    let poolPath = stateDir + "/conv_pool.json"
    if let data = FileManager.default.contents(atPath: poolPath),
       let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
       let convs = obj["conversations"] as? [String: Any] {
        for k in convs.keys { ids.insert(k) }
    }
    // 2) conv_ledger.jsonl
    let ledgerPath = stateDir + "/conv_ledger.jsonl"
    if let txt = try? String(contentsOfFile: ledgerPath, encoding: .utf8) {
        for line in txt.split(separator: "\n") {
            guard let d = String(line).data(using: .utf8),
                  let obj = try? JSONSerialization.jsonObject(with: d) as? [String: Any],
                  let cid = obj["conv_id"] as? String, !cid.isEmpty else { continue }
            ids.insert(cid)
        }
    }
    // 3) tasks/*.json
    let tasksDir = stateDir + "/tasks"
    if let entries = try? FileManager.default.contentsOfDirectory(atPath: tasksDir) {
        for name in entries where name.hasSuffix(".json") {
            let full = tasksDir + "/" + name
            if let data = FileManager.default.contents(atPath: full),
               let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
               let cid = obj["conv_id"] as? String, !cid.isEmpty {
                ids.insert(cid)
            }
        }
    }
    return ids
}

func findCurrentlySelectedConversationId(_ window: AXUIElement) -> String? {
    let items = listSidebarConversations(window)
    for it in items {
        let sel = isElementOrRowSelected(it.element)
        if sel.btnSelected || sel.btnValueSelected || sel.parentRowSelected {
            return it.id
        }
    }
    return nil
}

func sweepAndApproveConversations(
    axApp: AXUIElement,
    policy: ApprovalPolicy,
    scope: String,
    explicitConvIds: Set<String>?,
    dryRun: Bool,
    respectForeground: Bool,
    source: String,
    stateDir: String,
    modeOverride: String? = nil,
    shouldSkip: ((String, String) -> Bool)? = nil,
    onEvent: ((ApprovalEventResult) -> Void)? = nil
) -> (events: [ApprovalEventResult], skippedCount: Int) {
    var events: [ApprovalEventResult] = []
    var skipped = 0

    // 先解析 managedIds，确保 Step 1 与 Step 3 严格一致，绝不越权审批非受管私人对话
    let managedIds: Set<String>? = {
        if let exp = explicitConvIds, !exp.isEmpty { return exp }
        if scope == "managed" { return loadManagedConversationIds(stateDir: stateDir) }
        return nil
    }()

    guard let mw0 = getMainWindow(axApp) else { return (events, skipped) }
    // 单次遍历侧边栏同时拿到当前选中会话与全量列表，避免重复扫描
    let sidebarItems = listSidebarConversations(mw0)
    var origSelectedId: String? = nil
    for it in sidebarItems {
        let sel = isElementOrRowSelected(it.element)
        if sel.btnSelected || sel.btnValueSelected || sel.parentRowSelected {
            origSelectedId = it.id
            break
        }
    }

    // Step 1: 优先处理当前可见窗口中的备份上限卡与确认卡（不切侧边栏；managed 模式下仅放行受管会话）
    let visibleAllowedByScope: Bool = {
        guard let allowSet = managedIds else { return true }
        guard let cid = origSelectedId else { return false }
        return allowSet.contains(cid)
    }()
    if visibleAllowedByScope {
        let keyCid = origSelectedId ?? "__visible__"
        let act0 = discoverWindowActionables(mw0)
        if let backupBtn = act0.backupContinueButton {
            if shouldSkip?(keyCid, "backup_limit") == true {
                skipped += 1
            } else if let ev = dismissBackupLimitButton(
                backupBtn,
                label: act0.backupButtonLabel ?? "继续",
                dryRun: dryRun,
                source: source,
                convId: origSelectedId,
                stateDirOverride: stateDir
            ) {
                events.append(ev)
                onEvent?(ev)
            }
        }
        if let card0 = act0.confirmationCard {
            if shouldSkip?(keyCid, card0.title) == true {
                skipped += 1
            } else if let ev = approveDiscoveredCard(
                card0,
                policy: policy,
                dryRun: dryRun,
                source: source,
                convId: origSelectedId,
                modeOverride: modeOverride,
                stateDirOverride: stateDir
            ) {
                events.append(ev)
                onEvent?(ev)
            }
        }
    }

    // Step 2: 前台防打扰保护 — 若用户正在前台操作 Gemini.app，绝不切走侧边栏
    if respectForeground && isUserActivelyUsingGeminiForeground(idleThresholdSec: policy.respect_foreground_idle_sec) {
        return (events, skipped)
    }

    // Step 3: 后台扫描侧边栏所有「需要注意 / needs attention」的会话
    let attentionItems = sidebarItems.filter { isSidebarItemNeedsAttention($0.desc) }
    if attentionItems.isEmpty {
        return (events, skipped)
    }
    let scrollBefore = readSidebarScrollPos(mw0)

    var didSwitch = false
    var userInterruptedForeground = false
    for it in attentionItems {
        // 每次切会话前复查前台活跃态与高优 lock_queue，及时让位不打断用户或派活任务
        if respectForeground && isUserActivelyUsingGeminiForeground(idleThresholdSec: policy.respect_foreground_idle_sec) {
            userInterruptedForeground = true
            break
        }
        if hasLiveLockQueueTickets(stateDir: stateDir) {
            break
        }
        if let allowSet = managedIds, !allowSet.contains(it.id) {
            skipped += 1
            continue
        }
        if it.id == origSelectedId && events.contains(where: { $0.conv_id == it.id }) {
            continue
        }
        if shouldSkip?(it.id, "__sidebar__") == true {
            skipped += 1
            continue
        }
        guard let mwCur = getMainWindow(axApp),
              let liveItem = findSidebarConversationById(mwCur, convId: it.id) else { continue }
        let selNow = isElementOrRowSelected(liveItem.element)
        let alreadySel = selNow.btnSelected || selNow.btnValueSelected || selNow.parentRowSelected
        var act = WindowActionables(confirmationCard: nil, backupContinueButton: nil, backupButtonLabel: nil)
        if !alreadySel {
            _ = axPress(liveItem.element)
            didSwitch = true
            let okSel = waitUntil(timeoutSec: kConvSwitchTimeoutSec, intervalMs: 50) {
                guard let w = getMainWindow(axApp),
                      let ref = findSidebarConversationById(w, convId: it.id) else { return false }
                let st = isElementOrRowSelected(ref.element)
                return st.btnSelected || st.btnValueSelected || st.parentRowSelected
            }
            if !okSel { continue }
            // 轮询等待 SwiftUI 完成卡片渲染（最快 25ms 命中，最多 200ms）
            _ = waitUntil(timeoutSec: 0.20, intervalMs: 25) {
                guard let w = getMainWindow(axApp) else { return false }
                let found = discoverWindowActionables(w)
                if found.confirmationCard != nil || found.backupContinueButton != nil {
                    act = found
                    return true
                }
                return false
            }
        } else if let mwCard = getMainWindow(axApp) {
            act = discoverWindowActionables(mwCard)
        }
        if let backupBtn = act.backupContinueButton {
            if shouldSkip?(it.id, "backup_limit") == true {
                skipped += 1
            } else if let ev = dismissBackupLimitButton(
                backupBtn,
                label: act.backupButtonLabel ?? "继续",
                dryRun: dryRun,
                source: source,
                convId: it.id,
                stateDirOverride: stateDir
            ) {
                events.append(ev)
                onEvent?(ev)
            }
        }
        if let card = act.confirmationCard {
            if shouldSkip?(it.id, card.title) == true {
                skipped += 1
                continue
            }
            if let ev = approveDiscoveredCard(
                card,
                policy: policy,
                dryRun: dryRun,
                source: source,
                convId: it.id,
                modeOverride: modeOverride,
                stateDirOverride: stateDir
            ) {
                events.append(ev)
                onEvent?(ev)
            }
        }
    }

    // Step 4: 还原用户原本选中的会话与侧栏滚动位置（若用户中途切回前台操作则不再强切）
    if didSwitch && !userInterruptedForeground,
       !(respectForeground && isUserActivelyUsingGeminiForeground(idleThresholdSec: policy.respect_foreground_idle_sec)),
       let origId = origSelectedId,
       let mwRestore = getMainWindow(axApp),
       let origItem = findSidebarConversationById(mwRestore, convId: origId) {
        _ = axPress(origItem.element)
        _ = restoreSidebarScrollPosition(axApp, scrollBefore: scrollBefore, didScroll: true)
    }

    return (events, skipped)
}




func handleCmdApproval(cmd: String, args: [String]) {
    // MARK: - Subcommand: self-test-approval-eval

    if cmd == "self-test-approval-eval" {
        var title = ""
        var body = ""
        var linksCsv = ""
        var buttonsCsv = ""
        var policyPath: String? = nil
        var modeOverride: String? = nil
        var i = 1
        while i < args.count {
            if args[i] == "--title", i + 1 < args.count {
                title = args[i + 1]; i += 2
            } else if args[i] == "--body", i + 1 < args.count {
                body = args[i + 1]; i += 2
            } else if args[i] == "--links", i + 1 < args.count {
                linksCsv = args[i + 1]; i += 2
            } else if args[i] == "--buttons", i + 1 < args.count {
                buttonsCsv = args[i + 1]; i += 2
            } else if args[i] == "--policy", i + 1 < args.count {
                policyPath = args[i + 1]; i += 2
            } else if args[i] == "--mode", i + 1 < args.count {
                modeOverride = args[i + 1]; i += 2
            } else {
                i += 1
            }
        }
        let policy = loadApprovalPolicy(path: policyPath)
        let linkIds = linksCsv.split(separator: ",").map { String($0).trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
        let rawButtons = buttonsCsv.split(separator: ",").map { String($0).trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
        var allowCandidates: [ApprovalButtonCandidate] = []
        for lbl in rawButtons {
            if let tier = classifyApprovalButton(id: "tab_stop_\(lbl)", title: lbl, desc: lbl) {
                allowCandidates.append(ApprovalButtonCandidate(element: nil, id: "tab_stop_\(lbl)", label: lbl, tier: tier))
            }
        }
        let eval = evaluateApprovalCard(
            title: title,
            body: body,
            linkIds: linkIds,
            allButtonLabels: rawButtons,
            allowCandidates: allowCandidates,
            policy: policy,
            modeOverride: modeOverride
        )
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: eval.decision,
            tool_allowed: eval.decision == "approved" ? eval.subject : nil,
            approval_decision: eval.decision,
            approval_card_kind: eval.cardKind,
            approval_card_title: title,
            approval_button: eval.chosenButtonLabel,
            approval_reason: eval.reason,
            approval_payload_preview: body.isEmpty ? nil : String(body.prefix(300))
        ))
    }

    // MARK: - Subcommand: approve-visible

    if cmd == "approve-visible" {
        var dryRun = false
        var policyPath: String? = nil
        var modeOverride: String? = nil
        var stateDirOverride: String? = nil
        var i = 1
        while i < args.count {
            if args[i] == "--dry-run" {
                dryRun = true; i += 1
            } else if args[i] == "--policy", i + 1 < args.count {
                policyPath = args[i + 1]; i += 2
            } else if args[i] == "--mode", i + 1 < args.count {
                modeOverride = args[i + 1]; i += 2
            } else if args[i] == "--state-dir", i + 1 < args.count {
                stateDirOverride = args[i + 1]; i += 2
            } else {
                i += 1
            }
        }
        if !checkAccessibilityTrustedForGemini() {
            emitAndExit(JSONResult(ok: false, code: 10, error: "缺少辅助功能权限", trusted: false))
        }
        let entrySnap = readScreenLockSleepSnapshot()
        if entrySnap.isPasswordRequiredFailSafe {
            let failure = snapshotFailureContext(entrySnap)
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "屏幕处于锁屏保护状态，跳过 approve-visible",
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                approval_decision: "none"
            ))
        }
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(ok: true, code: 0, message: "Gemini.app 未运行", gemini_running: false, approval_decision: "none"))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        let policy = loadApprovalPolicy(path: policyPath)
        let stateDir = resolveStateDirPath(stateDirOverride)

        let runBody: () -> ApprovalEventResult? = {
            guard let mw = getMainWindow(axApp) else { return nil }
            let curCid = findCurrentlySelectedConversationId(mw)
            return approveConfirmationInWindow(
                mw,
                policy: policy,
                dryRun: dryRun,
                source: "approve-visible",
                convId: curCid,
                modeOverride: modeOverride,
                stateDirOverride: stateDir
            )
        }
        let lockedResult: ApprovalEventResult?? = dryRun ? Optional(runBody()) : withBoundedDispatchLock(stateDir: stateDir, waitSec: 2.0, runBody)
        if lockedResult == nil {
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "dispatch.lock 正忙，跳过本次 approve-visible",
                gemini_running: true,
                dry_run: dryRun,
                approval_decision: "none",
                approvals: [],
                approved_count: 0,
                blocked_count: 0,
                skipped_count: 1
            ))
        }
        if let ev = lockedResult! {
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "approve-visible: \(ev.decision)",
                gemini_running: true,
                conv_id: ev.conv_id,
                tool_allowed: ev.decision == "approved" ? (ev.subject ?? ev.card_title) : nil,
                dry_run: dryRun,
                approval_decision: ev.decision,
                approval_card_kind: ev.card_kind,
                approval_card_title: ev.card_title,
                approval_button: ev.button_clicked,
                approval_reason: ev.reason,
                approval_payload_preview: ev.payload_preview,
                approvals: [ev],
                approved_count: ev.decision == "approved" ? 1 : 0,
                blocked_count: ev.decision == "blocked" ? 1 : 0,
                skipped_count: 0
            ))
        }
        let mwFinal = getMainWindow(axApp)
        let curCid = mwFinal.flatMap { findCurrentlySelectedConversationId($0) }
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "当前窗口无待确认卡片",
            gemini_running: true,
            conv_id: curCid,
            dry_run: dryRun,
            approval_decision: "none",
            approvals: [],
            approved_count: 0,
            blocked_count: 0,
            skipped_count: 0
        ))
    }

    // MARK: - Subcommand: approve-all

    if cmd == "approve-all" {
        var scope = "all"
        var convIdsCsv = ""
        var dryRun = false
        var respectForeground = false
        var policyPath: String? = nil
        var stateDirOverride: String? = nil
        var i = 1
        while i < args.count {
            if args[i] == "--scope", i + 1 < args.count {
                scope = args[i + 1]; i += 2
            } else if args[i] == "--conv-ids", i + 1 < args.count {
                convIdsCsv = args[i + 1]; i += 2
            } else if args[i] == "--dry-run" {
                dryRun = true; i += 1
            } else if args[i] == "--respect-foreground" {
                respectForeground = true; i += 1
            } else if args[i] == "--policy", i + 1 < args.count {
                policyPath = args[i + 1]; i += 2
            } else if args[i] == "--state-dir", i + 1 < args.count {
                stateDirOverride = args[i + 1]; i += 2
            } else {
                i += 1
            }
        }
        if !checkAccessibilityTrustedForGemini() {
            emitAndExit(JSONResult(ok: false, code: 10, error: "缺少辅助功能权限", trusted: false))
        }
        let entrySnap = readScreenLockSleepSnapshot()
        if entrySnap.isPasswordRequiredFailSafe {
            let failure = snapshotFailureContext(entrySnap)
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "屏幕处于锁屏保护状态，跳过 approve-all",
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                approvals: [],
                approved_count: 0,
                blocked_count: 0,
                skipped_count: 0
            ))
        }
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(ok: true, code: 0, message: "Gemini.app 未运行", gemini_running: false, approvals: [], approved_count: 0, blocked_count: 0, skipped_count: 0))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        let policy = loadApprovalPolicy(path: policyPath)
        let stateDir = resolveStateDirPath(stateDirOverride)
        let explicitSet: Set<String>? = convIdsCsv.isEmpty ? nil : Set(convIdsCsv.split(separator: ",").map { String($0).trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty })

        guard let res = withBoundedDispatchLock(stateDir: stateDir, waitSec: 3.0, {
            sweepAndApproveConversations(
                axApp: axApp,
                policy: policy,
                scope: scope,
                explicitConvIds: explicitSet,
                dryRun: dryRun,
                respectForeground: respectForeground,
                source: "approve-all",
                stateDir: stateDir
            )
        }) else {
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "dispatch.lock 正忙（3s 内未释放），跳过本次 approve-all",
                gemini_running: true,
                dry_run: dryRun,
                approvals: [],
                approved_count: 0,
                blocked_count: 0,
                skipped_count: 0
            ))
        }
        let approvedCnt = res.events.filter { $0.decision == "approved" || $0.decision == "dry_run" }.count
        let blockedCnt = res.events.filter { $0.decision == "blocked" || $0.decision == "ask_human" }.count
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "approve-all 完成（放行 \(approvedCnt)，拦截/人工 \(blockedCnt)，跳过 \(res.skippedCount)）",
            gemini_running: true,
            dry_run: dryRun,
            approvals: res.events,
            approved_count: approvedCnt,
            blocked_count: blockedCnt,
            skipped_count: res.skippedCount
        ))
    }

}
