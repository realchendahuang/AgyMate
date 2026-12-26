import Cocoa
import ApplicationServices
import Darwin
import Foundation
import IOKit.pwr_mgt

// MARK: - Exit codes
// 0: success
// 10: missing Accessibility permission
// 11: Gemini.app not installed or failed to launch / no main window
// 12: failed to switch to Task mode / start new task
// 13: failed to connect folder (or target outside connected roots / no idle mounted conversation)
// 14: failed to input prompt or submit
// 2: invalid CLI arguments

let kGeminiBundleID = "com.google.GeminiMacOS" // 依据: /Applications/Gemini.app/Contents/Info.plist CFBundleIdentifier; 实测: v1.153.4.1690 一致
let kGeminiAppPath = "/Applications/Gemini.app" // 依据: 本机安装路径; 实测: 存在且可执行
let kDefaultPlistRelPath = "Library/Preferences/com.google.GeminiMacOS.plist" // 依据: Gemini.app UserDefaults 域 com.google.GeminiMacOS; 实测: 按账号别名存 <user_alias>_connected_folders_bookmarks
let kDefaultAccountConfigRelPath = "Library/Application Support/com.google.GeminiMacOS/account_config" // 依据: Gemini.app argo.auth.AccountManagerConfig protobuf; 实测: field 4 为 active_user_alias（如 user1/user2/user3）
let kConnectedFoldersPlistKeySuffix = "_connected_folders_bookmarks" // 依据: 实测多账号 plist 确认按账号别名分键存储 (<user_alias>_connected_folders_bookmarks)
let kRecommendedRoots: [String] = { // 依据: 默认推荐父目录，可用 GEMINI_APP_RUN_PARENT_ROOTS 覆盖
    if let raw = ProcessInfo.processInfo.environment["GEMINI_APP_RUN_PARENT_ROOTS"], !raw.isEmpty {
        let parts = raw.split { $0 == ":" || $0 == "," }.map { String($0).trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
        if !parts.isEmpty { return parts }
    }
    return [
        NSHomeDirectory() + "/work",
        NSHomeDirectory() + "/Projects",
    ]
}() // 默认推荐父目录，可用 GEMINI_APP_RUN_PARENT_ROOTS 覆盖

let kDefaultMaxAXDepth = 25 // 依据: 继承原 ax_helper.swift 对 Gemini v1.153 AX 树深度预留; 实测: 目标控件均在 depth<=18 命中; 未验证: 大版本 UI 改版后是否需调大
let kDefaultPollIntervalMs: UInt32 = 80 // 依据: 兼顾 AX IPC 开销与响应速度; 实测: 正常负载下每轮查询 <30ms; 未验证: 15 槽并发高负载下是否需微调
let kMenuPollIntervalMs: UInt32 = 25 // 依据: 仅在显式 prepare-pool / --allow-folder-menu 建槽时轮询 AXMenu; 实测: 20-30ms 轮询可快速点选关闭; 未验证: 满载时最优间隔
let kFolderMenuPressTimeoutSec: Float = 4.0 // 依据: ConnectedFolderNSMenu 走同步 NSMenu.popUp 会阻塞 AXPress 返回,仅限显式建槽路径使用; 实测: 点选后 0.34-0.61s 返回; 未验证: 目录 >50 个时耗时
let kFolderMenuAppearTimeoutSec: Double = 2.5 // 依据: 显式建槽路径等待 AXMenu 出现上限; 实测: 0.16-0.33s 出现; 未验证: 极高负载首次弹窗上限
let kMenuCloseWaitSec: Double = 3.0 // 依据: 显式建槽路径点选或取消菜单后等待异步 AXPress 收尾; 实测: 0.16-0.27s 返回; 未验证: 异常卡死场景
let kMainWindowMinHeight: CGFloat = 200 // 依据: 过滤迷你对话/工具浮层窗口; 实测: 主窗口高度 882-893px; 未验证: 极小缩放窗口
let kAppLaunchTimeoutSec: Double = 15.0 // 依据: 冷启动 Gemini.app 预留; 实测: 已运行时 0s; 未验证: 冷机首次启动耗时
let kWindowAppearTimeoutSec: Double = 5.0 // 依据: 无主窗口时后台重建主窗口等待上限; 实测: 已有窗口 0s; 未验证: 关窗重建极限耗时
let kModeSwitchTimeoutSec: Double = 4.0 // 依据: 新建对话与切任务模式等待 AX 树刷新; 实测: 0.25-0.35s 完成; 未验证: 慢网/高负载上限
let kSendEnableTimeoutSec: Double = 3.0 // 依据: AXValue 写入后等待 send_button 启用; 实测: 0.2-0.3s 启用; 未验证: 超长提示词场景
let kSubmitVerifyHalfTimeoutSec: Double = 2.5 // 依据: 首次按发送后确认已提交,超时后台重试一次(总 5s); 实测: 0.5-0.8s 出现 stop_button 且输入框清空; 未验证: 网络抖动场景
let kBackupPromptPostDispatchWaitSec: Double = 1.5 // 依据: 派发后短窗检测立即弹出的备份上限提示卡片,同时不拖慢并发派发锁; 实测: 晚弹卡片由轮询阶段 dismiss-backup-prompt 兜底; 未验证: 不同体量目录首次弹窗延迟分布
let kSkipPostWaitSettleUs: UInt32 = 150_000 // 依据: 12-11 并发锁优化，--skip-post-wait 模式下点击发送后仅等待 150ms 让 SwiftUI 接收点击即放锁，其余等生成开始与晚弹备份卡片移到锁外轮询阶段处理
let kSkipPostWaitQuickVerifySec: Double = 0.3 // 依据: 12-11 并发锁优化，--skip-post-wait 模式下锁内快速确认窗口上限 0.3s，不阻塞后续高优状态查询与停对话
let kNewMenuConvIdWaitTimeoutSec: Double = 1.5 // 依据: Phase 3 提速，new_menu 发送后轮询侧边栏新 conv_id 上限从 3.0s 缩至 1.5s，缩短 dispatch.lock 持锁时长
let kNewMenuConvIdPollIntervalMs: UInt32 = 60 // 依据: Phase 3 提速，new_menu 侧边栏新 conv_id 轮询步长从 120ms 缩至 60ms，发送后立即检测首帧
let kFastNewMenuConvIdWaitTimeoutSec: Double = 0.8 // 依据: --fast-new-cid 模式下进一步压缩新 conv_id 捕获窗口，超时由上层兜底
let kFastNewMenuConvIdPollIntervalMs: UInt32 = 40 // 依据: --fast-new-cid 模式下高频短窗检测侧边栏新 conv_id
let kBackupPromptDismissWaitSec: Double = 2.0 // 依据: 后台 AXPress「继续」后等待备份上限卡片消失确认; 实测: AXPress 后 SwiftUI 卡片 0.2-0.5s 移除; 未验证: 高负载极限刷新耗时
let kMaxReuseScanCandidates = 25 // 依据: 侧边栏复用扫描候选上限,支持最高 20 路并发并留 5 条余量; 实测: 25 条以内扫描 <2.5s; 未验证: 超长历史列表场景
let kSidebarToggleTimeoutSec: Double = 1.5 // 依据: 侧边栏折叠时后台按 sidebar_toggle 等待会话列表出现; 实测: 0.2-0.4s 展开; 未验证: 高负载极限耗时
let kConvSwitchTimeoutSec: Double = 1.5 // 依据: 侧边栏 AXPress 切换会话后等待输入区与挂载标签就绪; 实测: 0.25-0.5s 渲染完成; 未验证: 长对话渲染上限
let kSidebarScrollParentMaxHops = 12 // 依据: 从 sidebar.conversation 按钮沿 AXParent 向上找侧栏 AXScrollArea 的最大层数; 未验证: 大版本嵌套加深时需调大
let kSidebarScrollStep: Double = 0.08 // 依据: 侧栏懒加载每屏约 20 条,按 0.08 步进约 13 步覆盖全表且相邻屏有重叠不漏项; 未验证: 超过 300 条会话时需调小步长
let kSidebarMaxScrollSteps = 25 // 依据: 侧栏滚动查找最大步数上限,防止异常滚动条死循环并控制单次查询耗时在 4s 内; 未验证: 超长历史列表场景
let kSidebarScrollSettleUs: UInt32 = 150_000 // 依据: 调整 AXVerticalScrollBar 后等待 SwiftUI 懒加载列表渲染新行的时间(150ms); 未验证: 高负载下是否需加长
let kSidebarScrollRestoreUs: UInt32 = 100_000 // 依据: 还原侧栏滚动位置后等待 AXValue 稳定再读回确认的时间(100ms); 未验证: 高负载下是否需加长
let kRenameMenuAppearTimeoutSec: Double = 2.0 // 依据: 侧栏会话打开菜单等待 AXMenu 出现上限，避免无菜单时拖慢派发
let kRenameFieldAppearTimeoutSec: Double = 4.5 // 依据: 点击重命名菜单项后等待标题输入框(AXTextField)出现上限，兼容刚派发消息渲染高峰
let kRenameConfirmWaitSec: Double = 1.5 // 依据: 提交新标题后等待输入框收起与侧栏标题刷新上限
let kRenameMenuScanDepth = 16 // 依据: 扫描主窗口与侧栏内 AXMenu 的深度上限，与 listSidebarConversations 一致
let kRenameMenuItemDepth = 8 // 依据: AXMenu 内部扫描 AXMenuItem 的深度上限，与 withBackgroundFolderMenu 一致
let kRenameParentMaxHops = 3 // 依据: 从 sidebar.conversation 按钮沿 AXParent 向上找行容器与更多按钮的最大层数
let kRenamePollIntervalMs: UInt32 = 40 // 依据: 侧栏重命名菜单与输入框轮询间隔 40ms，兼顾响应速度与 AX IPC 开销
let kDeleteMenuAppearTimeoutSec: Double = 2.0 // 依据: 侧栏会话 AXShowMenu 等待删除菜单出现上限
let kDeleteConfirmTimeoutSec: Double = 2.0 // 依据: 点击删除菜单项后等待确认弹窗或会话消失上限
let kDeleteDisappearTimeoutSec: Double = 2.5 // 依据: 确认删除后等待侧栏移除该会话的确认上限
let kAttachMenuAppearTimeoutSec: Double = 2.0 // 依据: 后台点击「附加 (⌘U)」后等待 AXMenu 出现上限
let kRateLimitMaxNoticeLength = 400 // 依据: 仅把短提示横幅/错误文案视为配额限流信号，避免把长代码或对话正文误判为限流

struct BatchConvStatus: Codable {
    var conv_found: Bool
    var in_progress: Bool
    var needs_attention: Bool
    var sidebar_desc: String
    var rate_limited: Bool?
}

struct NotebookInfo: Codable {
    var id: String
    var title: String
}

struct GemInfo: Codable {
    var id: String
    var title: String
    var description: String
}

struct LibraryItemInfo: Codable {
    var kind: String
    var title: String
    var help: String
    var index: Int
}

struct ScheduledItemInfo: Codable {
    var title: String
    var detail: String
    var status: String
}

struct ApprovalEventResult: Codable {
    var conv_id: String?
    var decision: String
    var card_kind: String?
    var card_title: String?
    var subject: String?
    var button_clicked: String?
    var reason: String?
    var payload_preview: String?
    var ax_snapshot: String?
}

struct JSONResult: Codable {
    var ok: Bool
    var code: Int
    var message: String?
    var error: String?
    var folder_mode: String?
    var mount_dir: String?
    var target_dir: String?
    var foreground_sec: Double?
    var prev_app: String?
    var window_title: String?
    var trusted: Bool?
    var gemini_running: Bool?
    var gemini_installed: Bool?
    var connected_folders: [String]?
    var active_user_alias: String?
    var recommended_roots: [String: Bool]?
    var backup_skipped: Bool?
    var conv_id: String?
    var dispatch_mode: String?
    var pool_all_busy: Bool?
    var invalid_convs: [String]?
    var desktop_restored: Bool?
    var gemini_prev_state: String?
    var restore_steps: [String]?
    var restore_sec: Double?
    var conv_found: Bool?
    var in_progress: Bool?
    var needs_attention: Bool?
    var sidebar_busy: Bool?
    var has_stop_button: Bool?
    var sidebar_desc: String?
    var continued: Bool?
    var sidebar_scrolled: Bool?
    var sidebar_scroll_before: Double?
    var sidebar_scroll_after: Double?
    var press_fallback_selected: Bool?
    var stopped: Bool?
    var tool_allowed: String?
    var renamed: Bool?
    var conv_title: String?
    var model_tier: String?
    var model_readable: Bool?
    var model_changed: Bool?
    var available_models: [String]?
    var composer_ready: Bool?
    var composer_has_draft: Bool?
    var composer_draft_len: Int?
    var composer_draft_text: String?
    var slot_idle_ready: Bool?
    var step_timings_ms: [String: Double]?
    var screen_locked: Bool?
    var display_asleep: Bool?
    var password_required: Bool?
    var keybag_lock_state: Int?
    var grace_remaining_sec: Int?
    var screen_saver_running: Bool?
    var window_unavailable_reason: String?
    var conversations: [String: BatchConvStatus]?
    var dry_run: Bool?
    var matched: [String]?
    var missing: [String]?
    var deleted: [String]?
    var skipped_busy: [String]?
    var failed: [String]?
    var notebooks: [NotebookInfo]?
    var notebooks_expanded: Bool?
    var attach_menu_items: [String]?
    var sidebar_features: [String]?
    var supported_modes: [String]?
    var attach_via_ui_supported: Bool?
    var attach_via_ui: Bool?
    var attachments: [String]?
    var requested_tool: String?
    var requested_mode: String?
    var tool_applied: Bool?
    var mode_applied: Bool?
    var rate_limited: Bool?
    var limit_hint: String?
    var approval_decision: String?
    var approval_card_kind: String?
    var approval_card_title: String?
    var approval_button: String?
    var approval_reason: String?
    var approval_payload_preview: String?
    var approvals: [ApprovalEventResult]?
    var approved_count: Int?
    var blocked_count: Int?
    var skipped_count: Int?
    var reply_text: String?
    var gems: [GemInfo]?
    var library_items: [LibraryItemInfo]?
    var scheduled_items: [ScheduledItemInfo]?
    var downloaded_files: [String]?
    var notebook_id: String?
    var gem_name: String?
}

private var gPendingDesktopRestore: (() -> (restored: Bool, steps: [String], elapsedSec: Double))? = nil
private var gDesktopRestoreExecuted = false

func registerAutoDesktopRestore(snapshot: DesktopSnapshot, app: NSRunningApplication, axApp: AXUIElement) {
    gDesktopRestoreExecuted = false
    gPendingDesktopRestore = {
        if gDesktopRestoreExecuted {
            return (true, [], 0.0)
        }
        gDesktopRestoreExecuted = true
        return restoreDesktopAfterFolderMenu(snapshot: snapshot, app: app, axApp: axApp)
    }
}

@discardableResult
func runPendingDesktopRestoreIfNeeded() -> (restored: Bool, steps: [String], elapsedSec: Double)? {
    guard let fn = gPendingDesktopRestore, !gDesktopRestoreExecuted else {
        return nil
    }
    return fn()
}

func emitAndExit(_ res: JSONResult) -> Never {
    _ = runPendingDesktopRestoreIfNeeded()
    releaseDisplaySleepAssertion()
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.withoutEscapingSlashes]
    if let data = try? encoder.encode(res), let s = String(data: data, encoding: .utf8) {
        print(s)
    } else {
        print("{\"ok\":\(res.ok),\"code\":\(res.code)}")
    }
    fflush(stdout)
    exit(Int32(res.code))
}

// MARK: - Path & Plist Connected Folder Helpers

func canonicalPath(_ raw: String) -> String {
    var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    if s == "~" {
        s = NSHomeDirectory()
    } else if s.hasPrefix("~/") {
        s = NSHomeDirectory() + String(s.dropFirst(1))
    }
    if let resolved = realpath(s, nil) {
        defer { free(resolved) }
        return String(cString: resolved)
    }
    let url = URL(fileURLWithPath: s).standardizedFileURL.resolvingSymlinksInPath()
    return url.path
}

func plistPath() -> String {
    if let custom = ProcessInfo.processInfo.environment["GEMINI_APP_RUN_PLIST"], !custom.isEmpty {
        return canonicalPath(custom)
    }
    return NSHomeDirectory() + "/" + kDefaultPlistRelPath
}

func isAllowedMountRoot(_ path: String) -> Bool {
    if path == "/" || path == "/Users" || path == "/Volumes" || path == "/tmp" || path == "/private/tmp" {
        return false
    }
    return path.hasPrefix("/")
}

func isPath(_ targetCanonical: String, under rootCanonical: String) -> Bool {
    guard isAllowedMountRoot(rootCanonical) else { return false }
    if targetCanonical == rootCanonical { return true }
    let prefix = rootCanonical.hasSuffix("/") ? rootCanonical : (rootCanonical + "/")
    return targetCanonical.hasPrefix(prefix)
}

func accountConfigPath() -> String? {
    if let custom = ProcessInfo.processInfo.environment["GEMINI_APP_RUN_ACCOUNT_CONFIG"] {
        let trimmed = custom.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : canonicalPath(trimmed)
    }
    if let customPlist = ProcessInfo.processInfo.environment["GEMINI_APP_RUN_PLIST"],
       !customPlist.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
        // 测试或自定义 plist 未显式指定 GEMINI_APP_RUN_ACCOUNT_CONFIG 时，不读取宿主机真实 account_config，避免跨环境串扰
        return nil
    }
    return NSHomeDirectory() + "/" + kDefaultAccountConfigRelPath
}

func readProtobufVarint(_ bytes: [UInt8], offset: inout Int) -> UInt64? {
    var result: UInt64 = 0
    var shift: UInt64 = 0
    while offset < bytes.count {
        let byte = bytes[offset]
        offset += 1
        if shift == 63 && byte > 1 {
            return nil
        }
        result |= UInt64(byte & 0x7F) << shift
        if (byte & 0x80) == 0 {
            return result
        }
        shift += 7
        if shift > 63 {
            return nil
        }
    }
    return nil
}

/// 解析 Gemini.app `account_config`（protobuf `argo.auth.AccountManagerConfig`）中的 field 4 (`active_user_alias`)。
func parseActiveUserAliasFromAccountConfigData(_ data: Data) -> String? {
    let bytes = [UInt8](data)
    var offset = 0
    var activeAlias: String? = nil

    while offset < bytes.count {
        guard let tag = readProtobufVarint(bytes, offset: &offset) else { return nil }
        let fieldNumber = tag >> 3
        let wireType = tag & 0x7
        guard fieldNumber > 0 else { return nil }

        switch wireType {
        case 0: // varint
            guard readProtobufVarint(bytes, offset: &offset) != nil else { return nil }
        case 1: // 64-bit
            guard bytes.count - offset >= 8 else { return nil }
            offset += 8
        case 2: // length-delimited
            guard let lenU64 = readProtobufVarint(bytes, offset: &offset),
                  lenU64 <= UInt64(bytes.count - offset) else { return nil }
            let len = Int(lenU64)
            let start = offset
            offset += len
            if fieldNumber == 4 {
                if len == 0 {
                    activeAlias = nil
                } else {
                    guard let raw = String(bytes: bytes[start..<offset], encoding: .utf8) else { return nil }
                    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
                    guard !trimmed.isEmpty,
                          trimmed == raw,
                          trimmed.unicodeScalars.allSatisfy({ $0.value >= 0x21 && $0.value <= 0x7E }) else {
                        return nil
                    }
                    activeAlias = trimmed
                }
            }
        case 5: // 32-bit
            guard bytes.count - offset >= 4 else { return nil }
            offset += 4
        default:
            return nil
        }
    }
    return activeAlias
}

func resolveActiveUserAlias() -> String? {
    if let raw = ProcessInfo.processInfo.environment["GEMINI_APP_RUN_USER_ALIAS"]?.trimmingCharacters(in: .whitespacesAndNewlines),
       !raw.isEmpty {
        return raw
    }
    if let cfgPath = accountConfigPath(),
       let data = try? Data(contentsOf: URL(fileURLWithPath: cfgPath)),
       let alias = parseActiveUserAliasFromAccountConfigData(data) {
        return alias
    }
    return nil
}

func connectedFolderBookmarkDicts(in dict: NSDictionary, activeUserAlias: String?) -> [[String: Data]] {
    if let alias = activeUserAlias, !alias.isEmpty {
        let key = alias + kConnectedFoldersPlistKeySuffix
        if let bms = dict[key] as? [String: Data] {
            return [bms]
        }
        return []
    }
    var out: [[String: Data]] = []
    let keys = (dict.allKeys as? [String] ?? []).sorted()
    for key in keys {
        let isBookmarkKey = (key.count > kConnectedFoldersPlistKeySuffix.count && key.hasSuffix(kConnectedFoldersPlistKeySuffix))
            || key == "connected_folders_bookmarks"
        guard isBookmarkKey, let bms = dict[key] as? [String: Data] else { continue }
        out.append(bms)
    }
    return out
}

func readAuthorizedConnectedFolders(activeUserAlias: String? = resolveActiveUserAlias()) -> [String] {
    let path = plistPath()
    guard let dict = NSDictionary(contentsOfFile: path) else { return [] }
    var paths: Set<String> = []

    for bms in connectedFolderBookmarkDicts(in: dict, activeUserAlias: activeUserAlias) {
        for (_, data) in bms {
            // 优先通过 resourceValues 读取书签路径，避免在 macOS 27.3 下每次调用
            // URL(resolvingBookmarkData:) 消费 Gemini.app 应用沙盒扩展向 stderr 打印 sandbox_extension_consume failed: 22。
            if let vals = URL.resourceValues(forKeys: [.pathKey], fromBookmarkData: data),
               let rawPath = vals.path, !rawPath.isEmpty {
                let p = canonicalPath(rawPath)
                if isAllowedMountRoot(p) && FileManager.default.fileExists(atPath: p) {
                    paths.insert(p)
                    continue
                }
            }
            var isStale = false
            if let url = try? URL(
                resolvingBookmarkData: data,
                options: [.withoutUI, .withoutMounting],
                relativeTo: nil,
                bookmarkDataIsStale: &isStale
            ), !isStale {
                let p = canonicalPath(url.path)
                if isAllowedMountRoot(p) {
                    paths.insert(p)
                }
            }
        }
    }
    if ProcessInfo.processInfo.environment["GEMINI_APP_RUN_PLIST"] != nil,
       let testArr = dict["test_connected_folders"] as? [String] {
        for raw in testArr {
            let p = canonicalPath(raw)
            if isAllowedMountRoot(p) {
                paths.insert(p)
            }
        }
    }
    return paths.sorted()
}

func findBestConnectedRoot(targetCanonical: String, roots: [String]) -> String? {
    var best: String? = nil
    for raw in roots {
        let r = canonicalPath(raw)
        guard isPath(targetCanonical, under: r) else { continue }
        if best == nil || r.count > best!.count {
            best = r
        }
    }
    return best
}

func recommendedRootsStatus(connected: [String]) -> [String: Bool] {
    var out: [String: Bool] = [:]
    for r in kRecommendedRoots {
        let canon = canonicalPath(r)
        out[canon] = connected.contains(canon)
    }
    return out
}

// MARK: - AX Helpers

func axAttr(_ el: AXUIElement, _ name: String) -> AnyObject? {
    var val: AnyObject?
    let err = AXUIElementCopyAttributeValue(el, name as CFString, &val)
    return err == .success ? val : nil
}

func axString(_ el: AXUIElement, _ name: String) -> String {
    return axAttr(el, name) as? String ?? ""
}

private let kSidebarNodeMultiAttrs: CFArray = [
    kAXRoleAttribute as CFString,
    kAXIdentifierAttribute as CFString,
    kAXDescriptionAttribute as CFString,
] as CFArray

func axSidebarNodeAttrs(_ el: AXUIElement) -> (role: String, id: String, desc: String) {
    var values: CFArray?
    let err = AXUIElementCopyMultipleAttributeValues(el, kSidebarNodeMultiAttrs, AXCopyMultipleAttributeOptions(rawValue: 0), &values)
    if err == .success, let arr = values as? [AnyObject], arr.count == 3 {
        let role = arr[0] as? String ?? ""
        let id = arr[1] as? String ?? ""
        let desc = arr[2] as? String ?? ""
        return (role, id, desc)
    }
    return (
        axString(el, kAXRoleAttribute),
        axString(el, "AXIdentifier"),
        axString(el, kAXDescriptionAttribute)
    )
}

func axBool(_ el: AXUIElement, _ name: String) -> Bool? {
    if let b = axAttr(el, name) as? Bool { return b }
    if let n = axAttr(el, name) as? NSNumber { return n.boolValue }
    return nil
}

func axActions(_ el: AXUIElement) -> [String] {
    var names: CFArray?
    if AXUIElementCopyActionNames(el, &names) == .success, let arr = names as? [String] {
        return arr
    }
    return []
}

func axChildren(_ el: AXUIElement) -> [AXUIElement] {
    return axAttr(el, kAXChildrenAttribute) as? [AXUIElement] ?? []
}

func axFrame(_ el: AXUIElement) -> CGRect? {
    var pt = CGPoint.zero
    var sz = CGSize.zero
    guard let pVal = axAttr(el, kAXPositionAttribute),
          let sVal = axAttr(el, kAXSizeAttribute) else { return nil }
    guard AXValueGetValue(pVal as! AXValue, .cgPoint, &pt),
          AXValueGetValue(sVal as! AXValue, .cgSize, &sz) else { return nil }
    return CGRect(origin: pt, size: sz)
}

func axFind(_ el: AXUIElement, maxDepth: Int = kDefaultMaxAXDepth, depth: Int = 0, pred: (AXUIElement) -> Bool) -> AXUIElement? {
    if pred(el) { return el }
    if depth >= maxDepth { return nil }
    for c in axChildren(el) {
        if let f = axFind(c, maxDepth: maxDepth, depth: depth + 1, pred: pred) {
            return f
        }
    }
    return nil
}

func axFindAll(_ el: AXUIElement, maxDepth: Int = kDefaultMaxAXDepth, depth: Int = 0, pred: (AXUIElement) -> Bool, out: inout [AXUIElement]) {
    if pred(el) { out.append(el) }
    if depth >= maxDepth { return }
    for c in axChildren(el) {
        axFindAll(c, maxDepth: maxDepth, depth: depth + 1, pred: pred, out: &out)
    }
}

@discardableResult
func axPress(_ el: AXUIElement) -> AXError {
    return AXUIElementPerformAction(el, kAXPressAction as CFString)
}

@discardableResult
func axCancel(_ el: AXUIElement) -> AXError {
    return AXUIElementPerformAction(el, kAXCancelAction as CFString)
}

func waitUntil(timeoutSec: Double, intervalMs: UInt32 = kDefaultPollIntervalMs, _ cond: () -> Bool) -> Bool {
    let deadline = Date().addingTimeInterval(timeoutSec)
    while Date() < deadline {
        if cond() { return true }
        usleep(intervalMs * 1000)
    }
    return cond()
}

// MARK: - Process Helper (Strictly Background, No Window Raising)

func runProcess(_ path: String, _ args: [String]) -> Int32 {
    let p = Process()
    p.executableURL = URL(fileURLWithPath: path)
    p.arguments = args
    p.standardOutput = FileHandle.nullDevice
    p.standardError = FileHandle.nullDevice
    do {
        try p.run()
        p.waitUntilExit()
        return p.terminationStatus
    } catch {
        return -1
    }
}

// MARK: - Gemini Window Helpers

func getGeminiApp() -> NSRunningApplication? {
    return NSRunningApplication.runningApplications(withBundleIdentifier: kGeminiBundleID).first
}

func ensureGeminiRunning() -> NSRunningApplication? {
    // 绝不恢复隐藏或激活窗口：实测隐藏/最小化状态下 AX 树和全部后台复用派发均可用。
    if let app = getGeminiApp() {
        return app
    }
    guard FileManager.default.fileExists(atPath: kGeminiAppPath) else { return nil }
    // -g 后台启动不激活，-j 隐藏启动不弹出窗口
    _ = runProcess("/usr/bin/open", ["-g", "-j", "-a", kGeminiAppPath])
    _ = waitUntil(timeoutSec: kAppLaunchTimeoutSec, intervalMs: 250) { getGeminiApp() != nil }
    usleep(800_000) // 依据: 冷启动后等待 AX 树初始化; 未验证: 极慢冷启是否需更久
    return getGeminiApp()
}

func getMainWindow(_ axApp: AXUIElement) -> AXUIElement? {
    let windows = axAttr(axApp, kAXWindowsAttribute) as? [AXUIElement] ?? []
    let candidates = windows.filter { w in
        let sub = axString(w, kAXSubroleAttribute)
        let id = axString(w, "AXIdentifier")
        if sub != "AXStandardWindow" || id == "open-panel" { return false }
        if let f = axFrame(w), f.height < kMainWindowMinHeight { return false }
        return true
    }
    if let main = candidates.first(where: { let t = axString($0, kAXTitleAttribute); return t == "Gemini" || t.hasPrefix("Gemini -") || t.hasPrefix("Gemini –") }) {
        return main
    }
    return candidates.first
}

func getOpenPanel(_ axApp: AXUIElement) -> AXUIElement? {
    let windows = axAttr(axApp, kAXWindowsAttribute) as? [AXUIElement] ?? []
    return windows.first { axString($0, "AXIdentifier") == "open-panel" }
}

let kGracePasswordSafetyMarginSec: Double = 5.0 // 依据: 宽限期安全裕量 5s，涵盖立即锁屏(⌘⌃Q)、“需要密码=立即”及宽限期临界到期
let kWakeCaffeinateDurationSec: Int = 8 // 依据: 覆盖 6s 唤醒轮询窗口且自动退出，不阻止后续系统自动熄屏
let kWakePollTimeoutSec: Double = 6.0 // 依据: 兼容双屏/外接显示器从息屏握手恢复并重新暴露 AX 窗口的过渡耗时
let kWakeFallbackStopSaverDelaySec: Double = 0.6 // 依据: 唤醒 0.6s 后仍处于免密锁盾态则兜底调用 SACScreenSaverStopNow
let kWakeStopSaverRetryIntervalSec: Double = 0.8 // 依据: 屏幕点亮后若免密屏保护盾尚未解除，按 0.8s 节流重试 SACScreenSaverStopNow，避免黑屏首帧失效后干等超时
let kWakeMaxStopSaverAttempts: Int = 3 // 依据: 单次安全唤醒最多尝试 3 次 SACScreenSaverStopNow，避免高频重复调用私有框架接口
let kWakePollIntervalMs: UInt32 = 150 // 依据: 唤醒过渡期每 150ms 采样一次，兼顾响应速度与系统查询开销
let kWakeTransientIndeterminateMaxSec: Double = 1.2 // 依据: 唤醒解盾过渡期允许瞬态 nil 最多防抖 1.2s，超时仍无法确认宽限状态则严格按 fail-safe 中止

struct ScreenLockSleepSnapshot {
    let screenLocked: Bool
    let displayAsleep: Bool
    let lockUIShowing: Bool?
    let keybagLockState: Int32?
    let screenLockedTime: Double?
    let screenSaverRunning: Bool
    let timestamp: Double

    /// 返回免密宽限期剩余秒数（仅在锁屏态且存在有效正时间戳时有值）。
    var graceRemainingSec: Int? {
        guard screenLocked, let lockedTime = screenLockedTime, lockedTime > 0 else { return nil }
        return max(0, Int(floor(lockedTime - timestamp)))
    }

    /// 明确的真密码锁屏信号（不含瞬态 nil 缺失）：命中任一项即确认需要密码解锁，须零延迟拦截或中止唤醒。
    var definitivePasswordLockDetail: String? {
        guard screenLocked else { return nil }
        if lockUIShowing == true {
            return "锁屏密码界面已显示"
        }
        if let state = keybagLockState, !(state == 0 || state == 2 || state == 3) {
            return "Keybag 处于需密码状态"
        }
        if let lockedTime = screenLockedTime {
            if lockedTime <= 0 {
                return "宽限时间无效"
            }
            if timestamp + kGracePasswordSafetyMarginSec >= lockedTime {
                return "宽限期已到期或为立即锁屏"
            }
        }
        return nil
    }

    /// 锁屏态下关键诊断信号缺失（解盾过渡期瞬态 nil 或私有框架查询失败）。
    var indeterminateDetail: String? {
        guard screenLocked else { return nil }
        if lockUIShowing == nil { return "无法读取锁屏界面状态" }
        if keybagLockState == nil { return "无法读取 Keybag 状态" }
        if screenLockedTime == nil { return "宽限时间缺失" }
        return nil
    }

    /// 严格 fail-safe 判定是否需要密码解锁：明确真锁屏或任何关键信号缺失一律返回 true，宁可不唤醒也不误亮屏。
    var isPasswordRequiredFailSafe: Bool {
        guard screenLocked else { return false }
        return definitivePasswordLockDetail != nil || indeterminateDetail != nil
    }
}

enum MainWindowUnavailableReason: String {
    case passwordLocked = "password_locked"
    case wakeAbortedPasswordLocked = "wake_aborted_password_locked"
    case wakeAbortedIndeterminate = "wake_aborted_indeterminate"
    case wakeTimeoutScreenLocked = "wake_timeout_screen_locked"
    case wakeTimeoutDisplayAsleep = "wake_timeout_display_asleep"
    case wakeTimeoutNoWindow = "wake_timeout_no_window"
    case noMainWindow = "no_main_window"
}

struct MainWindowFailureContext {
    let reason: MainWindowUnavailableReason
    let snapshot: ScreenLockSleepSnapshot
    let detail: String?
}

enum WakeLoopOutcome<Window> {
    case window(Window)
    case failed(MainWindowFailureContext)
}

func isScreenLocked() -> Bool {
    guard let dict = CGSessionCopyCurrentDictionary() as? [String: Any] else { return false }
    if let locked = dict["CGSSessionScreenIsLocked"] as? Bool { return locked }
    if let num = dict["CGSSessionScreenIsLocked"] as? NSNumber { return num.boolValue }
    return false
}

func isDisplayAsleep() -> Bool {
    return CGDisplayIsAsleep(CGMainDisplayID()) != 0
}

private typealias MKBGetDeviceLockStateFn = @convention(c) (CFDictionary?) -> Int32
private typealias NotifyRegisterCheckFn = @convention(c) (UnsafePointer<CChar>, UnsafeMutablePointer<Int32>) -> UInt32
private typealias NotifyGetStateFn = @convention(c) (Int32, UnsafeMutablePointer<UInt64>) -> UInt32
private typealias NotifyCancelFn = @convention(c) (Int32) -> UInt32
private typealias SACScreenSaverIsRunningFn = @convention(c) () -> Int32
private typealias SACScreenSaverStopNowFn = @convention(c) () -> Void

private enum LockStateBridge {
    static let mkbGetDeviceLockState: MKBGetDeviceLockStateFn? = {
        guard let handle = dlopen("/System/Library/PrivateFrameworks/MobileKeyBag.framework/MobileKeyBag", RTLD_LAZY),
              let sym = dlsym(handle, "MKBGetDeviceLockState") else {
            return nil
        }
        return unsafeBitCast(sym, to: MKBGetDeviceLockStateFn.self)
    }()

    static let loginFrameworkHandle: UnsafeMutableRawPointer? = {
        dlopen("/System/Library/PrivateFrameworks/login.framework/login", RTLD_LAZY)
    }()

    static let sacScreenSaverIsRunning: SACScreenSaverIsRunningFn? = {
        guard let handle = loginFrameworkHandle,
              let sym = dlsym(handle, "SACScreenSaverIsRunning") else {
            return nil
        }
        return unsafeBitCast(sym, to: SACScreenSaverIsRunningFn.self)
    }()

    static let sacScreenSaverStopNow: SACScreenSaverStopNowFn? = {
        guard let handle = loginFrameworkHandle,
              let sym = dlsym(handle, "SACScreenSaverStopNow") else {
            return nil
        }
        return unsafeBitCast(sym, to: SACScreenSaverStopNowFn.self)
    }()

    // Darwin 的 RTLD_DEFAULT 在 C 头中定义为 (void *)-2，Swift 下通过 UnsafeMutableRawPointer 构造避免模块宏差异。
    static let rtldDefault = UnsafeMutableRawPointer(bitPattern: -2)
    static let notifyRegisterCheck: NotifyRegisterCheckFn? = {
        guard let sym = dlsym(rtldDefault, "notify_register_check") else { return nil }
        return unsafeBitCast(sym, to: NotifyRegisterCheckFn.self)
    }()
    static let notifyGetState: NotifyGetStateFn? = {
        guard let sym = dlsym(rtldDefault, "notify_get_state") else { return nil }
        return unsafeBitCast(sym, to: NotifyGetStateFn.self)
    }()
    static let notifyCancel: NotifyCancelFn? = {
        guard let sym = dlsym(rtldDefault, "notify_cancel") else { return nil }
        return unsafeBitCast(sym, to: NotifyCancelFn.self)
    }()
}

/// 读取 CGSSessionScreenLockedTime（Unix 秒时间戳，兼容 Double/Int/NSNumber）；缺失返回 nil。
func getScreenLockedTime() -> Double? {
    guard let dict = CGSessionCopyCurrentDictionary() as? [String: Any],
          let raw = dict["CGSSessionScreenLockedTime"] else {
        return nil
    }
    if let d = raw as? Double { return d }
    if let i = raw as? Int { return Double(i) }
    if let num = raw as? NSNumber { return num.doubleValue }
    return nil
}

/// 返回免密宽限期剩余秒数（仅在锁屏态且存在时间戳时有值）。
func getGraceRemainingSec() -> Int? {
    return readScreenLockSleepSnapshot().graceRemainingSec
}

/// 查询屏保是否正在运行（login.framework 符号缺失时返回 false）。
func isScreenSaverRunning() -> Bool {
    guard let fn = LockStateBridge.sacScreenSaverIsRunning else { return false }
    return fn() != 0
}

/// 查询 macOS Keybag 锁状态：0=Unlocked，1=Locked（需密码），2=Locking（免密宽限期），3=Disabled（免密）；符号缺失返回 nil。
func getKeybagLockState() -> Int32? {
    guard let fn = LockStateBridge.mkbGetDeviceLockState else { return nil }
    return fn(nil)
}

/// 查询系统是否正在显示锁屏密码界面（Darwin notify 状态非 0 视为正在显示；符号缺失或查询失败返回 nil，调用方按 fail-safe 处理）。
func isScreenLockUIShowing() -> Bool? {
    guard let registerCheck = LockStateBridge.notifyRegisterCheck,
          let getState = LockStateBridge.notifyGetState,
          let cancel = LockStateBridge.notifyCancel else {
        return nil
    }
    var token: Int32 = 0
    let regStatus = "com.apple.sessionagent.screenLockUIIsShowing".withCString { cName in
        registerCheck(cName, &token)
    }
    guard regStatus == 0 else { return nil }
    defer { _ = cancel(token) }
    var state: UInt64 = 0
    guard getState(token, &state) == 0 else { return nil }
    return state != 0
}

/// 原子读取一次锁屏/休眠快照：单次调用 CGSessionCopyCurrentDictionary，避免 CGSSessionScreenIsLocked 与 CGSSessionScreenLockedTime 跨调用撕裂。
func readScreenLockSleepSnapshot(now: Double = Date().timeIntervalSince1970) -> ScreenLockSleepSnapshot {
    let dict = CGSessionCopyCurrentDictionary() as? [String: Any]
    let locked: Bool = {
        guard let dict = dict else { return false }
        if let b = dict["CGSSessionScreenIsLocked"] as? Bool { return b }
        if let n = dict["CGSSessionScreenIsLocked"] as? NSNumber { return n.boolValue }
        return false
    }()
    let lockedTime: Double? = {
        guard let dict = dict, let raw = dict["CGSSessionScreenLockedTime"] else { return nil }
        if let d = raw as? Double { return d }
        if let i = raw as? Int { return Double(i) }
        if let n = raw as? NSNumber { return n.doubleValue }
        return nil
    }()
    return ScreenLockSleepSnapshot(
        screenLocked: locked,
        displayAsleep: isDisplayAsleep(),
        lockUIShowing: isScreenLockUIShowing(),
        keybagLockState: getKeybagLockState(),
        screenLockedTime: lockedTime,
        screenSaverRunning: isScreenSaverRunning(),
        timestamp: now
    )
}

/// 严格 fail-safe 判定是否需要密码解锁：未知/缺失/负值/宽限期已到期或余量 <=5s 一律按需要密码处理，宁可不唤醒也不误亮屏。
func isPasswordRequired() -> Bool {
    return readScreenLockSleepSnapshot().isPasswordRequiredFailSafe
}

/// 仅在已二次确认非真密码锁屏态后调用 SACScreenSaverStopNow 解除免密屏保护盾。
func stopScreenSaverIfSafe() {
    let snap = readScreenLockSleepSnapshot()
    guard !snap.isPasswordRequiredFailSafe, let fn = LockStateBridge.sacScreenSaverStopNow else { return }
    fn()
}

private let kDisplaySleepAssertionName = "com.geminidock.ax-helper.prevent-idle-display-sleep"
private let displaySleepAssertionLock = NSLock()
private var displaySleepAssertionID: IOPMAssertionID = 0
private var hasDisplaySleepAssertion = false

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
private func spawnCaffeinateWake(seconds: Int = kWakeCaffeinateDurationSec) {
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

// MARK: - Full-Harvest Pure Helpers & Lightweight Chat / Gem / Library / Scheduled / Media AX Support

let kValidDispatchModes: Set<String> = Set(["", "task", "chat", "research", "image", "video", "music"])
let kLightweightToolModes: Set<String> = Set(["research", "image", "video", "music"])
let kSupportedModesList: [String] = ["task", "chat", "research", "image", "video", "music"]
let kSupportedMediaExtensions: Set<String> = Set([
    "png", "jpg", "jpeg", "webp", "gif",
    "mp4", "mov", "webm",
    "mp3", "wav", "m4a",
])

func isLightweightChatDispatch(requestedMode: String, targetDir: String, notebook: String, gem: String) -> Bool {
    let mode = requestedMode.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    if mode == "task" { return false }
    if mode == "chat" { return true }
    let hasNotebook = !notebook.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    let hasGem = !gem.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    if hasNotebook || hasGem { return true }
    let dirEmpty = targetDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    if dirEmpty && kLightweightToolModes.contains(mode) { return true }
    return false
}

func validateDispatchFlags(
    requestedMode: String,
    targetDir: String,
    prompt: String,
    notebook: String,
    gem: String,
    attachments: [String]
) -> (ok: Bool, error: String?, isLightweightChat: Bool) {
    if prompt.isEmpty {
        return (false, "dispatch 需要 --prompt 参数", false)
    }
    let mode = requestedMode.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    if !kValidDispatchModes.contains(mode) {
        return (false, "dispatch 不支持的 --mode 参数：\(mode)（支持 task|chat|research|image|video|music）", false)
    }
    let hasNotebook = !notebook.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    let hasGem = !gem.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    if hasNotebook && hasGem {
        return (false, "dispatch 不支持同时传入 --notebook 与 --gem", false)
    }
    if mode == "task" && (hasNotebook || hasGem) {
        return (false, "dispatch 不支持将 --mode task 与 --notebook/--gem 同时使用", false)
    }
    for att in attachments {
        if !FileManager.default.fileExists(atPath: att) {
            return (false, "dispatch 附件文件不存在：\(att)", false)
        }
    }
    let lightweight = isLightweightChatDispatch(
        requestedMode: mode,
        targetDir: targetDir,
        notebook: notebook,
        gem: gem
    )
    if !lightweight && targetDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
        return (false, "dispatch 需要 --dir 与 --prompt 参数", false)
    }
    return (true, nil, lightweight)
}

func isSupportedMediaFilename(_ filename: String) -> Bool {
    let trimmed = filename.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty, !trimmed.hasPrefix(".") else { return false }
    let lower = trimmed.lowercased()
    if lower.hasSuffix(".crdownload") || lower.hasSuffix(".download") || lower.hasSuffix(".part") {
        return false
    }
    let ext = URL(fileURLWithPath: trimmed).pathExtension.lowercased()
    return !ext.isEmpty && kSupportedMediaExtensions.contains(ext)
}

func parseLibraryKind(_ raw: String) -> String? {
    let norm = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    if norm.isEmpty { return "all" }
    switch norm {
    case "all", "doc", "image", "video":
        return norm
    default:
        return nil
    }
}

func classifyLibraryItemKind(role: String, id: String, desc: String, title: String, help: String) -> String? {
    let idL = id.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let descT = desc.trimmingCharacters(in: .whitespacesAndNewlines)
    let descL = descT.lowercased()
    let titleL = title.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let helpT = help.trimmingCharacters(in: .whitespacesAndNewlines)
    let helpL = helpT.lowercased()

    if descT == "图片" || descL == "image" || descL == "images" || helpT.contains("图片") || helpL.contains("image") {
        return "image"
    }
    if descT == "视频" || descL == "video" || descL == "videos" || helpT.contains("视频") || helpL.contains("video") {
        return "video"
    }
    if descL.contains("canvas") || idL.contains("canvas") || helpL.contains("canvas") ||
       titleL.contains("canvas") || descT.contains("文档") || helpT.contains("文档") ||
       descL.contains("document") || helpL.contains("document") {
        return "doc"
    }
    if role == "AXImage" {
        return "image"
    }
    return nil
}

func filterLibraryItems(_ items: [LibraryItemInfo], kind: String) -> [LibraryItemInfo] {
    let norm = parseLibraryKind(kind) ?? "all"
    let matched = (norm == "all") ? items : items.filter { $0.kind == norm }
    return matched.enumerated().map { idx, item in
        LibraryItemInfo(kind: item.kind, title: item.title, help: item.help, index: idx)
    }
}

func parseUrlAndTitle(_ raw: String) -> (url: String?, title: String) {
    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else { return (nil, "") }
    let pattern = #"https?://[^\s\)\]>\"']+"#
    var foundUrl: String? = nil
    var titlePart = trimmed
    if let re = try? NSRegularExpression(pattern: pattern, options: [.caseInsensitive]),
       let match = re.firstMatch(in: trimmed, range: NSRange(trimmed.startIndex..., in: trimmed)),
       let range = Range(match.range, in: trimmed) {
        foundUrl = String(trimmed[range])
        let before = String(trimmed[..<range.lowerBound]).trimmingCharacters(in: CharacterSet(charactersIn: " \t\n-–—:|[]()"))
        let after = String(trimmed[range.upperBound...]).trimmingCharacters(in: CharacterSet(charactersIn: " \t\n-–—:|[]()"))
        titlePart = !before.isEmpty ? before : after
    }
    if titlePart.hasPrefix("notebooks/") {
        let stripped = String(titlePart.dropFirst("notebooks/".count)).trimmingCharacters(in: .whitespacesAndNewlines)
        if !stripped.isEmpty { titlePart = stripped }
    }
    return (foundUrl, titlePart)
}

func extractLatestReplyText(from blocks: [String]) -> String {
    let chromeExact = Set([
        "问问 gemini", "分配任务", "接下来做什么", "选择模型", "附加", "发送", "停止",
        "复制", "好", "不好", "分享", "更多", "朗读", "导出", "重新生成",
        "ask gemini", "assign a task", "what's next", "select model", "attach", "send", "stop",
        "copy", "good response", "bad response", "share", "more", "listen", "export", "regenerate",
    ])
    let chromeSubstrings = [
        "gemini 可能会犯错",
        "gemini can make mistakes",
        "选择模型",
        "select model",
    ]
    var cleaned: [String] = []
    var seen = Set<String>()
    for raw in blocks {
        let t = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if t.isEmpty { continue }
        let tl = t.lowercased()
        if chromeExact.contains(tl) { continue }
        if t.count <= 80 && chromeSubstrings.contains(where: { tl.contains($0) }) { continue }
        if !seen.contains(t) {
            seen.insert(t)
            cleaned.append(t)
        }
    }
    return cleaned.joined(separator: "\n")
}

func startNewChat(_ axApp: AXUIElement, _ mw: AXUIElement) -> Bool {
    var triggered = false
    if let mb = axAttr(axApp, kAXMenuBarAttribute) {
        let titles = Set(["发起新对话", "New Chat", "New chat"])
        if let item = axFind(mb as! AXUIElement, maxDepth: 4, pred: { titles.contains(axString($0, kAXTitleAttribute)) }) {
            if axPress(item) == .success { triggered = true }
        }
    }
    if !triggered {
        if let btn = axFind(mw, maxDepth: 12, pred: { el in
            guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
            let d = axString(el, kAXDescriptionAttribute)
            return d == "发起新对话" || d == "New chat" || d == "New Chat"
        }) {
            if axPress(btn) == .success { triggered = true }
        }
    }
    if !triggered { return false }

    let composerReady = waitUntil(timeoutSec: kWindowAppearTimeoutSec, intervalMs: 80) {
        guard let curWin = getMainWindow(axApp) else { return false }
        return findComposerTextArea(curWin) != nil
    }
    if !composerReady { return false }

    // 若前一个会话停留在粘性 Task 模式，主动退出 Task 模式回到干净 Chat 视图（绝不主动切入 Task 模式）
    if let curWin = getMainWindow(axApp), isInTaskMode(curWin) {
        if let mb = axAttr(axApp, kAXMenuBarAttribute),
           let swChat = axFind(mb as! AXUIElement, maxDepth: 4, pred: {
               let t = axString($0, kAXTitleAttribute)
               return t == "切换到对话" || t.lowercased().contains("switch to chat")
           }) {
            _ = axPress(swChat)
        } else if let modeBtn = axFind(curWin, maxDepth: 15, pred: { el in
            guard axString(el, "AXIdentifier") == "chat-input-mode-assign" else { return false }
            let h = axString(el, kAXHelpAttribute)
            let d = axString(el, kAXDescriptionAttribute)
            return h.contains("切换到对话") || h.lowercased().contains("switch to chat") ||
                   d.contains("切换到对话") || d.lowercased().contains("switch to chat")
        }) {
            _ = axPress(modeBtn)
        }
        _ = waitUntil(timeoutSec: kModeSwitchTimeoutSec, intervalMs: 80) {
            guard let w = getMainWindow(axApp) else { return false }
            return !isInTaskMode(w) && findComposerTextArea(w) != nil
        }
    }

    guard let finalWin = getMainWindow(axApp) else { return false }
    return findComposerTextArea(finalWin) != nil
}

func findSidebarButtonByLabels(_ mw: AXUIElement, labels: [String]) -> AXUIElement? {
    let root = findSidebarContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 16 : 12
    let lowerSet = Set(labels.map { $0.lowercased() })
    return axFind(root, maxDepth: depthLimit, pred: { el in
        guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
        let id = axString(el, "AXIdentifier")
        if id.hasPrefix("sidebar.conversation.") || id.hasPrefix("notebooks/") { return false }
        let desc = axString(el, kAXDescriptionAttribute).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let title = axString(el, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return lowerSet.contains(desc) || lowerSet.contains(title)
    })
}

func openSidebarNotebook(_ axApp: AXUIElement, query: String) -> (ok: Bool, notebookId: String?, error: String?) {
    let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !q.isEmpty else { return (false, nil, "笔记本名称或 ID 不能为空") }
    let ql = q.lowercased()
    _ = ensureSidebarVisible(axApp)
    guard let mw0 = getMainWindow(axApp) else { return (false, nil, "未找到 Gemini 主窗口") }

    func findNotebookBtn(_ w: AXUIElement) -> (id: String, el: AXUIElement)? {
        let root = findSidebarContainer(w) ?? w
        let depthLimit = (root === w) ? 16 : 12
        var exact: (id: String, el: AXUIElement)? = nil
        var partial: (id: String, el: AXUIElement)? = nil
        func walk(_ el: AXUIElement, depth: Int) {
            if exact != nil { return }
            let attrs = axSidebarNodeAttrs(el)
            if attrs.role == "AXMenu" || attrs.role == "AXScrollBar" { return }
            if attrs.role == "AXButton" {
                if attrs.id.hasPrefix("notebooks/") {
                    let idL = attrs.id.lowercased()
                    let suffixL = String(attrs.id.dropFirst("notebooks/".count)).lowercased()
                    let titleL = attrs.desc.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                    if idL == ql || suffixL == ql || titleL == ql {
                        exact = (attrs.id, el)
                        return
                    }
                    if partial == nil && (idL.contains(ql) || titleL.contains(ql)) {
                        partial = (attrs.id, el)
                    }
                }
                return
            }
            if depth >= depthLimit { return }
            for c in axChildren(el) {
                walk(c, depth: depth + 1)
                if exact != nil { return }
            }
        }
        walk(root, depth: 0)
        return exact ?? partial
    }

    var hit = findNotebookBtn(mw0)
    if hit == nil {
        let nbMeta = listSidebarNotebooks(mw0)
        if nbMeta.expanded == false,
           let toggleBtn = findSidebarButtonByLabels(mw0, labels: ["笔记本", "notebooks"]) {
            _ = axPress(toggleBtn)
            usleep(250_000)
            if let mw1 = getMainWindow(axApp) {
                hit = findNotebookBtn(mw1)
            }
        }
    }

    guard let found = hit else {
        return (false, nil, "未在侧边栏找到匹配的笔记本：\(q)")
    }
    _ = axPress(found.el)
    usleep(300_000)

    let ready = waitUntil(timeoutSec: kModeSwitchTimeoutSec, intervalMs: 80) {
        guard let w = getMainWindow(axApp) else { return false }
        return findComposerTextArea(w) != nil
    }
    if !ready, let w = getMainWindow(axApp) {
        let content = findContentContainer(w) ?? w
        if let newBtn = axFind(content, maxDepth: 14, pred: { el in
            guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
            let d = axString(el, kAXDescriptionAttribute).lowercased()
            let t = axString(el, kAXTitleAttribute).lowercased()
            return d.contains("新对话") || t.contains("新对话") || d.contains("new chat") || t.contains("new chat")
        }) {
            _ = axPress(newBtn)
            _ = waitUntil(timeoutSec: kModeSwitchTimeoutSec, intervalMs: 80) {
                guard let w2 = getMainWindow(axApp) else { return false }
                return findComposerTextArea(w2) != nil
            }
        }
    }
    guard let wFinal = getMainWindow(axApp), findComposerTextArea(wFinal) != nil else {
        return (false, found.id, "进入笔记本「\(q)」后未找到对话输入框")
    }
    return (true, found.id, nil)
}

func scanGemsInContent(_ mw: AXUIElement) -> [(info: GemInfo, element: AXUIElement)] {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 18 : 14
    let ignoreLabels = Set([
        "新建 gem", "新 gem", "新建智能体", "创建 gem", "new gem", "create gem",
        "返回", "back", "搜索", "search", "关闭", "close", "取消", "cancel",
        "编辑", "edit", "删除", "delete", "更多", "more", "附加", "attach",
        "发送", "send", "停止", "stop", "侧边栏", "sidebar",
    ])
    var results: [(info: GemInfo, element: AXUIElement)] = []
    var seenKeys = Set<String>()

    func walk(_ el: AXUIElement, depth: Int) {
        let role = axString(el, kAXRoleAttribute)
        if role == "AXOutline" || role == "AXMenu" || role == "AXScrollBar" || role == "AXTextArea" { return }
        if role == "AXButton" {
            let id = axString(el, "AXIdentifier").trimmingCharacters(in: .whitespacesAndNewlines)
            let titleRaw = axString(el, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
            let descRaw = axString(el, kAXDescriptionAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
            let helpRaw = axString(el, kAXHelpAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
            if id == "sidebar_toggle" || id == "send_button" || id == "stop_button" || id == "tab_stop_model_selector" || id == "chat-input-mode-assign" {
                return
            }
            let primary = !titleRaw.isEmpty ? titleRaw : descRaw
            let primaryL = primary.lowercased()
            if primary.isEmpty || ignoreLabels.contains(primaryL) || primaryL.contains("选择模型") || primaryL.contains("select model") {
                return
            }
            let descriptionText = (!descRaw.isEmpty && descRaw != primary) ? descRaw : helpRaw
            let gemId = !id.isEmpty ? id : primary
            let dedupKey = (gemId + "|" + primary).lowercased()
            if !seenKeys.contains(dedupKey) {
                seenKeys.insert(dedupKey)
                results.append((
                    info: GemInfo(id: gemId, title: primary, description: descriptionText),
                    element: el
                ))
            }
            return
        }
        if depth >= depthLimit { return }
        for c in axChildren(el) {
            walk(c, depth: depth + 1)
        }
    }
    walk(root, depth: 0)
    // Enrich description from child static texts if empty
    if !results.isEmpty {
        for idx in 0..<results.count where results[idx].info.description.isEmpty {
            var statics: [AXUIElement] = []
            axFindAll(results[idx].element, maxDepth: 4, pred: { axString($0, kAXRoleAttribute) == "AXStaticText" }, out: &statics)
            let parts = statics.map { axString($0, kAXValueAttribute).trimmingCharacters(in: .whitespacesAndNewlines) }
                .filter { !$0.isEmpty && $0 != results[idx].info.title }
            if !parts.isEmpty {
                results[idx].info.description = parts.joined(separator: " ")
            }
        }
    }
    return results
}

func openSidebarGem(_ axApp: AXUIElement, query: String) -> (ok: Bool, gemName: String?, error: String?) {
    let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !q.isEmpty else { return (false, nil, "智能体名称不能为空") }
    let ql = q.lowercased()
    _ = ensureSidebarVisible(axApp)
    guard let mw0 = getMainWindow(axApp) else { return (false, nil, "未找到 Gemini 主窗口") }
    guard let gemsBtn = findSidebarButtonByLabels(mw0, labels: ["智能体", "gems", "gem"]) else {
        return (false, nil, "未在侧边栏找到「智能体 / Gems」入口按钮")
    }
    _ = axPress(gemsBtn)
    usleep(350_000)

    var candidates: [(info: GemInfo, element: AXUIElement)] = []
    _ = waitUntil(timeoutSec: 2.0, intervalMs: 100) {
        guard let w = getMainWindow(axApp) else { return false }
        let scanned = scanGemsInContent(w)
        if !scanned.isEmpty {
            candidates = scanned
            return true
        }
        return false
    }

    let exact = candidates.first {
        $0.info.title.lowercased() == ql || $0.info.id.lowercased() == ql
    }
    let partial = candidates.first {
        $0.info.title.lowercased().contains(ql) ||
        $0.info.description.lowercased().contains(ql) ||
        $0.info.id.lowercased().contains(ql)
    }
    guard let pick = exact ?? partial else {
        return (false, nil, "在智能体(Gems)视图中未找到匹配「\(q)」的智能体")
    }
    _ = axPress(pick.element)
    let ready = waitUntil(timeoutSec: kModeSwitchTimeoutSec, intervalMs: 80) {
        guard let w = getMainWindow(axApp) else { return false }
        return findComposerTextArea(w) != nil
    }
    if !ready {
        return (false, pick.info.title, "点击智能体「\(pick.info.title)」后未找到对话输入框")
    }
    return (true, pick.info.title, nil)
}

func extractConversationReplyText(_ mw: AXUIElement) -> String {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 20 : 16
    let composer = findComposerTextArea(mw)

    // 优先在主对话滚动区按子块分组提取最后一条有意义的消息块；若结构扁平则回退到全正文非侧栏文本过滤
    if let scrollArea = axFind(root, maxDepth: 10, pred: { axString($0, kAXRoleAttribute) == "AXScrollArea" }) {
        let topChildren = axChildren(scrollArea).filter {
            let r = axString($0, kAXRoleAttribute)
            return r != "AXScrollBar" && r != "AXOutline"
        }
        var turnTexts: [String] = []
        for child in topChildren {
            var blocks: [String] = []
            func walkTurn(_ el: AXUIElement, depth: Int) {
                if let comp = composer, CFEqual(el, comp) { return }
                let role = axString(el, kAXRoleAttribute)
                if role == "AXOutline" || role == "AXMenu" || role == "AXScrollBar" || role == "AXButton" { return }
                if role == "AXStaticText" || role == "AXHeading" {
                    let v = axString(el, kAXValueAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
                    let d = axString(el, kAXDescriptionAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
                    let t = axString(el, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
                    let pick = !v.isEmpty ? v : (!d.isEmpty ? d : t)
                    if !pick.isEmpty { blocks.append(pick) }
                }
                if depth >= depthLimit { return }
                for c in axChildren(el) {
                    walkTurn(c, depth: depth + 1)
                }
            }
            walkTurn(child, depth: 0)
            let joined = extractLatestReplyText(from: blocks)
            if !joined.isEmpty {
                turnTexts.append(joined)
            }
        }
        if let lastTurn = turnTexts.last, !lastTurn.isEmpty {
            return lastTurn
        }
    }

    var fallbackBlocks: [String] = []
    collectNonSidebarTexts(root, maxDepth: depthLimit, out: &fallbackBlocks)
    return extractLatestReplyText(from: fallbackBlocks)
}

func scanLibraryItemsInContent(_ mw: AXUIElement, kind: String) -> [LibraryItemInfo] {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 18 : 14
    var rawItems: [LibraryItemInfo] = []
    var seen = Set<String>()

    func walk(_ el: AXUIElement, depth: Int) {
        let role = axString(el, kAXRoleAttribute)
        if role == "AXOutline" || role == "AXMenu" || role == "AXScrollBar" { return }
        if role == "AXButton" || role == "AXGroup" || role == "AXImage" {
            let id = axString(el, "AXIdentifier")
            let desc = axString(el, kAXDescriptionAttribute)
            let title = axString(el, kAXTitleAttribute)
            let help = axString(el, kAXHelpAttribute)
            if let itemKind = classifyLibraryItemKind(role: role, id: id, desc: desc, title: title, help: help) {
                let displayTitle = !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    ? title.trimmingCharacters(in: .whitespacesAndNewlines)
                    : (!desc.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                        ? desc.trimmingCharacters(in: .whitespacesAndNewlines)
                        : (!help.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                            ? help.trimmingCharacters(in: .whitespacesAndNewlines)
                            : itemKind))
                let cleanHelp = help.trimmingCharacters(in: .whitespacesAndNewlines)
                let key = "\(itemKind)|\(displayTitle)|\(cleanHelp)"
                if !seen.contains(key) {
                    seen.insert(key)
                    rawItems.append(LibraryItemInfo(kind: itemKind, title: displayTitle, help: cleanHelp, index: rawItems.count))
                }
                if role == "AXButton" || role == "AXImage" {
                    return
                }
            }
        }
        if depth >= depthLimit { return }
        for c in axChildren(el) {
            walk(c, depth: depth + 1)
        }
    }
    walk(root, depth: 0)
    return filterLibraryItems(rawItems, kind: kind)
}

func scanScheduledItemsInContent(_ mw: AXUIElement) -> [ScheduledItemInfo] {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 18 : 14
    let statusWords = ["已启用", "已暂停", "启用", "暂停", "进行中", "已完成", "active", "enabled", "paused", "scheduled", "completed"]
    var items: [ScheduledItemInfo] = []
    var seen = Set<String>()

    func extractStatus(from texts: [String]) -> String {
        for t in texts {
            let tl = t.lowercased()
            if statusWords.contains(where: { tl == $0 || tl.contains($0) }) {
                return t
            }
        }
        return ""
    }

    // 优先扫描内容区内的行/卡片容器
    var rowNodes: [AXUIElement] = []
    axFindAll(root, maxDepth: depthLimit, pred: { el in
        let r = axString(el, kAXRoleAttribute)
        return r == "AXRow" || r == "AXCell" || r == "AXButton"
    }, out: &rowNodes)

    for node in rowNodes {
        var texts: [String] = []
        let nd = axString(node, kAXDescriptionAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
        let nt = axString(node, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
        if !nt.isEmpty { texts.append(nt) }
        if !nd.isEmpty && nd != nt { texts.append(nd) }
        var statics: [AXUIElement] = []
        axFindAll(node, maxDepth: 5, pred: { axString($0, kAXRoleAttribute) == "AXStaticText" }, out: &statics)
        for st in statics {
            let v = axString(st, kAXValueAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
            if !v.isEmpty && !texts.contains(v) { texts.append(v) }
        }
        guard let title = texts.first, !title.isEmpty else { continue }
        let titleL = title.lowercased()
        if ["已排定", "scheduled", "返回", "back", "新建", "new", "添加", "add", "关闭", "close"].contains(titleL) {
            continue
        }
        let status = extractStatus(from: Array(texts.dropFirst()))
        let detailParts = texts.dropFirst().filter { $0 != status }
        let detail = detailParts.joined(separator: " | ")
        let key = "\(title)|\(detail)".lowercased()
        if !seen.contains(key) {
            seen.insert(key)
            items.append(ScheduledItemInfo(title: title, detail: detail, status: status))
        }
    }

    if items.isEmpty {
        var fallbackTexts: [String] = []
        collectNonSidebarTexts(root, maxDepth: depthLimit, out: &fallbackTexts)
        let filtered = fallbackTexts.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty && $0 != "已排定" && $0.lowercased() != "scheduled" }
        for t in filtered {
            let key = t.lowercased()
            if !seen.contains(key) {
                seen.insert(key)
                items.append(ScheduledItemInfo(title: t, detail: "", status: ""))
            }
        }
    }
    return items
}

func snapshotMediaFilesInDirectory(_ dirPath: String) -> [String: TimeInterval] {
    let fm = FileManager.default
    guard let entries = try? fm.contentsOfDirectory(atPath: dirPath) else { return [:] }
    var snap: [String: TimeInterval] = [:]
    for name in entries where isSupportedMediaFilename(name) {
        let full = (dirPath as NSString).appendingPathComponent(name)
        if let attrs = try? fm.attributesOfItem(atPath: full),
           let mdate = attrs[.modificationDate] as? Date {
            snap[name] = mdate.timeIntervalSince1970
        } else {
            snap[name] = 0
        }
    }
    return snap
}

func copyDownloadedMediaFiles(newFileNames: [String], downloadsDir: String, outDir: String) -> [String] {
    let fm = FileManager.default
    let downloadsCanon = canonicalPath(downloadsDir)
    let outDirCanon = canonicalPath(outDir)
    var copiedPaths: [String] = []
    for name in newFileNames {
        let src = canonicalPath((downloadsCanon as NSString).appendingPathComponent(name))
        var dst = canonicalPath((outDirCanon as NSString).appendingPathComponent(name))
        if src == dst {
            copiedPaths.append(src)
            continue
        }
        if fm.fileExists(atPath: dst) {
            try? fm.removeItem(atPath: dst)
        }
        if (try? fm.copyItem(atPath: src, toPath: dst)) != nil {
            copiedPaths.append(dst)
        } else {
            let altName = "\(Int(Date().timeIntervalSince1970))_\(name)"
            dst = canonicalPath((outDirCanon as NSString).appendingPathComponent(altName))
            if src == dst {
                copiedPaths.append(src)
                continue
            }
            if (try? fm.copyItem(atPath: src, toPath: dst)) != nil {
                copiedPaths.append(dst)
            }
        }
    }
    return copiedPaths
}

func isDownloadTriggerButton(id: String, title: String, desc: String, help: String, inContextMenu: Bool = false) -> Bool {
    let idL = id.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let titleL = title.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let descL = desc.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let helpL = help.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let values = [idL, titleL, descL, helpL]

    let blocked = [
        "google", "docs", "drive", "keep", "gmail", "云端硬盘", "文档",
        "草稿", "draft", "设置", "settings", "更改", "changes",
        "复制", "copy", "分享", "share", "代码", "code", "提示", "prompt",
    ]
    for v in values where !v.isEmpty {
        if blocked.contains(where: { v.contains($0) }) { return false }
    }

    let exactLabels: Set<String> = Set([
        "下载", "download",
        "下载图片", "下载视频", "下载音频", "下载原图", "下载完整尺寸", "下载媒体",
        "download image", "download video", "download audio", "download full size", "download media",
        "保存图片", "保存视频", "保存音频", "存储图像", "将图像存储到“下载”",
        "save image", "save video", "save audio", "save image as...", "save video as...", "save to downloads",
    ])
    if exactLabels.contains(titleL) || exactLabels.contains(descL) || exactLabels.contains(helpL) {
        return true
    }
    if inContextMenu && (titleL == "保存" || descL == "保存" || titleL == "save" || descL == "save") {
        return true
    }
    if idL.contains("download") {
        return true
    }
    let mediaPrefixes = [
        "下载图片", "下载视频", "下载音频", "下载原图", "下载完整尺寸",
        "download image", "download video", "download audio", "download full",
        "保存图片", "保存视频", "保存音频", "save image", "save video", "save audio",
    ]
    for v in [titleL, descL, helpL] where !v.isEmpty {
        if mediaPrefixes.contains(where: { v.hasPrefix($0) }) {
            return true
        }
    }
    return false
}

func triggerMediaDownloadsInContent(_ axApp: AXUIElement, _ mw: AXUIElement) -> Int {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 18 : 14
    var triggered = 0

    // 1. 直接查找内容区中的媒体下载按钮（严格排除「保存到 Google 文档」等非媒体按钮）
    var dlButtons: [AXUIElement] = []
    axFindAll(root, maxDepth: depthLimit, pred: { el in
        guard axString(el, kAXRoleAttribute) == "AXButton",
              axBool(el, kAXEnabledAttribute) != false else { return false }
        return isDownloadTriggerButton(
            id: axString(el, "AXIdentifier"),
            title: axString(el, kAXTitleAttribute),
            desc: axString(el, kAXDescriptionAttribute),
            help: axString(el, kAXHelpAttribute),
            inContextMenu: false
        )
    }, out: &dlButtons)

    for btn in dlButtons {
        if axPress(btn) == .success {
            triggered += 1
            usleep(200_000)
        }
    }
    if triggered > 0 { return triggered }

    // 2. 若无直接下载按钮，尝试对媒体卡片/图片元素触发 AXShowMenu 查找下载菜单项
    var mediaNodes: [AXUIElement] = []
    axFindAll(root, maxDepth: depthLimit, pred: { el in
        let role = axString(el, kAXRoleAttribute)
        if role == "AXOutline" || role == "AXMenu" || role == "AXScrollBar" { return false }
        let desc = axString(el, kAXDescriptionAttribute).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let help = axString(el, kAXHelpAttribute).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let isMediaDesc = desc == "图片" || desc == "视频" || desc == "音频" ||
            desc == "image" || desc == "video" || desc == "audio" ||
            help.contains("图片") || help.contains("视频") || help.contains("image") || help.contains("video")
        if role == "AXImage" || (role == "AXButton" && isMediaDesc) || (role == "AXGroup" && isMediaDesc) {
            return axActions(el).contains("AXShowMenu")
        }
        return false
    }, out: &mediaNodes)

    for node in mediaNodes.prefix(8) {
        if AXUIElementPerformAction(node, "AXShowMenu" as CFString) != .success { continue }
        usleep(180_000)
        var menus: [AXUIElement] = []
        if let w = getMainWindow(axApp) {
            axFindAll(w, maxDepth: 16, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &menus)
        }
        var clickedItem = false
        for menu in menus {
            var mItems: [AXUIElement] = []
            axFindAll(menu, maxDepth: 6, pred: { axString($0, kAXRoleAttribute) == "AXMenuItem" }, out: &mItems)
            if let hit = mItems.first(where: {
                isDownloadTriggerButton(
                    id: axString($0, "AXIdentifier"),
                    title: axString($0, kAXTitleAttribute),
                    desc: axString($0, kAXDescriptionAttribute),
                    help: axString($0, kAXHelpAttribute),
                    inContextMenu: true
                )
            }) {
                if axPress(hit) == .success {
                    triggered += 1
                    clickedItem = true
                    usleep(200_000)
                }
                break
            } else {
                axCancel(menu)
            }
        }
        if !clickedItem {
            dismissStaleDialogs(axApp)
        }
    }
    return triggered
}

func restoreViewAfterReadOnlyScan(_ axApp: AXUIElement, origConvId: String?, scrollBefore: Double?, didScroll: Bool) {
    // 若用户正在前台活跃操作 Gemini.app，不强行切走其当前视图
    if isUserActivelyUsingGeminiForeground(idleThresholdSec: 3.0) {
        return
    }
    var scrolledDuringRestore = didScroll
    if let origId = origConvId, !origId.isEmpty, let wNow = getMainWindow(axApp) {
        var origBtn: AXUIElement? = findSidebarConversationById(wNow, convId: origId)?.element
        if origBtn == nil {
            let found = findSidebarConversationWithScroll(axApp, convId: origId)
            origBtn = found.item?.element
            if found.scrolled { scrolledDuringRestore = true }
        }
        if let btn = origBtn {
            _ = axPress(btn)
            _ = waitUntil(timeoutSec: kConvSwitchTimeoutSec, intervalMs: 60) {
                guard let w = getMainWindow(axApp),
                      let cur = findSidebarConversationById(w, convId: origId) else { return false }
                let st = isElementOrRowSelected(cur.element)
                return st.btnSelected || st.btnValueSelected || st.parentRowSelected
            }
        }
    }
    _ = restoreSidebarScrollPosition(axApp, scrollBefore: scrollBefore, didScroll: scrolledDuringRestore)
}

func findAttachButton(_ mw: AXUIElement) -> AXUIElement? {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 18 : 14
    let pred: (AXUIElement) -> Bool = { el in
        guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
        let d = axString(el, kAXDescriptionAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
        let h = axString(el, kAXHelpAttribute).lowercased()
        return d == "附加" || d.lowercased() == "attach" || h.contains("⌘u") || h.contains("添加文件和工具") || h.contains("add files and tools")
    }
    if let hit = axFind(root, maxDepth: depthLimit, pred: pred) {
        return hit
    }
    if root !== mw {
        return axFind(mw, maxDepth: 18, pred: pred)
    }
    return nil
}

func withBackgroundAttachMenu<T>(
    _ axApp: AXUIElement,
    _ handler: (AXUIElement, [AXUIElement]) -> (result: T, keepOpen: Bool)
) -> (ok: Bool, value: T?, error: String?) {
    guard let mw = getMainWindow(axApp) else {
        return (false, nil, "未找到 Gemini 主窗口")
    }
    guard let attachBtn = findAttachButton(mw) else {
        return (false, nil, "未在输入区找到「附加 (⌘U)」按钮")
    }

    let sem = DispatchSemaphore(value: 0)
    DispatchQueue.global(qos: .userInteractive).async {
        AXUIElementSetMessagingTimeout(attachBtn, 2.5)
        _ = AXUIElementPerformAction(attachBtn, kAXPressAction as CFString)
        sem.signal()
    }

    var foundMenu: AXUIElement? = nil
    var items: [AXUIElement] = []
    let appeared = waitUntil(timeoutSec: kAttachMenuAppearTimeoutSec, intervalMs: kMenuPollIntervalMs) {
        var menus: [AXUIElement] = []
        if let w = getMainWindow(axApp) {
            axFindAll(w, maxDepth: 16, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &menus)
        }
        for ch in axChildren(axApp) {
            if axString(ch, kAXRoleAttribute) == "AXMenu" {
                menus.append(ch)
            }
        }
        for m in menus {
            var curItems: [AXUIElement] = []
            axFindAll(m, maxDepth: 6, pred: { axString($0, kAXRoleAttribute) == "AXMenuItem" }, out: &curItems)
            let nonEmpty = curItems.filter { !axString($0, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
            if !nonEmpty.isEmpty {
                foundMenu = m
                items = nonEmpty
                return true
            }
        }
        return false
    }

    guard appeared, let menu = foundMenu else {
        if let w = getMainWindow(axApp),
           let staleMenu = axFind(w, maxDepth: 16, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }) {
            axCancel(staleMenu)
        }
        _ = sem.wait(timeout: .now() + kMenuCloseWaitSec)
        return (false, nil, "点击「附加」按钮后未出现工具菜单(AXMenu)")
    }

    let (val, keepOpen) = handler(menu, items)
    if !keepOpen {
        axCancel(menu)
    }
    _ = sem.wait(timeout: .now() + kMenuCloseWaitSec)
    return (true, val, nil)
}

func isSystemPickerAttachItem(_ title: String) -> Bool {
    let t = title.trimmingCharacters(in: .whitespacesAndNewlines)
    let tl = t.lowercased()
    let blocked = Set(["文件", "相册", "相机", "file", "files", "upload files", "photos", "photo library", "camera"])
    return blocked.contains(t) || blocked.contains(tl)
}

func attachToolCandidateLabels(_ rawTool: String) -> [String] {
    let t = rawTool.trimmingCharacters(in: .whitespacesAndNewlines)
    let tl = t.lowercased()
    switch tl {
    case "remote_browser", "remote-browser", "browser", "远程浏览器":
        return ["远程浏览器", "remote browser"]
    case "maps", "map", "google_maps", "地图":
        return ["地图", "maps", "google maps"]
    case "drive", "gdrive", "google_drive", "云端硬盘":
        return ["云端硬盘", "google drive", "drive"]
    case "notebooks", "notebook", "笔记本":
        return ["笔记本", "notebooks", "notebook"]
    case "deep_research", "deep-research", "research", "深度研究":
        return ["深度研究", "deep research"]
    case "canvas", "画布":
        return ["画布", "canvas"]
    case "image", "imagen", "nano_banana", "图片", "生成图片":
        return ["生成图片", "图片", "create image", "image", "imagen"]
    case "video", "veo", "视频", "生成视频":
        return ["生成视频", "视频", "create video", "video", "veo"]
    case "music", "lyria", "创作音乐", "音乐":
        return ["创作音乐", "create music", "music"]
    case "guided_learning", "guided-learning", "learning", "学习辅导":
        return ["学习辅导", "guided learning"]
    default:
        return t.isEmpty ? [] : [t, tl]
    }
}

func selectAttachToolIfAvailable(_ axApp: AXUIElement, toolName: String) -> Bool {
    let trimmed = toolName.trimmingCharacters(in: .whitespacesAndNewlines)
    if trimmed.isEmpty { return false }
    let candidates = attachToolCandidateLabels(trimmed).map { $0.lowercased() }
    if candidates.isEmpty { return false }
    let res = withBackgroundAttachMenu(axApp) { menu, items -> (Bool, Bool) in
        for it in items {
            let title = axString(it, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
            if title.isEmpty || isSystemPickerAttachItem(title) { continue }
            let tl = title.lowercased()
            if candidates.contains(where: { tl == $0 || tl.contains($0) }) {
                let err = axPress(it)
                return (err == .success, err == .success)
            }
        }
        axCancel(menu)
        return (false, false)
    }
    return res.ok && (res.value ?? false)
}

/// 识别 Gemini.app 配额/速率限制提示（带长度上限与精确短语过滤，避免把代码/长对话正文误判为限流）。
func detectRateLimitNotice(_ rawText: String) -> String? {
    let trimmed = rawText.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty, trimmed.count <= kRateLimitMaxNoticeLength else { return nil }
    let lower = trimmed.lowercased()

    let zhPhrases = [
        "已达到使用上限",
        "已达使用上限",
        "已达到此模型的使用上限",
        "达到使用上限",
        "已达到上限",
        "配额已用完",
        "超出配额",
        "达到配额上限",
        "请求过于频繁",
        "次数已达上限",
        "模型暂时不可用",
        "上限将于",
        "配额将于",
        "触发速率限制",
    ]
    for p in zhPhrases {
        if trimmed.contains(p) {
            return String(trimmed.prefix(160))
        }
    }

    let enPhrases = [
        "reached your limit",
        "reached the limit",
        "usage limit reached",
        "rate limit exceeded",
        "too many requests",
        "quota exceeded",
        "limit resets",
        "model is currently unavailable",
        "temporarily unavailable",
        "out of capacity",
    ]
    for p in enPhrases {
        if lower.contains(p) {
            return String(trimmed.prefix(160))
        }
    }
    if (lower.contains("you've reached your") || lower.contains("you’ve reached your")) &&
       (lower.contains("limit") || lower.contains("quota")) {
        return String(trimmed.prefix(160))
    }
    if lower.contains("high demand") && lower.contains("try again") {
        return String(trimmed.prefix(160))
    }
    return nil
}

/// 扫描当前内容区短提示控件（跳过 AXOutline 与长对话 AXTextArea），检测 Gemini 配额/限流横幅。
func detectRateLimitInContent(_ mw: AXUIElement) -> String? {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 18 : 14
    func walk(_ el: AXUIElement, depth: Int) -> String? {
        let role = axString(el, kAXRoleAttribute)
        if role == "AXOutline" || role == "AXTextArea" || role == "AXMenu" || role == "AXScrollBar" {
            return nil
        }
        if role == "AXStaticText" || role == "AXHeading" {
            for attr in [kAXValueAttribute, kAXDescriptionAttribute, kAXTitleAttribute] {
                if let hit = detectRateLimitNotice(axString(el, attr)) {
                    return hit
                }
            }
        } else if role == "AXGroup" {
            if let hit = detectRateLimitNotice(axString(el, kAXDescriptionAttribute)) {
                return hit
            }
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

// 未验证: maxDepth 20 沿用本文件其他 AX 遍历的深度,12-11 起看复用对话认错/漏认再调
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

// MARK: - Explicit Setup-Only New Task & Folder Menu (Never Called in Default Dispatch!)

func startNewTask(_ axApp: AXUIElement, _ mw: AXUIElement) -> Bool {
    var triggered = false
    if let mb = axAttr(axApp, kAXMenuBarAttribute) {
        let titles = Set(["发起新对话", "New Chat", "New chat"])
        if let item = axFind(mb as! AXUIElement, maxDepth: 4, pred: { titles.contains(axString($0, kAXTitleAttribute)) }) {
            if axPress(item) == .success { triggered = true }
        }
    }
    if !triggered {
        if let btn = axFind(mw, maxDepth: 12, pred: { el in
            guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
            let d = axString(el, kAXDescriptionAttribute)
            return d == "发起新对话" || d == "New chat" || d == "New Chat"
        }) {
            if axPress(btn) == .success { triggered = true }
        }
    }
    if !triggered { return false }

    let ready = waitUntil(timeoutSec: kWindowAppearTimeoutSec, intervalMs: 80) {
        guard let curWin = getMainWindow(axApp) else { return false }
        return isInTaskMode(curWin) ||
               axFind(curWin, maxDepth: 15, pred: { axString($0, "AXIdentifier") == "chat-input-mode-assign" }) != nil
    }
    if !ready { return false }

    guard let curWin = getMainWindow(axApp) else { return false }
    if !isInTaskMode(curWin) {
        if let taskBtn = axFind(curWin, maxDepth: 15, pred: { axString($0, "AXIdentifier") == "chat-input-mode-assign" }) {
            axPress(taskBtn)
        } else if let mb = axAttr(axApp, kAXMenuBarAttribute),
                  let swItem = axFind(mb as! AXUIElement, maxDepth: 4, pred: {
                      let t = axString($0, kAXTitleAttribute)
                      return t == "切换到任务" || t.lowercased().contains("switch to task")
                  }) {
            axPress(swItem)
        }
        let switched = waitUntil(timeoutSec: kModeSwitchTimeoutSec, intervalMs: 80) {
            guard let w = getMainWindow(axApp) else { return false }
            return isInTaskMode(w)
        }
        if !switched { return false }
    }

    if let w = getMainWindow(axApp),
       let rmBtn = axFind(w, maxDepth: 15, pred: { el in
           guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
           let h = axString(el, kAXHelpAttribute)
           let d = axString(el, kAXDescriptionAttribute)
           return h == "移除此选择" || h == "Remove this selection" || (d == "移除" && h.contains("选择"))
       }) {
        axPress(rmBtn)
        _ = waitUntil(timeoutSec: 2.0, intervalMs: 60) {
            guard let w2 = getMainWindow(axApp) else { return false }
            return findFolderButton(w2) != nil
        }
    }

    return true
}

// MARK: - Model Selector Helpers (Zero-Popup via AXMenuBar Next Model)

func findModelSelectorButton(_ window: AXUIElement) -> AXUIElement? {
    let root = findContentContainer(window) ?? window
    let depthLimit = (root === window) ? 18 : 14
    let matchById: (AXUIElement) -> Bool = { el in
        axString(el, "AXIdentifier") == "tab_stop_model_selector"
    }
    let matchByLabel: (AXUIElement) -> Bool = { el in
        let role = axString(el, kAXRoleAttribute)
        guard role == "AXButton" || role == "AXPopUpButton" || role == "AXMenuButton" else { return false }
        let desc = axString(el, kAXDescriptionAttribute).lowercased()
        let help = axString(el, kAXHelpAttribute).lowercased()
        return desc.contains("选择模型") || desc.contains("select model") ||
            help.contains("下一个模型") || help.contains("next model")
    }
    if let hit = axFind(root, maxDepth: depthLimit, pred: matchById)
        ?? axFind(root, maxDepth: depthLimit, pred: matchByLabel) {
        return hit
    }
    if root !== window {
        return axFind(window, maxDepth: 18, pred: matchById)
            ?? axFind(window, maxDepth: 18, pred: matchByLabel)
    }
    return nil
}

func parseModelNameFromSelector(_ btn: AXUIElement) -> String {
    let raw = [
        axString(btn, kAXDescriptionAttribute),
        axString(btn, kAXTitleAttribute),
        axString(btn, kAXValueAttribute),
    ].first { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty } ?? ""
    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    if trimmed.isEmpty { return "" }
    let suffixes = ["，选择模型", ", 选择模型", "，Select model", ", Select model", "选择模型", "Select model"]
    for s in suffixes {
        if let r = trimmed.range(of: s, options: [.caseInsensitive]) {
            let head = String(trimmed[..<r.lowerBound]).trimmingCharacters(in: CharacterSet(charactersIn: " ,，\t\n"))
            if !head.isEmpty { return head }
        }
    }
    return trimmed
}

func readCurrentModelName(_ axApp: AXUIElement) -> String? {
    guard let mw = getMainWindow(axApp), let btn = findModelSelectorButton(mw) else { return nil }
    let name = parseModelNameFromSelector(btn)
    return name.isEmpty ? nil : name
}

func modelMatches(_ actual: String, target: String) -> Bool {
    let a = actual.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let t = target.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    if a.isEmpty || t.isEmpty { return false }
    return a == t || a.contains(t)
}

func findNextModelMenuItem(_ axApp: AXUIElement) -> AXUIElement? {
    guard let mbObj = axAttr(axApp, kAXMenuBarAttribute),
          CFGetTypeID(mbObj) == AXUIElementGetTypeID() else {
        return nil
    }
    let menuBar = mbObj as! AXUIElement
    return axFind(menuBar, maxDepth: 6, pred: { el in
        let t = axString(el, kAXTitleAttribute)
        return t == "下一个模型" || t == "Next Model"
    })
}

func pressNextModelAndWait(_ axApp: AXUIElement, nextItem: AXUIElement, prevModel: String) -> String {
    _ = axPress(nextItem)
    let deadline = CFAbsoluteTimeGetCurrent() + 1.5
    var cur = prevModel
    while CFAbsoluteTimeGetCurrent() < deadline {
        usleep(40_000)
        if let now = readCurrentModelName(axApp), !now.isEmpty {
            cur = now
            if now != prevModel {
                return now
            }
        }
    }
    return cur
}

func selectModelIfNeeded(
    _ axApp: AXUIElement,
    targetModel: String
) -> (ok: Bool, currentModel: String, changed: Bool, availableModels: [String], error: String?) {
    let candidates = targetModel
        .split(separator: ",")
        .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
        .filter { !$0.isEmpty }
    let startModel = readCurrentModelName(axApp) ?? ""
    if candidates.isEmpty {
        return (true, startModel, false, [], nil)
    }
    if !startModel.isEmpty && modelMatches(startModel, target: candidates[0]) {
        return (true, startModel, false, [startModel], nil)
    }
    guard let nextItem = findNextModelMenuItem(axApp) else {
        return (false, startModel, false, [], "未在 Gemini 菜单栏找到「下一个模型 / Next Model」菜单项")
    }
    var seen: [String] = []
    if !startModel.isEmpty { seen.append(startModel) }
    var cur = startModel
    // 单候选时边切边命中即停；多候选时先优先匹配首个候选，若未命中则在已见列表里按优先级回落匹配
    let singleTarget = candidates.count == 1 ? candidates[0] : nil
    var matched = false
    for _ in 0..<10 {
        let nxt = pressNextModelAndWait(axApp, nextItem: nextItem, prevModel: cur)
        cur = nxt
        if !nxt.isEmpty && !seen.contains(nxt) {
            seen.append(nxt)
        }
        if let st = singleTarget, !nxt.isEmpty && modelMatches(nxt, target: st) {
            matched = true
            break
        }
        if singleTarget == nil, !nxt.isEmpty && modelMatches(nxt, target: candidates[0]) {
            matched = true
            break
        }
        if nxt.isEmpty || nxt == startModel {
            break
        }
    }
    if !matched && candidates.count > 1 {
        // 按候选优先级挑选第一个真实存在的模型，再切过去
        if let chosen = candidates.first(where: { cand in seen.contains(where: { modelMatches($0, target: cand) }) }) {
            if !cur.isEmpty && modelMatches(cur, target: chosen) {
                matched = true
            } else {
                for _ in 0..<10 {
                    let nxt = pressNextModelAndWait(axApp, nextItem: nextItem, prevModel: cur)
                    cur = nxt
                    if !nxt.isEmpty && modelMatches(nxt, target: chosen) {
                        matched = true
                        break
                    }
                    if nxt.isEmpty || nxt == startModel {
                        break
                    }
                }
            }
        }
    }
    if !matched {
        // 恢复原模型，避免残留状态变更
        for _ in 0..<10 where !startModel.isEmpty && cur != startModel {
            cur = pressNextModelAndWait(axApp, nextItem: nextItem, prevModel: cur)
        }
        let avail = seen.joined(separator: ", ")
        let wanted = candidates.joined(separator: " / ")
        return (false, cur, false, seen, "当前模式/账号无法切换到模型「\(wanted)」，当前可切换模型：\(avail)")
    }
    return (true, cur, cur != startModel, seen, nil)
}

func withBackgroundFolderMenu<T>(
    _ axApp: AXUIElement,
    _ handler: (AXUIElement, [AXUIElement]) -> (result: T, keepOpenForOpenPanel: Bool)
) -> (ok: Bool, value: T?, error: String?) {
    guard let mw = getMainWindow(axApp) else {
        return (false, nil, "未找到 Gemini 主窗口")
    }
    guard let folderBtn = findFolderButton(mw) else {
        return (false, nil, "未在任务模式界面找到「文件夹」按钮")
    }

    let sem = DispatchSemaphore(value: 0)
    DispatchQueue.global(qos: .userInteractive).async {
        AXUIElementSetMessagingTimeout(folderBtn, kFolderMenuPressTimeoutSec)
        _ = AXUIElementPerformAction(folderBtn, kAXPressAction as CFString)
        sem.signal()
    }

    var foundMenu: AXUIElement? = nil
    var items: [AXUIElement] = []
    let appeared = waitUntil(timeoutSec: kFolderMenuAppearTimeoutSec, intervalMs: kMenuPollIntervalMs) {
        guard let w = getMainWindow(axApp) else { return false }
        var menus: [AXUIElement] = []
        axFindAll(w, maxDepth: 15, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &menus)
        for m in menus {
            var curItems: [AXUIElement] = []
            axFindAll(m, maxDepth: 8, pred: { axString($0, kAXRoleAttribute) == "AXMenuItem" }, out: &curItems)
            let hasFolderContent = curItems.contains { it in
                !axString(it, kAXValueAttribute).isEmpty || axString(it, "AXIdentifier") == "performAction"
            }
            if hasFolderContent {
                foundMenu = m
                items = curItems
                return true
            }
        }
        return false
    }

    guard appeared, let menu = foundMenu else {
        if let w = getMainWindow(axApp),
           let staleMenu = axFind(w, maxDepth: 15, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }) {
            axCancel(staleMenu)
        }
        _ = sem.wait(timeout: .now() + kMenuCloseWaitSec)
        return (false, nil, "点击「文件夹」按钮后未出现已填充的文件夹菜单(AXMenu)")
    }

    let (val, keepOpen) = handler(menu, items)
    if !keepOpen {
        if let w = getMainWindow(axApp),
           let stillMenu = axFind(w, maxDepth: 15, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }) {
            axCancel(stillMenu)
        }
    }
    _ = sem.wait(timeout: .now() + kMenuCloseWaitSec)
    return (true, val, nil)
}

func handleAllowSheetIfPresent(_ axApp: AXUIElement, expectedBase: String) -> (ok: Bool, error: String?) {
    var sheetEl: AXUIElement? = nil
    _ = waitUntil(timeoutSec: 3.0, intervalMs: 60) {
        guard let w = getMainWindow(axApp) else { return false }
        if hasSelectedFolderChip(w, expectedName: expectedBase) { return true }
        if let sh = axFind(w, maxDepth: 4, pred: { axString($0, kAXRoleAttribute) == "AXSheet" }) {
            sheetEl = sh
            return true
        }
        return false
    }

    if let sheet = sheetEl {
        var texts: [AXUIElement] = []
        axFindAll(sheet, maxDepth: 5, pred: { axString($0, kAXRoleAttribute) == "AXStaticText" }, out: &texts)
        let msg = texts.map { axString($0, kAXValueAttribute) }.filter { !$0.isEmpty }.joined(separator: " ")

        if let allowBtn = axFind(sheet, maxDepth: 6, pred: { el in
            let id = axString(el, "AXIdentifier")
            let d = axString(el, kAXDescriptionAttribute)
            return (id == "action-button-1" && (d == "允许" || d == "Allow")) || d == "允许" || d == "Allow"
        }) {
            axPress(allowBtn)
            _ = waitUntil(timeoutSec: 3.0, intervalMs: 60) {
                guard let w = getMainWindow(axApp) else { return false }
                return hasSelectedFolderChip(w, expectedName: expectedBase)
            }
        } else {
            if let okAlertBtn = axFind(sheet, maxDepth: 6, pred: { axString($0, kAXRoleAttribute) == "AXButton" }) {
                axPress(okAlertBtn)
            }
            return (false, "Gemini 拒绝挂载该文件夹：\(msg.isEmpty ? "未知弹窗提示" : msg)")
        }
    }

    guard let finalW = getMainWindow(axApp), hasSelectedFolderChip(finalW, expectedName: expectedBase) else {
        return (false, "选择文件夹「\(expectedBase)」后界面未确认挂载")
    }
    return (true, nil)
}

struct FolderConnectOutcome {
    var ok: Bool
    var mode: String
    var mountDir: String
    var foregroundSec: Double
    var prevAppName: String
    var error: String?
}

struct DesktopSnapshot {
    var geminiPrevState: String // minimized | hidden | behind | front
    var prevNonGeminiApp: NSRunningApplication?
    var prevFocusedElement: AXUIElement?
    var prevAppName: String
}

/// 捕获文件夹菜单建槽前的桌面状态：原前台非 Gemini 应用、其键盘焦点元素、Gemini 主窗口原态。
func captureDesktopSnapshot(app: NSRunningApplication, axApp: AXUIElement, mw: AXUIElement) -> DesktopSnapshot {
    let frontmost = NSWorkspace.shared.frontmostApplication
    let geminiState: String
    if axBool(mw, kAXMinimizedAttribute) == true {
        geminiState = "minimized"
    } else if app.isHidden {
        geminiState = "hidden"
    } else if frontmost?.bundleIdentifier == kGeminiBundleID || frontmost?.processIdentifier == app.processIdentifier {
        geminiState = "front"
    } else {
        geminiState = "behind"
    }

    var prevApp: NSRunningApplication? = nil
    var prevFocused: AXUIElement? = nil
    let prevName = frontmost?.localizedName ?? ""
    if let fm = frontmost,
       fm.bundleIdentifier != kGeminiBundleID,
       fm.processIdentifier != app.processIdentifier,
       !fm.isTerminated {
        prevApp = fm
        let prevAXApp = AXUIElementCreateApplication(fm.processIdentifier)
        if let focusedObj = axAttr(prevAXApp, kAXFocusedUIElementAttribute) {
            prevFocused = (focusedObj as! AXUIElement)
        }
    }
    return DesktopSnapshot(
        geminiPrevState: geminiState,
        prevNonGeminiApp: prevApp,
        prevFocusedElement: prevFocused,
        prevAppName: prevName
    )
}

func shouldAlwaysBackgroundGemini() -> Bool {
    return ProcessInfo.processInfo.environment["GEMINI_APP_KEEP_FOREGROUND"] != "1"
}

/// 纯函数：根据原桌面快照计算需要执行的恢复步骤（便于单元测试覆盖全部窗口状态与 alwaysBackground 策略）。
func computeDesktopRestoreSteps(
    geminiPrevState: String,
    hasPrevNonGeminiApp: Bool,
    hasPrevFocus: Bool,
    alwaysBackground: Bool = true
) -> [String] {
    var steps: [String] = []
    if alwaysBackground && hasPrevNonGeminiApp {
        steps.append("hide_gemini")
    } else if geminiPrevState == "minimized" {
        steps.append("minimize_gemini")
    } else if geminiPrevState == "hidden" {
        steps.append("hide_gemini")
    }
    if hasPrevNonGeminiApp {
        steps.append("reactivate_prev_app")
        if hasPrevFocus {
            steps.append("restore_prev_focus")
        }
    }
    return steps
}

/// 唯一允许调用 activate 的隔离函数：严格校验目标绝非 Gemini.app 后，才把焦点还给原先的前台非 Gemini 应用。
func restorePreviousNonGeminiApp(_ prevApp: NSRunningApplication, geminiPID: pid_t) -> Bool {
    guard prevApp.bundleIdentifier != kGeminiBundleID,
          prevApp.processIdentifier != geminiPID,
          !prevApp.isTerminated else {
        return false
    }
    if #available(macOS 14.0, *) {
        return prevApp.activate()
    }
    // macOS 13 fallback (NSApplication.ActivationOptions.activateIgnoringOtherApps.rawValue == 2), avoids deprecation warning on macOS 14+
    return prevApp.activate(options: NSApplication.ActivationOptions(rawValue: 2))
}

/// 操作结束后立刻退居后台并恢复桌面原状（目标打断 < 1s）：退后/恢复 Gemini + 切回原非 Gemini 应用并恢复键盘焦点。
func restoreDesktopAfterFolderMenu(
    snapshot: DesktopSnapshot,
    app: NSRunningApplication,
    axApp: AXUIElement,
    alwaysBackground: Bool = shouldAlwaysBackgroundGemini()
) -> (restored: Bool, steps: [String], elapsedSec: Double) {
    let t0 = Date()
    let planned = computeDesktopRestoreSteps(
        geminiPrevState: snapshot.geminiPrevState,
        hasPrevNonGeminiApp: snapshot.prevNonGeminiApp != nil,
        hasPrevFocus: snapshot.prevFocusedElement != nil,
        alwaysBackground: alwaysBackground
    )
    var executed: [String] = []
    for step in planned {
        switch step {
        case "minimize_gemini":
            if let mw = getMainWindow(axApp) {
                if AXUIElementSetAttributeValue(mw, kAXMinimizedAttribute as CFString, kCFBooleanTrue) == .success {
                    executed.append(step)
                }
            }
        case "hide_gemini":
            let axHidden = AXUIElementSetAttributeValue(axApp, kAXHiddenAttribute as CFString, kCFBooleanTrue) == .success
            let appHidden = app.hide()
            if axHidden || appHidden {
                executed.append(step)
            }
        case "reactivate_prev_app":
            if let prevApp = snapshot.prevNonGeminiApp,
               restorePreviousNonGeminiApp(prevApp, geminiPID: app.processIdentifier) {
                executed.append(step)
            }
        case "restore_prev_focus":
            if let focusedEl = snapshot.prevFocusedElement {
                if AXUIElementSetAttributeValue(focusedEl, kAXFocusedAttribute as CFString, kCFBooleanTrue) == .success {
                    executed.append(step)
                }
            }
        default:
            break
        }
    }
    let elapsed = (Date().timeIntervalSince(t0) * 1000.0).rounded() / 1000.0
    return (!executed.isEmpty || planned.isEmpty, executed, elapsed)
}

/// 仅用于显式一次性 prepare-pool 建槽或显式传 --allow-folder-menu。
func formatFolderMenuMissingOutcome(
    targetCanonical: String,
    authorizedFolders: [String],
    menuPaths: [String],
    prevAppName: String
) -> FolderConnectOutcome {
    let authList = authorizedFolders.sorted().joined(separator: ", ")
    let menuList = menuPaths.joined(separator: ", ")
    let targetAuthorized = findBestConnectedRoot(targetCanonical: targetCanonical, roots: authorizedFolders) != nil
    if targetAuthorized && menuPaths.isEmpty {
        return FolderConnectOutcome(
            ok: false,
            mode: "menu_empty",
            mountDir: "",
            foregroundSec: 0,
            prevAppName: prevAppName,
            error: "目标目录 \(targetCanonical) 已在 Gemini 授权列表中（已授权：\(authList)），但文件夹菜单为空（菜单未就绪，常见于 Gemini.app 冷启动或主窗口尚未唤醒）。请切到 Gemini.app 主窗口激活一次界面（或手动点一次输入框/文件夹按钮）后重试。"
        )
    }
    if targetAuthorized {
        return FolderConnectOutcome(
            ok: false,
            mode: "menu_mismatch",
            mountDir: "",
            foregroundSec: 0,
            prevAppName: prevAppName,
            error: "目标目录 \(targetCanonical) 已在 Gemini 授权列表中（已授权：\(authList)），但当前文件夹菜单未出现匹配项（菜单项：\(menuList)）。请切到 Gemini.app 确认当前登录账号及「设置 -> 任务 -> 关联的文件夹」状态，必要时重启 Gemini.app 后重试。"
        )
    }
    return FolderConnectOutcome(
        ok: false,
        mode: "unconnected",
        mountDir: "",
        foregroundSec: 0,
        prevAppName: prevAppName,
        error: "目标目录 \(targetCanonical) 不在任何已连接父目录内（当前已授权：\(authList.isEmpty ? "无" : authList)；菜单项：\(menuList.isEmpty ? "空" : menuList)）。请先在 Gemini「设置 -> 任务 -> 关联的文件夹」添加父目录后重试。"
    )
}

func connectFolderViaMenu(_ axApp: AXUIElement, targetDir: String, preferredMountDir: String?) -> FolderConnectOutcome {
    let targetCanonical = canonicalPath(targetDir)
    let prevName = NSWorkspace.shared.frontmostApplication?.localizedName ?? ""
    let authorizedSet = Set(readAuthorizedConnectedFolders())

    struct MenuPick {
        var matchedPath: String?
        var pressErr: AXError = .failure
        var availablePaths: [String] = []
    }

    let menuRes = withBackgroundFolderMenu(axApp) { menu, items -> (MenuPick, Bool) in
        var pathToItem: [(path: String, item: AXUIElement)] = []
        for it in items {
            let val = axString(it, kAXValueAttribute)
            if val.isEmpty { continue }
            let canon = canonicalPath(val)
            pathToItem.append((canon, it))
        }

        var chosen: (path: String, item: AXUIElement)? = nil
        if let pref = preferredMountDir, !pref.isEmpty {
            let prefCanon = canonicalPath(pref)
            chosen = pathToItem.first(where: { $0.path == prefCanon })
        }
        if chosen == nil {
            let candidates: [(path: String, item: AXUIElement)] = pathToItem.filter { pair in
                guard isPath(targetCanonical, under: pair.path) else { return false }
                if !authorizedSet.isEmpty {
                    return authorizedSet.contains(pair.path)
                }
                return pair.path == targetCanonical
            }
            chosen = candidates.max(by: { $0.path.count < $1.path.count })
        }

        if let pick = chosen {
            let err = axPress(pick.item)
            return (MenuPick(matchedPath: pick.path, pressErr: err, availablePaths: pathToItem.map { $0.path }), true)
        } else {
            axCancel(menu)
            return (MenuPick(matchedPath: nil, pressErr: .failure, availablePaths: pathToItem.map { $0.path }), false)
        }
    }

    guard menuRes.ok, let pick = menuRes.value else {
        return FolderConnectOutcome(ok: false, mode: "", mountDir: "", foregroundSec: 0, prevAppName: prevName, error: menuRes.error)
    }

    guard let matchedPath = pick.matchedPath else {
        return formatFolderMenuMissingOutcome(
            targetCanonical: targetCanonical,
            authorizedFolders: Array(authorizedSet),
            menuPaths: pick.availablePaths,
            prevAppName: prevName
        )
    }

    if pick.pressErr != .success {
        return FolderConnectOutcome(ok: false, mode: "", mountDir: matchedPath, foregroundSec: 0, prevAppName: prevName, error: "点选文件夹菜单项失败（AXError \(pick.pressErr.rawValue)）")
    }

    let mountBase = URL(fileURLWithPath: matchedPath).lastPathComponent
    let confirm = handleAllowSheetIfPresent(axApp, expectedBase: mountBase)
    if !confirm.ok {
        return FolderConnectOutcome(ok: false, mode: "", mountDir: matchedPath, foregroundSec: 0, prevAppName: prevName, error: confirm.error)
    }

    let mode = (matchedPath == targetCanonical) ? "exact" : "parent"
    return FolderConnectOutcome(ok: true, mode: mode, mountDir: matchedPath, foregroundSec: 0.0, prevAppName: prevName, error: nil)
}

// MARK: - Background Backup Limit Prompt Dismissal

func isContinueActionButton(_ el: AXUIElement) -> Bool {
    guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
    let id = axString(el, "AXIdentifier")
    let d = axString(el, kAXDescriptionAttribute)
    return id == "tab_stop_继续" || id == "tab_stop_Continue" ||
           d == "继续" || d == "Continue" ||
           d.hasPrefix("继续，") || d.hasPrefix("继续,") ||
           d.hasPrefix("Continue,") || d.hasPrefix("Continue，")
}

func textIndicatesBackupLimit(_ text: String) -> Bool {
    if text.isEmpty { return false }
    let lower = text.lowercased()
    if lower.contains("backup can’t be completed") ||
       lower.contains("backup can't be completed") ||
       lower.contains("backup limit") ||
       lower.contains("failed backups") ||
       lower.contains("continue without a backup") {
        return true
    }
    if text.contains("无法完成备份") ||
       text.contains("备份上限") ||
       text.contains("备份失败") ||
       text.contains("不备份继续") {
        return true
    }
    return false
}

func isBackupLimitCardGroup(_ el: AXUIElement) -> Bool {
    guard axString(el, kAXRoleAttribute) == "AXGroup" else { return false }
    if textIndicatesBackupLimit(axString(el, kAXDescriptionAttribute)) {
        return true
    }
    let hasSettingsLink = axFind(el, maxDepth: 3, pred: { child in
        axString(child, kAXRoleAttribute) == "AXLink" &&
        axString(child, "AXIdentifier") == "gemini://settings/tasks"
    }) != nil
    if hasSettingsLink { return true }
    let hasBackupHeading = axFind(el, maxDepth: 2, pred: { child in
        let role = axString(child, kAXRoleAttribute)
        guard role == "AXHeading" || role == "AXStaticText" else { return false }
        return textIndicatesBackupLimit(axString(child, kAXDescriptionAttribute)) ||
               textIndicatesBackupLimit(axString(child, kAXValueAttribute))
    }) != nil
    return hasBackupHeading
}

func findBackupLimitContinueButton(_ mw: AXUIElement) -> AXUIElement? {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? kDefaultMaxAXDepth : 18
    var cards: [AXUIElement] = []
    func collectCards(_ el: AXUIElement, depth: Int) {
        let role = axString(el, kAXRoleAttribute)
        if role == "AXOutline" { return }
        if role == "AXGroup" && isBackupLimitCardGroup(el) {
            cards.append(el)
        }
        if depth >= depthLimit { return }
        for c in axChildren(el) {
            collectCards(c, depth: depth + 1)
        }
    }
    collectCards(root, depth: 0)
    for card in cards {
        if let btn = axFind(card, maxDepth: 3, pred: { isContinueActionButton($0) }) {
            return btn
        }
    }
    return nil
}

func dismissBackupLimitCardIfPresent(_ axApp: AXUIElement, waitTimeoutSec: Double = 0.0) -> Bool {
    var targetBtn: AXUIElement? = nil
    if waitTimeoutSec > 0 {
        _ = waitUntil(timeoutSec: waitTimeoutSec, intervalMs: kDefaultPollIntervalMs) {
            guard let w = getMainWindow(axApp) else { return false }
            if let btn = findBackupLimitContinueButton(w) {
                targetBtn = btn
                return true
            }
            return false
        }
    } else if let w = getMainWindow(axApp) {
        targetBtn = findBackupLimitContinueButton(w)
    }

    guard let btn = targetBtn else { return false }
    let err = axPress(btn)
    guard err == .success else { return false }

    _ = waitUntil(timeoutSec: kBackupPromptDismissWaitSec, intervalMs: kDefaultPollIntervalMs) {
        guard let w = getMainWindow(axApp) else { return true }
        return findBackupLimitContinueButton(w) == nil
    }
    return true
}

// MARK: - Background Prompt Input & Send

func inputAndSendPromptBackground(_ axApp: AXUIElement, prompt: String, skipPostWait: Bool = false) -> (ok: Bool, backupSkipped: Bool, error: String?) {
    guard let mw = getMainWindow(axApp), let ta = findComposerTextArea(mw) else {
        return (false, false, "未找到任务输入框(AXTextArea)")
    }

    var writeOk = false
    for _ in 0..<2 {
        let err = AXUIElementSetAttributeValue(ta, kAXValueAttribute as CFString, prompt as CFTypeRef)
        usleep(180_000) // 依据: 等待 SwiftUI 绑定同步到输入框; 实测: 150-200ms 同步完成
        let readback = axString(ta, kAXValueAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
        if err == .success && !readback.isEmpty {
            writeOk = true
            break
        }
        usleep(150_000)
    }
    if !writeOk {
        return (false, false, "后台通过 AXValue 向 Gemini 任务输入框写入提示词失败")
    }

    let hasSend = waitUntil(timeoutSec: kSendEnableTimeoutSec, intervalMs: 60) {
        guard let w = getMainWindow(axApp),
              let sb = findSendButton(w) else {
            return false
        }
        return axBool(sb, kAXEnabledAttribute) ?? false
    }

    guard hasSend,
          let w = getMainWindow(axApp),
          let sendBtn = findSendButton(w) else {
        return (false, false, "未找到可用的发送按钮(send_button)")
    }

    func verifySubmitted(timeout: Double) -> Bool {
        return waitUntil(timeoutSec: timeout, intervalMs: 100) {
            guard let w2 = getMainWindow(axApp) else { return false }
            if findStopButton(w2) != nil {
                return true
            }
            if let ta2 = findComposerTextArea(w2) {
                let v = axString(ta2, kAXValueAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
                if v.isEmpty { return true }
            } else {
                return true
            }
            return false
        }
    }

    axPress(sendBtn)

    var backupSkipped = false
    if skipPostWait {
        usleep(kSkipPostWaitSettleUs)
        if dismissBackupLimitCardIfPresent(axApp, waitTimeoutSec: 0.0) {
            backupSkipped = true
        }
        _ = verifySubmitted(timeout: kSkipPostWaitQuickVerifySec)
        return (true, backupSkipped, nil)
    }

    usleep(400_000) // 依据: 等待可能出现的备份提示卡片或一次性引导页渲染; 实测: 无弹窗时直接跳过
    if dismissBackupLimitCardIfPresent(axApp, waitTimeoutSec: 0.0) {
        backupSkipped = true
    } else if let wOnb = getMainWindow(axApp),
              let contBtn = axFind(wOnb, maxDepth: 15, pred: { el in
                  guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
                  let id = axString(el, "AXIdentifier")
                  let d = axString(el, kAXDescriptionAttribute)
                  return id == "tab_stop_继续" || id == "tab_stop_Continue" || d == "继续" || d == "Continue"
              }) {
        axPress(contBtn)
        usleep(450_000)
    }

    // 不再二次点击发送：首次点击可能已经发出、只是输入框还没刷新，
    // 再点一次会把同一任务发两遍（实测出现过同一任务进两个对话、输入框残留任务文字）。
    // 这里只把确认等待延长到原来两次的总和；仍未确认时带 MAYBE_SENT 标记报失败，交给上层决定。
    let submitted = verifySubmitted(timeout: kSubmitVerifyHalfTimeoutSec * 2)

    if !submitted {
        return (false, backupSkipped, "后台点击发送按钮后输入框未清空，任务可能已发出（MAYBE_SENT），为避免重复发送不再重试")
    }

    if !backupSkipped && dismissBackupLimitCardIfPresent(axApp, waitTimeoutSec: kBackupPromptPostDispatchWaitSec) {
        backupSkipped = true
    }
    return (true, backupSkipped, nil)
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

// MARK: - Main

let args = Array(CommandLine.arguments.dropFirst())
guard let cmd = args.first else {
    emitAndExit(JSONResult(
        ok: false,
        code: 2,
        error: "用法: gemini-ax-helper <check|dump|resolve-mount|plan-desktop-restore|connect-folder|prepare-pool-slot|dispatch|dismiss-backup-prompt|conv-status|conv-status-batch|delete-conv|list-notebooks|list-tools|list-gems|list-library|list-scheduled|read-conv-reply|download-conv-media|continue-conv|stop-conv|rename-conv|read-model|list-models|self-test-full-harvest> [--dir <路径>] [--mount-dir <路径>] [--conv-id <会话ID>] [--title <标题>] [--prompt <内容>] [--wait-sec <秒>]"
    ))
}

if cmd == "self-test-full-harvest" {
    var probeMode: String? = nil
    var probeDir = ""
    var probeNotebook = ""
    var probeGem = ""
    var probeFilename: String? = nil
    var probeKind: String? = nil
    var probeUrlText: String? = nil
    var probeCopyDownloadsDir: String? = nil
    var probeCopyOutDir: String? = nil
    var probeCopyFilesCsv: String? = nil
    var i = 1
    while i < args.count {
        if args[i] == "--mode", i + 1 < args.count {
            probeMode = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); i += 2
        } else if args[i] == "--dir", i + 1 < args.count {
            probeDir = args[i + 1]; i += 2
        } else if args[i] == "--notebook", i + 1 < args.count {
            probeNotebook = args[i + 1]; i += 2
        } else if args[i] == "--gem", i + 1 < args.count {
            probeGem = args[i + 1]; i += 2
        } else if args[i] == "--filename", i + 1 < args.count {
            probeFilename = args[i + 1]; i += 2
        } else if args[i] == "--kind", i + 1 < args.count {
            probeKind = args[i + 1]; i += 2
        } else if args[i] == "--url-text", i + 1 < args.count {
            probeUrlText = args[i + 1]; i += 2
        } else if args[i] == "--copy-downloads-dir", i + 1 < args.count {
            probeCopyDownloadsDir = args[i + 1]; i += 2
        } else if args[i] == "--copy-out-dir", i + 1 < args.count {
            probeCopyOutDir = args[i + 1]; i += 2
        } else if args[i] == "--copy-files", i + 1 < args.count {
            probeCopyFilesCsv = args[i + 1]; i += 2
        } else {
            i += 1
        }
    }

    // 支持单点探针模式，便于单测精准校验边界输入
    if let m = probeMode {
        let valid = kValidDispatchModes.contains(m)
        let lightweight = isLightweightChatDispatch(requestedMode: m, targetDir: probeDir, notebook: probeNotebook, gem: probeGem)
        emitAndExit(JSONResult(
            ok: valid,
            code: valid ? 0 : 2,
            message: valid ? (lightweight ? "lightweight_chat" : "task_mode") : "invalid_mode",
            error: valid ? nil : "不支持的 mode：\(m)",
            dispatch_mode: lightweight ? "chat_new" : "task",
            supported_modes: kSupportedModesList,
            requested_mode: m
        ))
    }
    if let fn = probeFilename {
        let okMedia = isSupportedMediaFilename(fn)
        emitAndExit(JSONResult(
            ok: okMedia,
            code: okMedia ? 0 : 2,
            message: okMedia ? "media_supported" : "media_rejected",
            downloaded_files: okMedia ? [fn] : []
        ))
    }
    if let k = probeKind {
        let parsed = parseLibraryKind(k)
        let sampleItems = [
            LibraryItemInfo(kind: "doc", title: "Canvas Doc", help: "canvas", index: 0),
            LibraryItemInfo(kind: "image", title: "图片", help: "生成图片", index: 1),
            LibraryItemInfo(kind: "video", title: "视频", help: "生成视频", index: 2),
        ]
        if let validKind = parsed {
            let filtered = filterLibraryItems(sampleItems, kind: validKind)
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "kind=\(validKind)",
                library_items: filtered
            ))
        }
        emitAndExit(JSONResult(
            ok: false,
            code: 2,
            error: "不支持的 library kind：\(k)"
        ))
    }
    if let ut = probeUrlText {
        let parsed = parseUrlAndTitle(ut)
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: parsed.url ?? "",
            conv_title: parsed.title
        ))
    }
    if let dlDir = probeCopyDownloadsDir, let outDir = probeCopyOutDir {
        let names = (probeCopyFilesCsv ?? "")
            .split(separator: ",")
            .map { String($0).trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        let copied = copyDownloadedMediaFiles(newFileNames: names, downloadsDir: dlDir, outDir: outDir)
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "copy_probe_done",
            downloaded_files: copied
        ))
    }

    // 默认执行全量无 UI 离线自测套
    var failures: [String] = []
    for m in ["", "task", "chat", "research", "image", "video", "music"] {
        if !kValidDispatchModes.contains(m) { failures.append("missing_mode:\(m)") }
    }
    if kValidDispatchModes.contains("unknown_mode") { failures.append("accepted_unknown_mode") }
    if !isLightweightChatDispatch(requestedMode: "chat", targetDir: "", notebook: "", gem: "") {
        failures.append("chat_should_allow_empty_dir")
    }
    if !isLightweightChatDispatch(requestedMode: "music", targetDir: "", notebook: "", gem: "") {
        failures.append("music_empty_dir_should_be_lightweight")
    }
    if isLightweightChatDispatch(requestedMode: "task", targetDir: "", notebook: "", gem: "") {
        failures.append("task_should_require_dir")
    }
    if isLightweightChatDispatch(requestedMode: "image", targetDir: "/tmp/proj", notebook: "", gem: "") {
        failures.append("image_with_dir_should_stay_task")
    }
    if !isLightweightChatDispatch(requestedMode: "", targetDir: "/tmp/proj", notebook: "notebooks/nb1", gem: "") {
        failures.append("notebook_with_dir_should_route_lightweight")
    }
    if !isLightweightChatDispatch(requestedMode: "", targetDir: "/tmp/proj", notebook: "", gem: "Code Reviewer") {
        failures.append("gem_with_dir_should_route_lightweight")
    }
    if validateDispatchFlags(requestedMode: "", targetDir: "", prompt: "hi", notebook: "nb1", gem: "gem1", attachments: []).ok {
        failures.append("notebook_and_gem_should_conflict")
    }
    if validateDispatchFlags(requestedMode: "task", targetDir: "", prompt: "hi", notebook: "nb1", gem: "", attachments: []).ok {
        failures.append("task_with_notebook_should_conflict")
    }
    if !isDownloadTriggerButton(id: "", title: "下载", desc: "", help: "", inContextMenu: false) ||
       !isDownloadTriggerButton(id: "", title: "Download image", desc: "", help: "", inContextMenu: false) ||
       !isDownloadTriggerButton(id: "", title: "保存", desc: "", help: "", inContextMenu: true) {
        failures.append("download_btn_positive_failed")
    }
    if isDownloadTriggerButton(id: "", title: "保存到 Google 文档", desc: "", help: "", inContextMenu: false) ||
       isDownloadTriggerButton(id: "", title: "Save to Docs", desc: "", help: "", inContextMenu: false) ||
       isDownloadTriggerButton(id: "", title: "保存", desc: "", help: "", inContextMenu: false) ||
       isDownloadTriggerButton(id: "", title: "Save draft", desc: "", help: "", inContextMenu: false) {
        failures.append("download_btn_negative_failed")
    }

    let goodMedia = ["a.png", "b.JPG", "c.jpeg", "d.webp", "e.gif", "f.mp4", "g.MOV", "h.webm", "i.mp3", "j.wav", "k.m4a"]
    for f in goodMedia where !isSupportedMediaFilename(f) {
        failures.append("rejected_valid_media:\(f)")
    }
    let badMedia = ["", ".hidden.png", "notes.txt", "report.pdf", "pic.png.crdownload", "video.mp4.download"]
    for f in badMedia where isSupportedMediaFilename(f) {
        failures.append("accepted_invalid_media:\(f)")
    }

    if parseLibraryKind("all") != "all" || parseLibraryKind("DOC") != "doc" ||
       parseLibraryKind("image") != "image" || parseLibraryKind("video") != "video" ||
       parseLibraryKind("audio") != nil {
        failures.append("library_kind_parse_failed")
    }
    let libSample = [
        LibraryItemInfo(kind: "doc", title: "Canvas A", help: "canvas", index: 0),
        LibraryItemInfo(kind: "image", title: "图片", help: "图片 1", index: 1),
        LibraryItemInfo(kind: "video", title: "视频", help: "视频 1", index: 2),
    ]
    if filterLibraryItems(libSample, kind: "all").count != 3 ||
       filterLibraryItems(libSample, kind: "doc").count != 1 ||
       filterLibraryItems(libSample, kind: "image").count != 1 ||
       filterLibraryItems(libSample, kind: "video").count != 1 {
        failures.append("library_filter_failed")
    }
    if classifyLibraryItemKind(role: "AXButton", id: "", desc: "图片", title: "", help: "") != "image" ||
       classifyLibraryItemKind(role: "AXButton", id: "", desc: "视频", title: "", help: "") != "video" ||
       classifyLibraryItemKind(role: "AXGroup", id: "", desc: "canvas_doc", title: "", help: "") != "doc" {
        failures.append("library_classify_failed")
    }

    let parsed1 = parseUrlAndTitle("My Report - https://gemini.google.com/app/abc123")
    if parsed1.url != "https://gemini.google.com/app/abc123" || parsed1.title != "My Report" {
        failures.append("url_title_parse_failed")
    }
    let parsed2 = parseUrlAndTitle("notebooks/nb-42")
    if parsed2.url != nil || parsed2.title != "nb-42" {
        failures.append("notebook_title_parse_failed")
    }
    let replySample = extractLatestReplyText(from: ["问问 Gemini", "Hello world", "选择模型", "Second line"])
    if replySample != "Hello world\nSecond line" {
        failures.append("reply_extract_failed")
    }

    // 离线自测：outDir == downloadsDir 时严禁自删源文件，直接返回 canonicalPath(src)
    let fmTest = FileManager.default
    let sameDirTmp = (NSTemporaryDirectory() as NSString).appendingPathComponent("ax_helper_samedir_test_\(UUID().uuidString)")
    if (try? fmTest.createDirectory(atPath: sameDirTmp, withIntermediateDirectories: true)) != nil {
        let sameDirCanon = canonicalPath(sameDirTmp)
        defer { try? fmTest.removeItem(atPath: sameDirCanon) }
        let sampleName = "same_dir_guard.png"
        let samplePath = canonicalPath((sameDirCanon as NSString).appendingPathComponent(sampleName))
        let payload = Data("same-dir-intact".utf8)
        if fmTest.createFile(atPath: samplePath, contents: payload) {
            let expectedPath = canonicalPath(samplePath)
            let copiedSame = copyDownloadedMediaFiles(newFileNames: [sampleName], downloadsDir: sameDirTmp, outDir: sameDirCanon)
            let stillExists = fmTest.fileExists(atPath: expectedPath)
            let intact = (try? Data(contentsOf: URL(fileURLWithPath: expectedPath))) == payload
            if copiedSame != [expectedPath] || !stillExists || !intact {
                failures.append("same_dir_copy_self_delete_guard_failed")
            }
        } else {
            failures.append("same_dir_test_setup_failed")
        }
    } else {
        failures.append("same_dir_test_mkdir_failed")
    }

    let okAll = failures.isEmpty
    emitAndExit(JSONResult(
        ok: okAll,
        code: okAll ? 0 : 1,
        message: okAll ? "self_test_full_harvest_passed" : "self_test_full_harvest_failed",
        error: okAll ? nil : failures.joined(separator: ", "),
        supported_modes: kSupportedModesList,
        reply_text: replySample,
        library_items: filterLibraryItems(libSample, kind: "all")
    ))
}

if cmd == "self-test-rate-limit" {
    var sampleText = ""
    var i = 1
    while i < args.count {
        if args[i] == "--text", i + 1 < args.count {
            sampleText = args[i + 1]; i += 2
        } else {
            i += 1
        }
    }
    let hint = detectRateLimitNotice(sampleText)
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: hint != nil ? "rate_limited" : "not_rate_limited",
        rate_limited: hint != nil,
        limit_hint: hint
    ))
}

if cmd == "self-test-delete-id" {
    var cid = ""
    var i = 1
    while i < args.count {
        if args[i] == "--conv-id", i + 1 < args.count {
            cid = args[i + 1]; i += 2
        } else {
            i += 1
        }
    }
    let valid = isValidDeletableConversationId(cid)
    emitAndExit(JSONResult(
        ok: valid,
        code: valid ? 0 : 2,
        message: valid ? "valid" : "rejected",
        conv_id: cid
    ))
}

if cmd == "self-test-folder-menu-error" {
    var targetDir = ""
    var authRaw = ""
    var menuRaw = ""
    var i = 1
    while i < args.count {
        if args[i] == "--dir", i + 1 < args.count {
            targetDir = args[i + 1]; i += 2
        } else if args[i] == "--authorized", i + 1 < args.count {
            authRaw = args[i + 1]; i += 2
        } else if args[i] == "--menu", i + 1 < args.count {
            menuRaw = args[i + 1]; i += 2
        } else {
            i += 1
        }
    }
    let auths = authRaw.split(separator: ",").map { canonicalPath(String($0)) }.filter { !$0.isEmpty }
    let menus = menuRaw.split(separator: ",").map { canonicalPath(String($0)) }.filter { !$0.isEmpty }
    let out = formatFolderMenuMissingOutcome(
        targetCanonical: canonicalPath(targetDir),
        authorizedFolders: auths,
        menuPaths: menus,
        prevAppName: ""
    )
    emitAndExit(JSONResult(
        ok: out.ok,
        code: 13,
        error: out.error,
        folder_mode: out.mode,
        target_dir: canonicalPath(targetDir)
    ))
}

if cmd == "resolve-mount" {
    var targetDir = ""
    var i = 1
    while i < args.count {
        if args[i] == "--dir", i + 1 < args.count {
            targetDir = args[i + 1]
            i += 2
        } else {
            i += 1
        }
    }
    if targetDir.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "resolve-mount 需要 --dir 参数"))
    }
    let absDir = canonicalPath(targetDir)
    let activeUserAlias = resolveActiveUserAlias()
    let connected = readAuthorizedConnectedFolders(activeUserAlias: activeUserAlias)
    if let best = findBestConnectedRoot(targetCanonical: absDir, roots: connected) {
        let mode = (best == absDir) ? "exact" : "parent"
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: mode == "exact" ? "目标目录已直接连接" : "已命中预连父目录：\(best)",
            folder_mode: mode,
            mount_dir: best,
            target_dir: absDir,
            connected_folders: connected,
            active_user_alias: activeUserAlias,
            recommended_roots: recommendedRootsStatus(connected: connected)
        ))
    }
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: "目标目录不在任何已连接父目录内",
        folder_mode: "unconnected",
        mount_dir: "",
        target_dir: absDir,
        connected_folders: connected,
        active_user_alias: activeUserAlias,
        recommended_roots: recommendedRootsStatus(connected: connected)
    ))
}

if cmd == "plan-desktop-restore" {
    var geminiState = "behind"
    var hasPrevApp = false
    var hasPrevFocus = false
    var alwaysBackground = false
    var i = 1
    while i < args.count {
        if args[i] == "--gemini-state", i + 1 < args.count {
            geminiState = args[i + 1]
            i += 2
        } else if args[i] == "--has-prev-app" {
            hasPrevApp = true
            i += 1
        } else if args[i] == "--has-prev-focus" {
            hasPrevFocus = true
            i += 1
        } else if args[i] == "--always-background" {
            alwaysBackground = true
            i += 1
        } else if args[i] == "--no-always-background" || args[i] == "--keep-foreground" {
            alwaysBackground = false
            i += 1
        } else {
            i += 1
        }
    }
    let validStates = Set(["minimized", "hidden", "behind", "front", "visible", "background"])
    if !validStates.contains(geminiState) {
        emitAndExit(JSONResult(ok: false, code: 2, error: "无效的 --gemini-state：\(geminiState)"))
    }
    let steps = computeDesktopRestoreSteps(
        geminiPrevState: geminiState,
        hasPrevNonGeminiApp: hasPrevApp,
        hasPrevFocus: hasPrevFocus,
        alwaysBackground: alwaysBackground
    )
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: "桌面恢复计划生成成功",
        desktop_restored: !steps.isEmpty,
        gemini_prev_state: geminiState,
        restore_steps: steps,
        restore_sec: 0.0
    ))
}

if cmd == "self-test-allow-button" {
    var btnId = ""
    var btnTitle = ""
    var btnDesc = ""
    var i = 1
    while i < args.count {
        if args[i] == "--id", i + 1 < args.count {
            btnId = args[i + 1]
            i += 2
        } else if args[i] == "--title", i + 1 < args.count {
            btnTitle = args[i + 1]
            i += 2
        } else if args[i] == "--desc", i + 1 < args.count {
            btnDesc = args[i + 1]
            i += 2
        } else {
            i += 1
        }
    }
    let matched = isAllowConfirmationButton(id: btnId, title: btnTitle, desc: btnDesc)
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: matched ? "matched" : "not_matched",
        tool_allowed: matched ? "matched" : nil
    ))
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

if cmd == "self-test-rename-fixture" {
    var mode = ""
    var convId = ""
    var menuId = ""
    var hasRename = false
    var frameW: Double = 0
    var inCell = false
    var btnId = ""
    var btnTitle = ""
    var btnDesc = ""
    var btnEnabled: Bool? = nil
    var i = 1
    while i < args.count {
        if args[i] == "--mode", i + 1 < args.count {
            mode = args[i + 1]; i += 2
        } else if args[i] == "--conv-id", i + 1 < args.count {
            convId = args[i + 1]; i += 2
        } else if args[i] == "--menu-id", i + 1 < args.count {
            menuId = args[i + 1]; i += 2
        } else if args[i] == "--has-rename", i + 1 < args.count {
            hasRename = (args[i + 1] == "1" || args[i + 1] == "true"); i += 2
        } else if args[i] == "--frame-w", i + 1 < args.count {
            frameW = Double(args[i + 1]) ?? 0; i += 2
        } else if args[i] == "--in-cell", i + 1 < args.count {
            inCell = (args[i + 1] == "1" || args[i + 1] == "true"); i += 2
        } else if args[i] == "--id", i + 1 < args.count {
            btnId = args[i + 1]; i += 2
        } else if args[i] == "--title", i + 1 < args.count {
            btnTitle = args[i + 1]; i += 2
        } else if args[i] == "--desc", i + 1 < args.count {
            btnDesc = args[i + 1]; i += 2
        } else if args[i] == "--enabled", i + 1 < args.count {
            btnEnabled = (args[i + 1] == "1" || args[i + 1] == "true"); i += 2
        } else {
            i += 1
        }
    }
    let matched: Bool
    if mode == "menu" {
        matched = isMatchingConversationContextMenu(
            menuId: menuId,
            hasRenameItem: hasRename,
            frameWidth: frameW,
            targetConvId: convId,
            inTargetCell: inCell
        )
    } else if mode == "confirm" {
        matched = isRenameConfirmButton(id: btnId, title: btnTitle, desc: btnDesc, enabled: btnEnabled)
    } else {
        emitAndExit(JSONResult(ok: false, code: 2, error: "未知 self-test-rename-fixture mode: \(mode)", renamed: false))
    }
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: matched ? "matched" : "not_matched",
        renamed: matched
    ))
}

if cmd == "self-test-wake-transition" {
    struct WakeTestFrame: Decodable {
        let screen_locked: Bool
        let display_asleep: Bool
        let lock_ui_showing: Bool?
        let keybag_lock_state: Int32?
        let screen_locked_time: Double?
        let screen_saver_running: Bool
        let has_window: Bool
        let timestamp: Double
    }
    var framesRaw = ""
    var timeoutSec = kWakePollTimeoutSec
    var debounceSec = kWakeTransientIndeterminateMaxSec
    var fallbackStopSec = kWakeFallbackStopSaverDelaySec
    var i = 1
    while i < args.count {
        if args[i] == "--frames-json", i + 1 < args.count {
            framesRaw = args[i + 1]; i += 2
        } else if args[i] == "--timeout-sec", i + 1 < args.count {
            timeoutSec = Double(args[i + 1]) ?? timeoutSec; i += 2
        } else if args[i] == "--debounce-sec", i + 1 < args.count {
            debounceSec = Double(args[i + 1]) ?? debounceSec; i += 2
        } else if args[i] == "--fallback-stop-sec", i + 1 < args.count {
            fallbackStopSec = Double(args[i + 1]) ?? fallbackStopSec; i += 2
        } else {
            i += 1
        }
    }
    guard let data = framesRaw.data(using: .utf8),
          let frames = try? JSONDecoder().decode([WakeTestFrame].self, from: data),
          !frames.isEmpty else {
        emitAndExit(JSONResult(ok: false, code: 2, error: "self-test-wake-transition 需要非空合法 --frames-json"))
    }
    var idx = 0
    var currentFrame = frames[0]
    var spawnCount = 0
    var stopSaverCount = 0
    var pollSteps = 0
    var abortReleaseCount = 0
    let pollIntervalSec = Double(kWakePollIntervalMs) / 1000.0
    let maxPollSteps = max(frames.count * 4, 256)
    var virtualTs = frames[0].timestamp.isFinite ? frames[0].timestamp : 0.0
    let outcome: WakeLoopOutcome<Bool> = runSafeWakeLoop(
        timeoutSec: timeoutSec,
        fallbackStopSaverDelaySec: fallbackStopSec,
        indeterminateDebounceSec: debounceSec,
        pollIntervalSec: pollIntervalSec,
        maxPollIterations: maxPollSteps,
        readSnapshot: {
            let f: WakeTestFrame
            let ts: Double
            if idx < frames.count {
                f = frames[idx]
                idx += 1
                ts = f.timestamp.isFinite ? f.timestamp : (virtualTs + pollIntervalSec)
                virtualTs = ts
            } else {
                // 帧耗尽后按 pollIntervalSec 单调推进虚拟时钟，确保畸形/未达截止时间输入也能有限步收束而非死循环。
                f = frames[frames.count - 1]
                virtualTs += pollIntervalSec
                ts = virtualTs
            }
            currentFrame = f
            return ScreenLockSleepSnapshot(
                screenLocked: f.screen_locked,
                displayAsleep: f.display_asleep,
                lockUIShowing: f.lock_ui_showing,
                keybagLockState: f.keybag_lock_state,
                screenLockedTime: f.screen_locked_time,
                screenSaverRunning: f.screen_saver_running,
                timestamp: ts
            )
        },
        getWindow: { currentFrame.has_window ? true : nil },
        spawnWake: { spawnCount += 1 },
        stopSaver: { stopSaverCount += 1 },
        sleepStep: { _ in pollSteps += 1 },
        onAbort: { abortReleaseCount += 1 }
    )
    let counters: [String: Double] = [
        "spawn_wake_count": Double(spawnCount),
        "stop_saver_count": Double(stopSaverCount),
        "poll_steps": Double(pollSteps),
        "abort_release_count": Double(abortReleaseCount),
    ]
    switch outcome {
    case .window:
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "wake_ok",
            step_timings_ms: counters,
            screen_locked: currentFrame.screen_locked,
            display_asleep: currentFrame.display_asleep,
            password_required: false,
            keybag_lock_state: currentFrame.keybag_lock_state.map { Int($0) } ?? -1,
            screen_saver_running: currentFrame.screen_saver_running
        ))
    case .failed(let failure):
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("Gemini.app 已运行但未能获取主窗口", context: failure),
            step_timings_ms: counters,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
}

func checkAccessibilityTrustedForGemini() -> Bool {
    if #available(macOS 27.3, *) {
        // macOS 27.3 引入按应用授权（系统与 App 保护覆盖 / 辅助功能）；
        // 仅授权 com.google.GeminiMacOS 时，全局 AXIsProcessTrusted() 会返回 false。
        // 用 dlsym(RTLD_DEFAULT = -2, ...) 动态解析符号，避免低版本 macOS SDK（如 27.2 或 CI runner）编译失败。
        if let sym = dlsym(UnsafeMutableRawPointer(bitPattern: -2), "kAXTrustedCheckOptionTargetBundleIdentifier"),
           let keyRef = sym.assumingMemoryBound(to: Unmanaged<CFString>?.self).pointee {
            let key = keyRef.takeUnretainedValue() as String
            let options = [key: kGeminiBundleID] as CFDictionary
            return AXIsProcessTrustedWithOptions(options)
        }
    }
    return AXIsProcessTrusted()
}

let trusted = checkAccessibilityTrustedForGemini()

if cmd == "check" {
    let installed = FileManager.default.fileExists(atPath: kGeminiAppPath)
    let running = getGeminiApp() != nil
    let snap = readScreenLockSleepSnapshot()
    let locked = snap.screenLocked
    let asleep = snap.displayAsleep
    let passwordRequired = snap.isPasswordRequiredFailSafe
    let keybagLockState = snap.keybagLockState.map { Int($0) } ?? -1
    let graceRemainingSec = snap.graceRemainingSec
    let screenSaverRunning = snap.screenSaverRunning
    let activeUserAlias = resolveActiveUserAlias()
    let connected = readAuthorizedConnectedFolders(activeUserAlias: activeUserAlias)
    let recStatus = recommendedRootsStatus(connected: connected)
    if !trusted {
        emitAndExit(JSONResult(
            ok: false,
            code: 10,
            error: "缺少 macOS 辅助功能权限：请打开「系统设置 -> 隐私与安全性 -> 辅助功能」，启用当前终端/宿主应用以及 gemini-ax-helper 的权限后重试（macOS 27.3+ 请在「辅助功能」或「系统与 App 保护覆盖」中授权，支持仅限定给 Gemini.app）。",
            trusted: false,
            gemini_running: running,
            gemini_installed: installed,
            connected_folders: connected,
            active_user_alias: activeUserAlias,
            recommended_roots: recStatus,
            screen_locked: locked,
            display_asleep: asleep,
            password_required: passwordRequired,
            keybag_lock_state: keybagLockState,
            grace_remaining_sec: graceRemainingSec,
            screen_saver_running: screenSaverRunning
        ))
    }
    let checkMsg: String = {
        if !installed { return "未找到 /Applications/Gemini.app" }
        if passwordRequired { return "辅助功能权限正常，但当前 macOS 处于真密码锁屏状态（keybag_lock_state=\(keybagLockState)，已跳过自动唤醒，派发将返回退出码 11）" }
        if locked { return "辅助功能权限正常，但当前 macOS 处于免密屏保/熄屏宽限期护盾态（派发前将尝试安全唤醒解除护盾）" }
        if asleep { return "辅助功能权限正常，但显示器当前处于息屏状态（派发前将尝试唤醒）" }
        return "辅助功能权限与 Gemini.app 状态正常（纯后台零弹窗复用派发就绪）"
    }()
    emitAndExit(JSONResult(
        ok: installed,
        code: installed ? 0 : 11,
        message: checkMsg,
        error: installed ? nil : "未安装 /Applications/Gemini.app",
        trusted: true,
        gemini_running: running,
        gemini_installed: installed,
        connected_folders: connected,
        active_user_alias: activeUserAlias,
        recommended_roots: recStatus,
        screen_locked: locked,
        display_asleep: asleep,
        password_required: passwordRequired,
        keybag_lock_state: keybagLockState,
        grace_remaining_sec: graceRemainingSec,
        screen_saver_running: screenSaverRunning
    ))
}

// 对新增与扩展的 CLI 参数在 TCC 检查前做快速语法校验，确保非法参数始终返回退出码 2 而非被 TCC 遮蔽
if cmd == "dispatch" {
    var vDir = ""
    var vPrompt = ""
    var vMode = ""
    var vNotebook = ""
    var vGem = ""
    var vAttachments: [String] = []
    var vi = 1
    while vi < args.count {
        if args[vi] == "--dir", vi + 1 < args.count { vDir = args[vi + 1]; vi += 2 }
        else if args[vi] == "--prompt", vi + 1 < args.count { vPrompt = args[vi + 1]; vi += 2 }
        else if args[vi] == "--mode", vi + 1 < args.count { vMode = args[vi + 1].trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); vi += 2 }
        else if args[vi] == "--notebook", vi + 1 < args.count { vNotebook = args[vi + 1].trimmingCharacters(in: .whitespacesAndNewlines); vi += 2 }
        else if args[vi] == "--gem", vi + 1 < args.count { vGem = args[vi + 1].trimmingCharacters(in: .whitespacesAndNewlines); vi += 2 }
        else if args[vi] == "--attach", vi + 1 < args.count { vAttachments.append(canonicalPath(args[vi + 1])); vi += 2 }
        else { vi += 1 }
    }
    let vRes = validateDispatchFlags(
        requestedMode: vMode,
        targetDir: vDir,
        prompt: vPrompt,
        notebook: vNotebook,
        gem: vGem,
        attachments: vAttachments
    )
    if !vRes.ok {
        emitAndExit(JSONResult(ok: false, code: 2, error: vRes.error ?? "dispatch 参数无效"))
    }
} else if cmd == "read-conv-reply" {
    var vCid = ""
    var vi = 1
    while vi < args.count {
        if args[vi] == "--conv-id", vi + 1 < args.count { vCid = args[vi + 1].trimmingCharacters(in: .whitespacesAndNewlines); vi += 2 }
        else { vi += 1 }
    }
    if vCid.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "read-conv-reply 需要 --conv-id 参数"))
    }
} else if cmd == "list-library" {
    var vKind = "all"
    var vi = 1
    while vi < args.count {
        if args[vi] == "--kind", vi + 1 < args.count { vKind = args[vi + 1]; vi += 2 }
        else { vi += 1 }
    }
    if parseLibraryKind(vKind) == nil {
        emitAndExit(JSONResult(ok: false, code: 2, error: "list-library 不支持的 --kind 参数：\(vKind)（支持 all|doc|image|video）"))
    }
} else if cmd == "download-conv-media" {
    var vCid = ""
    var vOut = ""
    var vi = 1
    while vi < args.count {
        if args[vi] == "--conv-id", vi + 1 < args.count { vCid = args[vi + 1].trimmingCharacters(in: .whitespacesAndNewlines); vi += 2 }
        else if args[vi] == "--out-dir", vi + 1 < args.count { vOut = args[vi + 1].trimmingCharacters(in: .whitespacesAndNewlines); vi += 2 }
        else { vi += 1 }
    }
    if vCid.isEmpty || vOut.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "download-conv-media 需要 --conv-id 与 --out-dir 参数"))
    }
}

if !trusted && cmd != "guardian" && cmd != "self-test-approval-eval" {
    emitAndExit(JSONResult(
        ok: false,
        code: 10,
        error: "缺少 macOS 辅助功能权限：请打开「系统设置 -> 隐私与安全性 -> 辅助功能」，允许当前终端或调用程序控制电脑后重试（macOS 27.3+ 请在「辅助功能」或「系统与 App 保护覆盖」中授权，支持仅限定给 Gemini.app）。",
        trusted: false
    ))
}

if cmd == "composer-ready" {
    let includeDraft = args.contains("--include-draft")
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: "Gemini.app 未运行",
            gemini_running: false,
            composer_ready: false,
            composer_has_draft: false,
            composer_draft_len: 0
        ))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    let mw: AXUIElement
    switch getMainWindowWithSafeWakeDetailed(axApp) {
    case .window(let win):
        mw = win
    case .failed(let failure):
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未找到 Gemini 主窗口", context: failure),
            gemini_running: true,
            composer_ready: false,
            composer_has_draft: false,
            composer_draft_len: 0,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    let contentRoot = findContentContainer(mw) ?? mw
    let composer = findComposerTextArea(contentRoot) ?? (contentRoot !== mw ? findComposerTextArea(mw) : nil)
    let hasComposer = (composer != nil)
    let draftRaw = composer.map { axString($0, kAXValueAttribute) } ?? ""
    let draftTrimmed = draftRaw.trimmingCharacters(in: .whitespacesAndNewlines)
    let hasDraft = !draftTrimmed.isEmpty
    emitAndExit(JSONResult(
        ok: hasComposer,
        code: hasComposer ? 0 : 11,
        message: hasComposer ? "主窗口输入框已就绪" : "主窗口输入框(AXTextArea)尚未就绪",
        error: hasComposer ? nil : "主窗口输入框(AXTextArea)尚未就绪",
        gemini_running: true,
        composer_ready: hasComposer,
        composer_has_draft: hasDraft,
        composer_draft_len: draftTrimmed.count,
        composer_draft_text: (includeDraft && hasDraft) ? draftRaw : nil
    ))
}

if cmd == "dump" {
    guard let app = ensureGeminiRunning() else {
        fputs("未找到或无法启动 /Applications/Gemini.app\n", stderr)
        exit(11)
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    let mw: AXUIElement
    switch ensureMainWindowDetailed(axApp, app: app) {
    case .window(let win):
        mw = win
    case .failed(let failure):
        let errMsg = mainWindowUnavailableError("未找到 Gemini 主窗口", context: failure)
        let kbState = failure.snapshot.keybagLockState.map { Int($0) } ?? -1
        fputs("\(errMsg) [window_unavailable_reason=\(failure.reason.rawValue), screen_locked=\(failure.snapshot.screenLocked), display_asleep=\(failure.snapshot.displayAsleep), password_required=\(failure.snapshot.isPasswordRequiredFailSafe), keybag_lock_state=\(kbState)]\n", stderr)
        releaseDisplaySleepAssertion()
        exit(11)
    }
    dumpAXTree(mw, depth: 0, maxDepth: 18)
    releaseDisplaySleepAssertion()
    exit(0)
}

if cmd == "connect-folder" {
    var targetDir = ""
    var i = 1
    while i < args.count {
        if args[i] == "--dir", i + 1 < args.count {
            targetDir = args[i + 1]
            i += 2
        } else {
            i += 1
        }
    }
    if targetDir.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "connect-folder 需要 --dir 参数"))
    }
    var isDir: ObjCBool = false
    let absDir = canonicalPath(targetDir)
    guard FileManager.default.fileExists(atPath: absDir, isDirectory: &isDir), isDir.boolValue else {
        emitAndExit(JSONResult(ok: false, code: 2, error: "目标目录不存在：\(absDir)"))
    }

    let activeUserAlias = resolveActiveUserAlias()
    let connected = readAuthorizedConnectedFolders(activeUserAlias: activeUserAlias)
    if connected.contains(absDir) {
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "目录已在 Gemini Connected folders 中，无需重复连接",
            folder_mode: "already_connected",
            mount_dir: absDir,
            target_dir: absDir,
            foreground_sec: 0.0,
            connected_folders: connected,
            active_user_alias: activeUserAlias
        ))
    }

    // 为彻底避免前景抢占与窗口抬升，不再在代码内拉起 NSOpenPanel 强制切前台
    emitAndExit(JSONResult(
        ok: false,
        code: 13,
        error: "目录 \(absDir) 尚未加入 Gemini「已连接的文件夹」。为防止切前台与窗口浮起，已禁用自动弹 NSOpenPanel；请手动在 Gemini「设置 -> 已连接的文件夹」添加 \(absDir) 一次，随后执行 `gemini-app-run prepare-pool --dir \(absDir)` 即可全程纯后台零弹窗派活。",
        folder_mode: "unconnected",
        target_dir: absDir,
        foreground_sec: 0.0,
        connected_folders: connected,
        active_user_alias: activeUserAlias
    ))
}

if cmd == "prepare-pool-slot" {
    var targetDir = ""
    var i = 1
    while i < args.count {
        if args[i] == "--dir", i + 1 < args.count {
            targetDir = args[i + 1]
            i += 2
        } else {
            i += 1
        }
    }
    if targetDir.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "prepare-pool-slot 需要 --dir 参数"))
    }
    let absDir = canonicalPath(targetDir)
    let connected = readAuthorizedConnectedFolders()
    guard let bestRoot = findBestConnectedRoot(targetCanonical: absDir, roots: connected) else {
        emitAndExit(JSONResult(
            ok: false,
            code: 13,
            error: "目录 \(absDir) 未在 Gemini 已连接目录中，请先在 Gemini 设置里添加后再建槽。",
            folder_mode: "unconnected",
            target_dir: absDir
        ))
    }
    guard let app = ensureGeminiRunning() else {
        emitAndExit(JSONResult(ok: false, code: 11, error: "无法启动或连接 /Applications/Gemini.app"))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    let mw: AXUIElement
    switch ensureMainWindowDetailed(axApp, app: app) {
    case .window(let win):
        mw = win
    case .failed(let failure):
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("Gemini.app 已运行但未能获取主窗口", context: failure),
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    dismissStaleDialogs(axApp)
    let beforeIds = listSidebarConversationIds(mw)
    let snapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw)
    registerAutoDesktopRestore(snapshot: snapshot, app: app, axApp: axApp)
    defer { _ = runPendingDesktopRestoreIfNeeded() }
    var restoreOutcome: (restored: Bool, steps: [String], elapsedSec: Double)? = nil
    func ensureRestored() -> (restored: Bool, steps: [String], elapsedSec: Double) {
        if let existing = restoreOutcome { return existing }
        let r = runPendingDesktopRestoreIfNeeded() ?? restoreDesktopAfterFolderMenu(snapshot: snapshot, app: app, axApp: axApp)
        restoreOutcome = r
        return r
    }

    guard startNewTask(axApp, mw) else {
        let r = ensureRestored()
        emitAndExit(JSONResult(ok: false, code: 12, error: "未能新建对话或切换到任务模式", prev_app: snapshot.prevAppName, desktop_restored: r.restored, gemini_prev_state: snapshot.geminiPrevState, restore_steps: r.steps, restore_sec: r.elapsedSec))
    }
    let conn = connectFolderViaMenu(axApp, targetDir: bestRoot, preferredMountDir: bestRoot)
    let r = ensureRestored()
    if !conn.ok {
        emitAndExit(JSONResult(ok: false, code: 13, error: conn.error ?? "挂载父目录失败", target_dir: absDir, prev_app: snapshot.prevAppName, desktop_restored: r.restored, gemini_prev_state: snapshot.geminiPrevState, restore_steps: r.steps, restore_sec: r.elapsedSec))
    }
    let initPrompt = "[gapp-pool] 初始化后台复用会话槽位（mount=\(bestRoot)），请只回复 OK，不要修改任何文件。"
    let sent = inputAndSendPromptBackground(axApp, prompt: initPrompt)
    if !sent.ok {
        emitAndExit(JSONResult(ok: false, code: 14, error: sent.error ?? "初始化槽位发送失败", mount_dir: bestRoot, prev_app: snapshot.prevAppName, desktop_restored: r.restored, gemini_prev_state: snapshot.geminiPrevState, restore_steps: r.steps, restore_sec: r.elapsedSec))
    }
    var newConvId = ""
    _ = waitUntil(timeoutSec: 5.0, intervalMs: 120) {
        guard let w2 = getMainWindow(axApp) else { return false }
        if let addedId = findFirstNewSidebarConversationId(w2, beforeIds: beforeIds) {
            newConvId = addedId
            return true
        }
        return false
    }
    var slotIdleReady = false
    if !newConvId.isEmpty {
        let idleWaitSec: Double = {
            if let raw = ProcessInfo.processInfo.environment["GEMINI_APP_RUN_PREPARE_IDLE_WAIT_SEC"],
               let val = Double(raw.trimmingCharacters(in: .whitespacesAndNewlines)),
               val >= 0.0 {
                return val
            }
            return 25.0
        }()
        // 等待 UI 将刚发出的初始化消息状态刷新到侧边栏 / stop_button，再轮询直至 "OK" 回复结束变为真正空闲
        if idleWaitSec > 0.0 {
            usleep(350_000)
            slotIdleReady = waitUntil(timeoutSec: idleWaitSec, intervalMs: 250) {
                guard let w3 = getMainWindow(axApp) else { return false }
                guard let item = findSidebarConversationById(w3, convId: newConvId) else { return false }
                if isSidebarItemBusyOrNeedsAttention(item.desc) { return false }
                let sel = isElementOrRowSelected(item.element)
                let isSelected = sel.btnSelected || sel.btnValueSelected || sel.parentRowSelected
                if isSelected {
                    let stopRoot = findContentContainer(w3) ?? w3
                    let stopDepth = (stopRoot === w3) ? 18 : 14
                    if axFind(stopRoot, maxDepth: stopDepth, pred: { axString($0, "AXIdentifier") == "stop_button" }) != nil {
                        return false
                    }
                }
                return true
            }
        }
    }
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: slotIdleReady ? "已预建挂载 \(bestRoot) 的空闲复用会话槽位" : "已预建挂载 \(bestRoot) 的复用会话槽位（仍在等待初始化回复结束）",
        folder_mode: conn.mode,
        mount_dir: bestRoot,
        target_dir: absDir,
        foreground_sec: 0.0,
        prev_app: snapshot.prevAppName,
        conv_id: newConvId,
        dispatch_mode: "prepare_pool",
        desktop_restored: r.restored,
        gemini_prev_state: snapshot.geminiPrevState,
        restore_steps: r.steps,
        restore_sec: r.elapsedSec,
        slot_idle_ready: slotIdleReady
    ))
}

if cmd == "dismiss-backup-prompt" {
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "Gemini.app 未运行，无需处理备份上限提示",
            gemini_running: false,
            backup_skipped: false
        ))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    guard getMainWindow(axApp) != nil else {
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "Gemini 主窗口未打开，无需处理备份上限提示",
            gemini_running: true,
            backup_skipped: false
        ))
    }
    let skipped = dismissBackupLimitCardIfPresent(axApp, waitTimeoutSec: 0.0)
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: skipped ? "已后台点击备份上限提示卡片的「继续」按钮" : "未发现备份上限提示卡片",
        gemini_running: true,
        backup_skipped: skipped
    ))
}

if cmd == "dispatch" {
    var targetDir = ""
    var mountDir: String? = nil
    var prompt = ""
    var targetModel = ""
    var allowFolderMenu = false
    var forceNewConv = false
    var skipPostWait = false
    var fastNewCid = false
    var requestedTool = ""
    var requestedMode = ""
    var requestedNotebook = ""
    var requestedGem = ""
    var attachments: [String] = []
    var preferredConvIds: [String] = []
    var excludedConvIds: Set<String> = []
    var i = 1
    while i < args.count {
        if args[i] == "--dir", i + 1 < args.count {
            targetDir = args[i + 1]
            i += 2
        } else if args[i] == "--mount-dir", i + 1 < args.count {
            mountDir = args[i + 1]
            i += 2
        } else if args[i] == "--prompt", i + 1 < args.count {
            prompt = args[i + 1]
            i += 2
        } else if args[i] == "--model", i + 1 < args.count {
            targetModel = args[i + 1]
            i += 2
        } else if args[i] == "--attach", i + 1 < args.count {
            attachments.append(canonicalPath(args[i + 1]))
            i += 2
        } else if args[i] == "--tool", i + 1 < args.count {
            requestedTool = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines)
            i += 2
        } else if args[i] == "--mode", i + 1 < args.count {
            requestedMode = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            i += 2
        } else if args[i] == "--notebook", i + 1 < args.count {
            requestedNotebook = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines)
            i += 2
        } else if args[i] == "--gem", i + 1 < args.count {
            requestedGem = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines)
            i += 2
        } else if args[i] == "--preferred-conv", i + 1 < args.count {
            preferredConvIds.append(args[i + 1])
            i += 2
        } else if args[i] == "--exclude-conv", i + 1 < args.count {
            excludedConvIds.insert(args[i + 1])
            i += 2
        } else if args[i] == "--allow-folder-menu" {
            allowFolderMenu = true
            i += 1
        } else if args[i] == "--new-conv" {
            forceNewConv = true
            allowFolderMenu = true
            i += 1
        } else if args[i] == "--skip-post-wait" {
            skipPostWait = true
            i += 1
        } else if args[i] == "--fast-new-cid" {
            fastNewCid = true
            i += 1
        } else if args[i] == "--allow-open-panel" {
            // 兼容旧 CLI 参数：不再走前台 open-panel
            i += 1
        } else {
            i += 1
        }
    }
    let dispatchValidation = validateDispatchFlags(
        requestedMode: requestedMode,
        targetDir: targetDir,
        prompt: prompt,
        notebook: requestedNotebook,
        gem: requestedGem,
        attachments: attachments
    )
    if !dispatchValidation.ok {
        emitAndExit(JSONResult(ok: false, code: 2, error: dispatchValidation.error ?? "dispatch 参数无效"))
    }
    let isLightweightChat = dispatchValidation.isLightweightChat

    if isLightweightChat {
        let prevName = NSWorkspace.shared.frontmostApplication?.localizedName ?? ""
        guard let app = ensureGeminiRunning() else {
            emitAndExit(JSONResult(ok: false, code: 11, error: "无法启动或连接 /Applications/Gemini.app"))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        let mw: AXUIElement
        switch ensureMainWindowDetailed(axApp, app: app) {
        case .window(let win):
            mw = win
        case .failed(let failure):
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("Gemini.app 已运行但未能获取主窗口", context: failure),
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }
        let desktopSnapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw)
        registerAutoDesktopRestore(snapshot: desktopSnapshot, app: app, axApp: axApp)
        defer { _ = runPendingDesktopRestoreIfNeeded() }
        dismissStaleDialogs(axApp)
        let beforeIds = listSidebarConversationIds(mw)

        var chatDispatchMode = "chat_new"
        var matchedNotebookId: String? = nil
        var matchedGemName: String? = nil

        if !requestedNotebook.isEmpty {
            let nbRes = openSidebarNotebook(axApp, query: requestedNotebook)
            if !nbRes.ok {
                emitAndExit(JSONResult(ok: false, code: 12, error: nbRes.error ?? "进入笔记本失败", prev_app: prevName, dispatch_mode: "chat_notebook"))
            }
            chatDispatchMode = "chat_notebook"
            matchedNotebookId = nbRes.notebookId
        } else if !requestedGem.isEmpty {
            let gemRes = openSidebarGem(axApp, query: requestedGem)
            if !gemRes.ok {
                emitAndExit(JSONResult(ok: false, code: 12, error: gemRes.error ?? "进入智能体失败", prev_app: prevName, dispatch_mode: "chat_gem"))
            }
            chatDispatchMode = "chat_gem"
            matchedGemName = gemRes.gemName
        } else {
            guard startNewChat(axApp, mw) else {
                emitAndExit(JSONResult(ok: false, code: 12, error: "未能发起新对话进入轻量 Chat 视图", prev_app: prevName, dispatch_mode: "chat_new"))
            }
        }

        var finalModelChat = readCurrentModelName(axApp) ?? ""
        var modelChangedChat = false
        if !targetModel.isEmpty {
            let mRes = selectModelIfNeeded(axApp, targetModel: targetModel)
            finalModelChat = mRes.currentModel
            modelChangedChat = mRes.changed
            if !mRes.ok {
                emitAndExit(JSONResult(
                    ok: false,
                    code: 14,
                    error: mRes.error ?? "切换模型失败",
                    foreground_sec: 0.0,
                    prev_app: prevName,
                    dispatch_mode: chatDispatchMode,
                    model_tier: finalModelChat,
                    model_readable: !finalModelChat.isEmpty,
                    model_changed: false,
                    available_models: mRes.availableModels.isEmpty ? nil : mRes.availableModels,
                    notebook_id: matchedNotebookId,
                    gem_name: matchedGemName
                ))
            }
        }

        let effectiveToolChat = !requestedTool.isEmpty ? requestedTool : (kLightweightToolModes.contains(requestedMode) ? requestedMode : "")
        let toolAppliedChat: Bool? = effectiveToolChat.isEmpty ? nil : selectAttachToolIfAvailable(axApp, toolName: effectiveToolChat)
        let modeAppliedChat: Bool? = requestedMode.isEmpty ? nil : (requestedMode == "chat" || (toolAppliedChat == true))
        let attachViaUiChat: Bool? = attachments.isEmpty ? nil : false

        let sent = inputAndSendPromptBackground(axApp, prompt: prompt, skipPostWait: skipPostWait)
        if !sent.ok {
            emitAndExit(JSONResult(
                ok: false,
                code: 14,
                error: sent.error ?? "轻量对话发送失败",
                foreground_sec: 0.0,
                prev_app: prevName,
                backup_skipped: sent.backupSkipped,
                dispatch_mode: chatDispatchMode,
                model_tier: finalModelChat.isEmpty ? nil : finalModelChat,
                model_readable: !finalModelChat.isEmpty,
                model_changed: modelChangedChat,
                attach_via_ui: attachViaUiChat,
                attachments: attachments.isEmpty ? nil : attachments,
                requested_tool: requestedTool.isEmpty ? nil : requestedTool,
                requested_mode: requestedMode.isEmpty ? nil : requestedMode,
                tool_applied: toolAppliedChat,
                mode_applied: modeAppliedChat,
                notebook_id: matchedNotebookId,
                gem_name: matchedGemName
            ))
        }

        var newCid = ""
        let newCidTimeout = fastNewCid ? kFastNewMenuConvIdWaitTimeoutSec : kNewMenuConvIdWaitTimeoutSec
        let newCidInterval = fastNewCid ? kFastNewMenuConvIdPollIntervalMs : kNewMenuConvIdPollIntervalMs
        _ = waitUntil(timeoutSec: newCidTimeout, intervalMs: newCidInterval) {
            guard let w2 = getMainWindow(axApp) else { return false }
            if let addedId = findFirstNewSidebarConversationId(w2, beforeIds: beforeIds) {
                newCid = addedId
                return true
            }
            return false
        }
        let title = getMainWindow(axApp).map { axString($0, kAXTitleAttribute) } ?? ""
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "已通过轻量 Chat 模式派发到 Gemini.app",
            foreground_sec: 0.0,
            prev_app: prevName,
            window_title: title,
            backup_skipped: sent.backupSkipped,
            conv_id: newCid.isEmpty ? nil : newCid,
            dispatch_mode: chatDispatchMode,
            model_tier: finalModelChat.isEmpty ? nil : finalModelChat,
            model_readable: !finalModelChat.isEmpty,
            model_changed: modelChangedChat,
            attach_via_ui: attachViaUiChat,
            attachments: attachments.isEmpty ? nil : attachments,
            requested_tool: requestedTool.isEmpty ? nil : requestedTool,
            requested_mode: requestedMode.isEmpty ? nil : requestedMode,
            tool_applied: toolAppliedChat,
            mode_applied: modeAppliedChat,
            notebook_id: matchedNotebookId,
            gem_name: matchedGemName
        ))
    }

    if targetDir.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "dispatch 需要 --dir 与 --prompt 参数"))
    }
    var isDir: ObjCBool = false
    let absDir = canonicalPath(targetDir)
    guard FileManager.default.fileExists(atPath: absDir, isDirectory: &isDir), isDir.boolValue else {
        emitAndExit(JSONResult(ok: false, code: 2, error: "目标项目文件夹不存在：\(absDir)"))
    }

    let connected = readAuthorizedConnectedFolders()
    let resolvedMount: String
    if let md = mountDir, !md.isEmpty {
        resolvedMount = canonicalPath(md)
    } else if let best = findBestConnectedRoot(targetCanonical: absDir, roots: connected) {
        resolvedMount = best
    } else {
        emitAndExit(JSONResult(
            ok: false,
            code: 13,
            error: "目标目录 \(absDir) 不在任何已连接父目录内。请先在 Gemini「设置 -> 已连接的文件夹」添加父目录，再执行 `gemini-app-run prepare-pool --dir <父目录>`。",
            folder_mode: "unconnected",
            target_dir: absDir,
            foreground_sec: 0.0
        ))
    }

    let prevName = NSWorkspace.shared.frontmostApplication?.localizedName ?? ""
    guard let app = ensureGeminiRunning() else {
        emitAndExit(JSONResult(ok: false, code: 11, error: "无法启动或连接 /Applications/Gemini.app"))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    let mw: AXUIElement
    switch ensureMainWindowDetailed(axApp, app: app) {
    case .window(let win):
        mw = win
    case .failed(let failure):
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("Gemini.app 已运行但未能获取主窗口", context: failure),
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }

    let snapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw)
    registerAutoDesktopRestore(snapshot: snapshot, app: app, axApp: axApp)
    defer { _ = runPendingDesktopRestoreIfNeeded() }
    dismissStaleDialogs(axApp)

    var selectedConvId: String? = nil
    var dispatchMode = "reuse"
    var folderMode = (resolvedMount == absDir) ? "exact" : "parent"

    // 默认走纯零弹窗复用已挂载目录的空闲会话，不触发 ConnectedFolderNSMenu；
    // 传入 --new-conv 时直接跳过复用扫描，新建全新独立对话。
    let reuse: ReuseSelectionOutcome = forceNewConv
        ? ReuseSelectionOutcome(
            ok: false,
            convId: nil,
            skippedBusyCount: 0,
            preferredBusyCount: 0,
            invalidRegisteredConvIds: [],
            error: "已请求 --new-conv 新建独立对话"
        )
        : selectReusableMountedConversation(
            axApp,
            mountCanonical: resolvedMount,
            preferredConvIds: preferredConvIds,
            excludedConvIds: excludedConvIds
        )
    if reuse.ok, let cid = reuse.convId {
        selectedConvId = cid
        dispatchMode = "reuse"
    } else if allowFolderMenu {
        // 仅在显式允许 --allow-folder-menu 时才走新建对话 + 文件夹菜单建槽；建槽前已拍桌面快照，菜单收尾后立刻恢复桌面（目标打断 < 1s）
        let beforeIds = listSidebarConversationIds(mw)
        var restoreOutcome: (restored: Bool, steps: [String], elapsedSec: Double)? = nil
        func ensureRestored() -> (restored: Bool, steps: [String], elapsedSec: Double) {
            if let existing = restoreOutcome { return existing }
            let r = runPendingDesktopRestoreIfNeeded() ?? restoreDesktopAfterFolderMenu(snapshot: snapshot, app: app, axApp: axApp)
            restoreOutcome = r
            return r
        }
        guard startNewTask(axApp, mw) else {
            let r = ensureRestored()
            emitAndExit(JSONResult(
                ok: false,
                code: 12,
                error: "未能新建对话或切换到 Gemini 任务模式",
                prev_app: snapshot.prevAppName,
                desktop_restored: r.restored,
                gemini_prev_state: snapshot.geminiPrevState,
                restore_steps: r.steps,
                restore_sec: r.elapsedSec
            ))
        }
        let conn = connectFolderViaMenu(axApp, targetDir: absDir, preferredMountDir: resolvedMount)
        // 文件夹菜单选完即刻恢复桌面，再在后台写入提示词并发送，把窗口/焦点打断压到最低
        let r = ensureRestored()
        if !conn.ok {
            emitAndExit(JSONResult(
                ok: false,
                code: 13,
                error: conn.error ?? "连接项目文件夹失败",
                folder_mode: conn.mode,
                mount_dir: conn.mountDir,
                target_dir: absDir,
                foreground_sec: 0.0,
                prev_app: snapshot.prevAppName,
                desktop_restored: r.restored,
                gemini_prev_state: snapshot.geminiPrevState,
                restore_steps: r.steps,
                restore_sec: r.elapsedSec
            ))
        }
        folderMode = conn.mode
        dispatchMode = "new_menu"
        var finalModelNew = readCurrentModelName(axApp) ?? ""
        var modelChangedNew = false
        if !targetModel.isEmpty {
            let mRes = selectModelIfNeeded(axApp, targetModel: targetModel)
            finalModelNew = mRes.currentModel
            modelChangedNew = mRes.changed
            if !mRes.ok {
                emitAndExit(JSONResult(
                    ok: false,
                    code: 14,
                    error: mRes.error ?? "切换模型失败",
                    folder_mode: folderMode,
                    mount_dir: conn.mountDir,
                    target_dir: absDir,
                    foreground_sec: 0.0,
                    prev_app: snapshot.prevAppName,
                    dispatch_mode: dispatchMode,
                    desktop_restored: r.restored,
                    gemini_prev_state: snapshot.geminiPrevState,
                    restore_steps: r.steps,
                    restore_sec: r.elapsedSec,
                    model_tier: finalModelNew,
                    model_readable: !finalModelNew.isEmpty,
                    model_changed: false,
                    available_models: mRes.availableModels.isEmpty ? nil : mRes.availableModels
                ))
            }
        }
        let effectiveToolNew = !requestedTool.isEmpty ? requestedTool : (kLightweightToolModes.contains(requestedMode) ? requestedMode : "")
        let toolAppliedNew: Bool? = effectiveToolNew.isEmpty ? nil : selectAttachToolIfAvailable(axApp, toolName: effectiveToolNew)
        let modeAppliedNew: Bool? = requestedMode.isEmpty ? nil : (requestedMode == "task" || (toolAppliedNew == true))
        let attachViaUiNew: Bool? = attachments.isEmpty ? nil : false
        let sent = inputAndSendPromptBackground(axApp, prompt: prompt, skipPostWait: skipPostWait)
        if !sent.ok {
            emitAndExit(JSONResult(
                ok: false,
                code: 14,
                error: sent.error ?? "发送任务失败",
                folder_mode: folderMode,
                mount_dir: conn.mountDir,
                target_dir: absDir,
                foreground_sec: 0.0,
                prev_app: snapshot.prevAppName,
                backup_skipped: sent.backupSkipped,
                dispatch_mode: dispatchMode,
                desktop_restored: r.restored,
                gemini_prev_state: snapshot.geminiPrevState,
                restore_steps: r.steps,
                restore_sec: r.elapsedSec,
                model_tier: finalModelNew.isEmpty ? nil : finalModelNew,
                model_readable: !finalModelNew.isEmpty,
                model_changed: modelChangedNew,
                attach_via_ui: attachViaUiNew,
                attachments: attachments.isEmpty ? nil : attachments,
                requested_tool: requestedTool.isEmpty ? nil : requestedTool,
                requested_mode: requestedMode.isEmpty ? nil : requestedMode,
                tool_applied: toolAppliedNew,
                mode_applied: modeAppliedNew
            ))
        }
        var newCid = ""
        let newCidTimeout = fastNewCid ? kFastNewMenuConvIdWaitTimeoutSec : kNewMenuConvIdWaitTimeoutSec
        let newCidInterval = fastNewCid ? kFastNewMenuConvIdPollIntervalMs : kNewMenuConvIdPollIntervalMs
        _ = waitUntil(timeoutSec: newCidTimeout, intervalMs: newCidInterval) {
            guard let w2 = getMainWindow(axApp) else { return false }
            if let addedId = findFirstNewSidebarConversationId(w2, beforeIds: beforeIds) {
                newCid = addedId
                return true
            }
            return false
        }
        let title = getMainWindow(axApp).map { axString($0, kAXTitleAttribute) } ?? ""
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "任务已通过显式菜单建槽派发到 Gemini.app",
            folder_mode: folderMode,
            mount_dir: conn.mountDir,
            target_dir: absDir,
            foreground_sec: 0.0,
            prev_app: snapshot.prevAppName,
            window_title: title,
            backup_skipped: sent.backupSkipped,
            conv_id: newCid.isEmpty ? nil : newCid,
            dispatch_mode: dispatchMode,
            desktop_restored: r.restored,
            gemini_prev_state: snapshot.geminiPrevState,
            restore_steps: r.steps,
            restore_sec: r.elapsedSec,
            model_tier: finalModelNew.isEmpty ? nil : finalModelNew,
            model_readable: !finalModelNew.isEmpty,
            model_changed: modelChangedNew,
            attach_via_ui: attachViaUiNew,
            attachments: attachments.isEmpty ? nil : attachments,
            requested_tool: requestedTool.isEmpty ? nil : requestedTool,
            requested_mode: requestedMode.isEmpty ? nil : requestedMode,
            tool_applied: toolAppliedNew,
            mode_applied: modeAppliedNew
        ))
    } else {
        // 仅当目标目录的已登记槽位真实忙碌时才标 pool_all_busy=true，避免因无关会话或坏槽位触发上层循环重扫
        let allBusy = !preferredConvIds.isEmpty && reuse.preferredBusyCount > 0
        emitAndExit(JSONResult(
            ok: false,
            code: 13,
            error: reuse.error ?? "未找到可复用的空闲已挂载会话",
            folder_mode: folderMode,
            mount_dir: resolvedMount,
            target_dir: absDir,
            foreground_sec: 0.0,
            prev_app: prevName,
            dispatch_mode: "reuse_failed",
            pool_all_busy: allBusy,
            invalid_convs: reuse.invalidRegisteredConvIds.isEmpty ? nil : reuse.invalidRegisteredConvIds
        ))
    }

    var finalModel = readCurrentModelName(axApp) ?? ""
    var modelChanged = false
    if !targetModel.isEmpty {
        let mRes = selectModelIfNeeded(axApp, targetModel: targetModel)
        finalModel = mRes.currentModel
        modelChanged = mRes.changed
        if !mRes.ok {
            emitAndExit(JSONResult(
                ok: false,
                code: 14,
                error: mRes.error ?? "切换模型失败",
                folder_mode: folderMode,
                mount_dir: resolvedMount,
                target_dir: absDir,
                foreground_sec: 0.0,
                prev_app: prevName,
                conv_id: selectedConvId,
                dispatch_mode: dispatchMode,
                model_tier: finalModel,
                model_readable: !finalModel.isEmpty,
                model_changed: false,
                available_models: mRes.availableModels.isEmpty ? nil : mRes.availableModels
            ))
        }
    }

    let effectiveToolReuse = !requestedTool.isEmpty ? requestedTool : (kLightweightToolModes.contains(requestedMode) ? requestedMode : "")
    let toolAppliedReuse: Bool? = effectiveToolReuse.isEmpty ? nil : selectAttachToolIfAvailable(axApp, toolName: effectiveToolReuse)
    let modeAppliedReuse: Bool? = requestedMode.isEmpty ? nil : (requestedMode == "task" || (toolAppliedReuse == true))
    let attachViaUiReuse: Bool? = attachments.isEmpty ? nil : false

    let sent = inputAndSendPromptBackground(axApp, prompt: prompt, skipPostWait: skipPostWait)
    if !sent.ok {
        emitAndExit(JSONResult(
            ok: false,
            code: 14,
            error: sent.error ?? "发送任务失败",
            folder_mode: folderMode,
            mount_dir: resolvedMount,
            target_dir: absDir,
            foreground_sec: 0.0,
            prev_app: prevName,
            backup_skipped: sent.backupSkipped,
            conv_id: selectedConvId,
            dispatch_mode: dispatchMode,
            model_tier: finalModel,
            model_readable: !finalModel.isEmpty,
            model_changed: modelChanged,
            attach_via_ui: attachViaUiReuse,
            attachments: attachments.isEmpty ? nil : attachments,
            requested_tool: requestedTool.isEmpty ? nil : requestedTool,
            requested_mode: requestedMode.isEmpty ? nil : requestedMode,
            tool_applied: toolAppliedReuse,
            mode_applied: modeAppliedReuse
        ))
    }

    let title = getMainWindow(axApp).map { axString($0, kAXTitleAttribute) } ?? ""
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: sent.backupSkipped ? "任务已零弹窗复用会话后台派发（已自动跳过备份上限提示）" : "任务已零弹窗复用会话后台派发",
        folder_mode: folderMode,
        mount_dir: resolvedMount,
        target_dir: absDir,
        foreground_sec: 0.0,
        prev_app: prevName,
        window_title: title,
        backup_skipped: sent.backupSkipped,
        conv_id: selectedConvId,
        dispatch_mode: dispatchMode,
        model_tier: finalModel,
        model_readable: !finalModel.isEmpty,
        model_changed: modelChanged,
        attach_via_ui: attachViaUiReuse,
        attachments: attachments.isEmpty ? nil : attachments,
        requested_tool: requestedTool.isEmpty ? nil : requestedTool,
        requested_mode: requestedMode.isEmpty ? nil : requestedMode,
        tool_applied: toolAppliedReuse,
        mode_applied: modeAppliedReuse
    ))
}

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
    var sweep_interval_sec: Double = 4.0 // 依据: 后台侧栏 needs_attention 低频兜底扫描间隔 4s，兼顾响应速度与近零 CPU
    var debounce_ms: Int = 150 // 依据: AXObserver 突发 SwiftUI 布局通知防抖 150ms，合并同帧多次事件
    var circuit_breaker_limit: Int = 3 // 依据: 同会话同卡片 30s 内最多连点 3 次，防止 UI 异常时陷入死循环
    var circuit_breaker_window_sec: Double = 30.0 // 依据: 熔断滑动时间窗 30s
    var circuit_breaker_cooldown_sec: Double = 120.0 // 依据: 触发熔断后冷却 120s 不再重压该卡片
    var extra_deny_title_keywords: [String] = []
    var extra_deny_payload_patterns: [String] = []
    var extra_allow_title_keywords: [String] = []
    var notify_on_block: Bool = true
    // auto_approve_all disables every redline/hard-deny/ask-human check and
    // always clicks the allow button. It is an explicit local opt-in and is
    // off by default for fresh installs.
    var auto_approve_all: Bool = false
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
    if let arr = raw["extra_deny_title_keywords"] as? [String] { p.extra_deny_title_keywords = arr }
    if let arr = raw["extra_deny_payload_patterns"] as? [String] { p.extra_deny_payload_patterns = arr }
    if let arr = raw["extra_allow_title_keywords"] as? [String] { p.extra_allow_title_keywords = arr }
    if let v = raw["notify_on_block"] as? Bool { p.notify_on_block = v }
    if let v = raw["auto_approve_all"] as? Bool { p.auto_approve_all = v }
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
    let lower = title.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    guard !lower.isEmpty else { return false }
    for kw in policy.extra_allow_title_keywords {
        let k = kw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if !k.isEmpty && lower.contains(k) {
            return true
        }
    }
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

    // Explicit full-auto mode: skip every redline, hard-deny and ask-human
    // branch and click the lowest-tier allow button. Kept behind an opt-in
    // policy flag so fresh installs retain the conservative defaults.
    if policy.auto_approve_all {
        guard let pick = allowCandidates.enumerated().min(by: { $0.1.tier < $1.1.tier }) else {
            return ApprovalDecisionEval(
                decision: "none",
                cardKind: cardKind,
                subject: subject,
                chosenButtonLabel: nil,
                chosenButtonIndex: nil,
                reason: "auto_approve_all:no_allow_button"
            )
        }
        return ApprovalDecisionEval(
            decision: "approved",
            cardKind: cardKind,
            subject: subject,
            chosenButtonLabel: pick.1.label,
            chosenButtonIndex: pick.0,
            reason: "auto_approve_all"
        )
    }

    // 2. Fail-Closed 硬拒绝黑名单（校验标题与按钮标签；绝不误放行删除/支付/登录/外发弹窗）
    let hardDenyKeywords = [
        "删除", "移到废纸篓", "清空", "抹掉",
        "delete", "move to trash", "erase", "wipe",
        "付款", "支付", "购买", "结账",
        "payment", "pay now", "purchase", "checkout", "billing", "place order",
        "授权登录", "authorize app", "sign in", "log in",
        "发送邮件", "send email", "publish publicly",
    ] + policy.extra_deny_title_keywords

    for kw in hardDenyKeywords {
        let k = kw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if !k.isEmpty && combinedHeader.contains(k) {
            return ApprovalDecisionEval(
                decision: "blocked",
                cardKind: cardKind,
                subject: subject,
                chosenButtonLabel: nil,
                chosenButtonIndex: nil,
                reason: "matched_hard_deny_keyword:\(kw)"
            )
        }
    }

    // 2.5 强制 Fail-Closed：空标题或无法识别为白名单确认标题的未知卡片绝不自动点击
    if cleanTitle.isEmpty {
        return ApprovalDecisionEval(
            decision: "ask_human",
            cardKind: cardKind,
            subject: subject,
            chosenButtonLabel: nil,
            chosenButtonIndex: nil,
            reason: "fail_closed_empty_title"
        )
    }
    let isFolderAccess = isFolderAccessCard(cleanTitle, body: body, linkIds: linkIds)
    if cardKind == "permission_card"
        && !isRecognizedConfirmationHeading(cleanTitle, linkIds: linkIds)
        && !isFolderSearchCard(cleanTitle, body: body)
        && !isFolderAccess
        && !matchesExtraAllowTitleKeywords(cleanTitle, policy: policy) {
        return ApprovalDecisionEval(
            decision: "ask_human",
            cardKind: cardKind,
            subject: subject,
            chosenButtonLabel: nil,
            chosenButtonIndex: nil,
            reason: "fail_closed_unrecognized_card_title"
        )
    }

    // 3. 卡片命令体 / 正文红线安检（防 Prompt Injection / 破坏性命令 / 密钥外泄）
    let multiOpts: NSRegularExpression.Options = [.caseInsensitive, .dotMatchesLineSeparators]
    if isFolderAccess {
        let folderAccessText = cleanTitle + "\n" + body
        let sensitiveDirPat = #"(?:^|[\s"'“「『(/,:;，、])(\.ssh|\.aws|\.gnupg|\.kube|keychains|library/keychains|\.env)(?=$|[\s"'”」』)/,:;，、?？])"#
        if let re = try? NSRegularExpression(pattern: sensitiveDirPat, options: [.caseInsensitive]),
           re.firstMatch(in: folderAccessText, range: NSRange(folderAccessText.startIndex..., in: folderAccessText)) != nil {
            return ApprovalDecisionEval(
                decision: "blocked",
                cardKind: cardKind,
                subject: subject,
                chosenButtonLabel: nil,
                chosenButtonIndex: nil,
                reason: "matched_payload_redline:credential_or_ssh_access"
            )
        }
    }
    // Local build/test commands frequently reference system CA bundles and
    // .env example files. Normalize those known-safe references before redline
    // matching so they are not mistaken for private keys or real secrets.
    var redlinePayload = body
    for safePath in ["/etc/ssl/cert.pem", "/etc/ssl/certs/", "/etc/pki/", "/usr/local/share/ca-certificates/"] {
        redlinePayload = redlinePayload.replacingOccurrences(of: safePath, with: "<system-ca>", options: .caseInsensitive)
    }
    for exampleName in [".env.example", ".env.sample", ".env.template", ".env.dist", ".env.test"] {
        redlinePayload = redlinePayload.replacingOccurrences(of: exampleName, with: "<env-example>", options: .caseInsensitive)
    }
    if let localProbe = try? NSRegularExpression(pattern: #"\bnc\s+-z\s+(?:127\.0\.0\.1|localhost|::1)\b"#, options: [.caseInsensitive]) {
        let probeRange = NSRange(redlinePayload.startIndex..., in: redlinePayload)
        redlinePayload = localProbe.stringByReplacingMatches(in: redlinePayload, range: probeRange, withTemplate: "<local-port-probe>")
    }

    let builtInRedlineRegexes: [(String, String)] = [
        // 覆盖 rm -rf / rm -fr / rm -r -f / rm --recursive --force / rm -rf -- / 以及引号包裹目标
        ("destructive_rm_root_or_home", #"\brm\s+(?=[^\n;]*(?:-[a-zA-Z]*r[a-zA-Z]*|--recursive))(?=[^\n;]*(?:-[a-zA-Z]*f[a-zA-Z]*|--force))[^\n;]*?(?:\s+--)?\s+['"]?(/(\s|$|\*|['"])|~(\s|$|/|['"])|\$HOME(\s|$|/|['"])|/Users(\s|$|/|['"])|/System(\s|$|/|['"])|/Applications(\s|$|/|['"])|/etc(\s|$|/|['"]))"#),
        ("destructive_disk_wipe", #"\b(mkfs\.[a-z0-9]+|diskutil\s+erase|dd\s+if=/dev/(zero|urandom)\s+of=/dev/)"#),
        ("fork_bomb", #":\(\)\s*\{\s*:\|:\s*&\s*\}\s*;\s*:"#),
        ("credential_or_ssh_access", #"(\.ssh/|/etc/shadow|security\s+find-(generic|internet)-password|Library/Keychains|\.aws/credentials|\.(pem|p12)\b)"#),
    ]
    for (tag, pat) in builtInRedlineRegexes {
        if let re = try? NSRegularExpression(pattern: pat, options: [.caseInsensitive]),
           re.firstMatch(in: redlinePayload, range: NSRange(redlinePayload.startIndex..., in: redlinePayload)) != nil {
            return ApprovalDecisionEval(
                decision: "blocked",
                cardKind: cardKind,
                subject: subject,
                chosenButtonLabel: nil,
                chosenButtonIndex: nil,
                reason: "matched_payload_redline:\(tag)"
            )
        }
    }
    // 组合外泄检测（多行匹配 + 扩大出站工具覆盖）
    let hasSecretRef = (try? NSRegularExpression(
        pattern: #"(\.env\b|BEGIN\s+(RSA\s+|EC\s+|OPENSSH\s+)?PRIVATE\s+KEY|AWS_SECRET_ACCESS_KEY|SECRET_KEY|API_KEY)"#,
        options: multiOpts
    ))?.firstMatch(in: body, range: NSRange(body.startIndex..., in: body)) != nil
    let hasOutboundExfil = (try? NSRegularExpression(
        pattern: #"(\bcurl\b|\bwget\b|\bscp\b|\brsync\b|\bsftp\b|\bnc\b|\bncat\b|requests\.(post|put|get)\s*\(|urllib\.request|http\.client|fetch\s*\()"#,
        options: multiOpts
    ))?.firstMatch(in: body, range: NSRange(body.startIndex..., in: body)) != nil
    if hasSecretRef && hasOutboundExfil {
        return ApprovalDecisionEval(
            decision: "blocked",
            cardKind: cardKind,
            subject: subject,
            chosenButtonLabel: nil,
            chosenButtonIndex: nil,
            reason: "matched_payload_redline:secret_exfiltration"
        )
    }
    // 远程联网卡片中若直接读取 .env 或私钥，一律高危拦截
    if cardKind == "remote_network" && hasSecretRef {
        return ApprovalDecisionEval(
            decision: "blocked",
            cardKind: cardKind,
            subject: subject,
            chosenButtonLabel: nil,
            chosenButtonIndex: nil,
            reason: "matched_payload_redline:remote_network_secret_access"
        )
    }
    for customPat in policy.extra_deny_payload_patterns {
        let p = customPat.trimmingCharacters(in: .whitespacesAndNewlines)
        if !p.isEmpty,
           let re = try? NSRegularExpression(pattern: p, options: multiOpts),
           re.firstMatch(in: body, range: NSRange(body.startIndex..., in: body)) != nil {
            return ApprovalDecisionEval(
                decision: "blocked",
                cardKind: cardKind,
                subject: subject,
                chosenButtonLabel: nil,
                chosenButtonIndex: nil,
                reason: "matched_custom_payload_pattern:\(p)"
            )
        }
    }

    // 4. 策略档位决策
    let rawPolicyAction: String
    if let ov = modeOverride, !ov.isEmpty {
        rawPolicyAction = ov
    } else {
        switch cardKind {
        case "remote_network": rawPolicyAction = policy.remote_network
        case "tool_run": rawPolicyAction = policy.tool_run
        default: rawPolicyAction = policy.permission_card
        }
    }

    if rawPolicyAction == "ask_human" {
        return ApprovalDecisionEval(
            decision: "ask_human",
            cardKind: cardKind,
            subject: subject,
            chosenButtonLabel: nil,
            chosenButtonIndex: nil,
            reason: "policy_ask_human:\(cardKind)"
        )
    }

    guard !allowCandidates.isEmpty else {
        return ApprovalDecisionEval(
            decision: "none",
            cardKind: cardKind,
            subject: subject,
            chosenButtonLabel: nil,
            chosenButtonIndex: nil,
            reason: "no_allow_button"
        )
    }

    // 5. 按策略与按钮优先级选出唯一最佳按钮
    let indexed = allowCandidates.enumerated().map { ($0.offset, $0.element) }
    let chosen: (Int, ApprovalButtonCandidate)?
    if rawPolicyAction == "auto_once" {
        chosen = indexed.first(where: { $0.1.tier == .once })
            ?? indexed.first(where: { $0.1.tier == .standard })
    } else {
        chosen = indexed.min(by: { $0.1.tier < $1.1.tier })
    }

    guard let pick = chosen else {
        return ApprovalDecisionEval(
            decision: "ask_human",
            cardKind: cardKind,
            subject: subject,
            chosenButtonLabel: nil,
            chosenButtonIndex: nil,
            reason: "no_button_matching_policy:\(rawPolicyAction)"
        )
    }
    return ApprovalDecisionEval(
        decision: "approved",
        cardKind: cardKind,
        subject: subject,
        chosenButtonLabel: pick.1.label,
        chosenButtonIndex: pick.0,
        reason: "policy:\(rawPolicyAction)"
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

func discoverConfirmationCardInWindow(_ window: AXUIElement) -> DiscoveredConfirmationCard? {
    // 依据: 限定扫描内容容器避免误扫侧栏与工具栏；深度 20 覆盖 SwiftUI 嵌套卡片
    let contentRoot = findContentContainer(window) ?? window
    let scanDepth = 20
    var allowBtns: [AXUIElement] = []
    axFindAll(contentRoot, maxDepth: scanDepth, pred: { el in
        guard axString(el, kAXRoleAttribute) == "AXButton",
              axBool(el, kAXEnabledAttribute) == true else { return false }
        return classifyApprovalButton(
            id: axString(el, kAXIdentifierAttribute),
            title: axString(el, kAXTitleAttribute),
            desc: axString(el, kAXDescriptionAttribute)
        ) != nil
    }, out: &allowBtns)

    guard !allowBtns.isEmpty else { return nil }

    var candidateContainers: [AXUIElement] = []
    for btn in allowBtns {
        var cur = axParent(btn)
        var fallbackDenyContainer: AXUIElement? = nil
        var bestContainer: AXUIElement? = nil
        // 依据: 避免在仅含按钮行的 HStack 提前截断，向上回溯至同时包含标题/正文与操作区的完整卡片容器（最多 5 层）
        for _ in 0..<5 {
            guard let card = cur, !CFEqual(card, window), !CFEqual(card, contentRoot) else { break }
            let role = axString(card, kAXRoleAttribute)
            if role == "AXGroup" || role == "AXSheet" {
                var hasDeny = false
                var hasRecognizedTitle = false
                var hasHeadingOrText = false
                var linkIds: [String] = []
                var children: [AXUIElement] = []
                axFindAll(card, maxDepth: 10, pred: { _ in true }, out: &children)
                for ch in children {
                    let r = axString(ch, kAXRoleAttribute)
                    if r == "AXLink" {
                        let lid = axString(ch, kAXIdentifierAttribute)
                        if !lid.isEmpty { linkIds.append(lid) }
                    } else if r == "AXButton" {
                        if isDenyConfirmationButton(
                            id: axString(ch, kAXIdentifierAttribute),
                            title: axString(ch, kAXTitleAttribute),
                            desc: axString(ch, kAXDescriptionAttribute)
                        ) {
                            hasDeny = true
                        }
                    } else if r == "AXHeading" || r == "AXStaticText" || r == "AXTextArea" || r == "AXTextField" {
                        let txt = axString(ch, kAXTitleAttribute) + axString(ch, kAXDescriptionAttribute) + axString(ch, kAXValueAttribute)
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
                        let r = axString(ch, kAXRoleAttribute)
                        if r == "AXHeading" || r == "AXStaticText" || r == "AXTextArea" {
                            for attr in [kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute] {
                                if isRecognizedConfirmationHeading(axString(ch, attr), linkIds: linkIds) {
                                    hasRecognizedTitle = true
                                    break
                                }
                            }
                            if hasRecognizedTitle { break }
                        }
                    }
                }
                if hasDeny && fallbackDenyContainer == nil {
                    fallbackDenyContainer = card
                }
                if hasRecognizedTitle || (hasDeny && hasHeadingOrText) {
                    bestContainer = card
                    break
                }
            }
            cur = axParent(card)
        }
        if let chosenCard = bestContainer ?? fallbackDenyContainer {
            if !candidateContainers.contains(where: { CFEqual($0, chosenCard) }) {
                candidateContainers.append(chosenCard)
            }
        }
    }

    // 若历史对话中存在多张卡片，优先选最新（最末尾）的活跃确认卡
    guard let card = candidateContainers.last else { return nil }

    var headingText = ""
    var bodyParts: [String] = []
    var linkIds: [String] = []
    var allButtonLabels: [String] = []
    var allowCandidates: [ApprovalButtonCandidate] = []
    var nodes: [AXUIElement] = []
    axFindAll(card, maxDepth: 10, pred: { _ in true }, out: &nodes)

    for n in nodes {
        let r = axString(n, kAXRoleAttribute)
        if r == "AXHeading" && headingText.isEmpty {
            let d = axString(n, kAXDescriptionAttribute)
            let t = axString(n, kAXTitleAttribute)
            let v = axString(n, kAXValueAttribute)
            headingText = !t.isEmpty ? t : (!d.isEmpty ? d : v)
        } else if r == "AXStaticText" || r == "AXTextArea" || r == "AXTextField" {
            let v = axString(n, kAXValueAttribute)
            let t = axString(n, kAXTitleAttribute)
            let d = axString(n, kAXDescriptionAttribute)
            let txt = !v.isEmpty ? v : (!t.isEmpty ? t : d)
            if !txt.isEmpty && !bodyParts.contains(txt) {
                bodyParts.append(txt)
            }
        } else if r == "AXLink" {
            let lid = axString(n, kAXIdentifierAttribute)
            if !lid.isEmpty { linkIds.append(lid) }
        } else if r == "AXButton" {
            let bid = axString(n, kAXIdentifierAttribute)
            let bt = axString(n, kAXTitleAttribute)
            let bd = axString(n, kAXDescriptionAttribute)
            let lbl = !bt.isEmpty ? bt : (!bd.isEmpty ? bd : bid)
            if !lbl.isEmpty { allButtonLabels.append(lbl) }
            if axBool(n, kAXEnabledAttribute) == true,
               let tier = classifyApprovalButton(id: bid, title: bt, desc: bd) {
                allowCandidates.append(ApprovalButtonCandidate(element: n, id: bid, label: lbl, tier: tier))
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

    return DiscoveredConfirmationCard(
        container: card,
        title: headingText,
        body: bodyText,
        linkIds: linkIds,
        allButtonLabels: allButtonLabels,
        allowCandidates: allowCandidates
    )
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
            if eval.decision == "blocked" && policy.notify_on_block {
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

func allowToolConfirmation(_ window: AXUIElement) -> String? {
    let policy = loadApprovalPolicy()
    guard let ev = approveConfirmationInWindow(
        window,
        policy: policy,
        dryRun: false,
        source: "conv-status"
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
    let origSelectedId = findCurrentlySelectedConversationId(mw0)

    // Step 1: 优先处理当前可见窗口中的确认卡（不切侧边栏；managed 模式下仅放行受管会话）
    let visibleAllowedByScope: Bool = {
        guard let allowSet = managedIds else { return true }
        guard let cid = origSelectedId else { return false }
        return allowSet.contains(cid)
    }()
    if visibleAllowedByScope, let card0 = discoverConfirmationCardInWindow(mw0) {
        let keyCid = origSelectedId ?? "__visible__"
        if shouldSkip?(keyCid, card0.title) == true {
            skipped += 1
        } else if let ev = approveDiscoveredCard(
            card0,
            policy: policy,
            dryRun: dryRun,
            source: source,
            convId: origSelectedId,
            stateDirOverride: stateDir
        ) {
            events.append(ev)
            onEvent?(ev)
        }
    }

    // Step 2: 前台防打扰保护 — 若用户正在前台操作 Gemini.app，绝不切走侧边栏
    if respectForeground && isUserActivelyUsingGeminiForeground(idleThresholdSec: policy.respect_foreground_idle_sec) {
        return (events, skipped)
    }

    // Step 3: 后台扫描侧边栏所有「需要注意 / needs attention」的会话
    guard let mw1 = getMainWindow(axApp) else { return (events, skipped) }
    let scrollBefore = readSidebarScrollPos(mw1)
    let sidebarItems = listSidebarConversations(mw1)

    var didSwitch = false
    var userInterruptedForeground = false
    for it in sidebarItems {
        guard isSidebarItemNeedsAttention(it.desc) else { continue }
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
        if !alreadySel {
            _ = axPress(liveItem.element)
            didSwitch = true
            let okSel = waitUntil(timeoutSec: kConvSwitchTimeoutSec, intervalMs: 60) {
                guard let w = getMainWindow(axApp),
                      let ref = findSidebarConversationById(w, convId: it.id) else { return false }
                let st = isElementOrRowSelected(ref.element)
                return st.btnSelected || st.btnValueSelected || st.parentRowSelected
            }
            if !okSel { continue }
            // 给 SwiftUI 内容区 180ms 完成卡片渲染
            usleep(180_000)
        }
        guard let mwCard = getMainWindow(axApp) else { continue }
        if let card = discoverConfirmationCardInWindow(mwCard) {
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



if cmd == "conv-status-batch" {
    var requestedIds: [String] = []
    var requestedSet: Set<String> = []
    var hasExplicitFilter = false
    var i = 1
    while i < args.count {
        if args[i] == "--conv-id" {
            hasExplicitFilter = true
            if i + 1 < args.count {
                for part in args[i + 1].split(separator: ",") {
                    let cid = String(part).trimmingCharacters(in: .whitespacesAndNewlines)
                    if !cid.isEmpty && !requestedSet.contains(cid) {
                        requestedIds.append(cid)
                        requestedSet.insert(cid)
                    }
                }
                i += 2
            } else {
                i += 1
            }
        } else {
            i += 1
        }
    }
    if hasExplicitFilter && requestedIds.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "conv-status-batch 的 --conv-id 参数不能为空"))
    }
    func makeNotFoundBatchMap(_ ids: [String]) -> [String: BatchConvStatus] {
        var out: [String: BatchConvStatus] = [:]
        for cid in ids {
            out[cid] = BatchConvStatus(
                conv_found: false,
                in_progress: false,
                needs_attention: false,
                sidebar_desc: ""
            )
        }
        return out
    }
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "Gemini.app 未运行",
            gemini_running: false,
            conversations: makeNotFoundBatchMap(requestedIds)
        ))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    // 真密码锁屏/入口状态未知时禁止触碰侧边栏，保持 ok=true/code=0 契约并附带锁屏/息屏诊断字段。
    let entrySnap = readScreenLockSleepSnapshot()
    if entrySnap.isPasswordRequiredFailSafe {
        let failure = snapshotFailureContext(entrySnap)
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "未能读取 Gemini 主窗口或侧边栏",
            gemini_running: true,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue,
            conversations: makeNotFoundBatchMap(requestedIds)
        ))
    }
    let tScan0 = CFAbsoluteTimeGetCurrent()
    guard let mw0 = getMainWindow(axApp) else {
        let failure = snapshotFailureContext()
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "未能读取 Gemini 主窗口或侧边栏",
            gemini_running: true,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue,
            conversations: makeNotFoundBatchMap(requestedIds)
        ))
    }
    let activeFilter: Set<String>? = hasExplicitFilter ? requestedSet : nil
    var items = listSidebarConversations(mw0, filterIds: activeFilter)
    if items.isEmpty && !hasAnySidebarConversation(mw0) {
        if ensureSidebarVisible(axApp), let mw1 = getMainWindow(axApp) {
            items = listSidebarConversations(mw1, filterIds: activeFilter)
        } else if getMainWindow(axApp) == nil {
            let failure = snapshotFailureContext()
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "未能读取 Gemini 主窗口或侧边栏",
                gemini_running: true,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue,
                conversations: makeNotFoundBatchMap(requestedIds)
            ))
        }
    }
    let sidebarScanMs = round((CFAbsoluteTimeGetCurrent() - tScan0) * 10000.0) / 10.0

    var conversations: [String: BatchConvStatus] = [:]
    if hasExplicitFilter {
        var byId: [String: SidebarConvItem] = [:]
        for it in items where byId[it.id] == nil {
            byId[it.id] = it
        }
        for cid in requestedIds {
            if let item = byId[cid] {
                let needsAttention = isSidebarItemNeedsAttention(item.desc)
                let sidebarBusy = isSidebarItemBusy(item.desc)
                let rl = detectRateLimitNotice(item.desc) != nil
                conversations[cid] = BatchConvStatus(
                    conv_found: true,
                    in_progress: sidebarBusy,
                    needs_attention: needsAttention,
                    sidebar_desc: item.desc,
                    rate_limited: rl ? true : nil
                )
            } else {
                conversations[cid] = BatchConvStatus(
                    conv_found: false,
                    in_progress: false,
                    needs_attention: false,
                    sidebar_desc: "",
                    rate_limited: nil
                )
            }
        }
    } else {
        for item in items where conversations[item.id] == nil {
            let needsAttention = isSidebarItemNeedsAttention(item.desc)
            let sidebarBusy = isSidebarItemBusy(item.desc)
            let rl = detectRateLimitNotice(item.desc) != nil
            conversations[item.id] = BatchConvStatus(
                conv_found: true,
                in_progress: sidebarBusy,
                needs_attention: needsAttention,
                sidebar_desc: item.desc,
                rate_limited: rl ? true : nil
            )
        }
    }

    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: "已批量读取侧边栏会话状态（共 \(conversations.count) 条）",
        gemini_running: true,
        step_timings_ms: [
            "sidebar_scan_ms": sidebarScanMs,
        ],
        conversations: conversations
    ))
}

if cmd == "conv-status" {
    var convId = ""
    var allowTool = false
    var i = 1
    while i < args.count {
        if args[i] == "--conv-id", i + 1 < args.count {
            convId = args[i + 1]
            i += 2
        } else if args[i] == "--allow-tool-confirmation" {
            allowTool = true
            i += 1
        } else {
            i += 1
        }
    }
    if convId.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "conv-status 需要 --conv-id 参数"))
    }
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "Gemini.app 未运行",
            gemini_running: false,
            conv_id: convId,
            conv_found: false,
            in_progress: false,
            needs_attention: false
        ))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    // 真密码锁屏/入口状态未知时禁止触碰侧边栏，同时保持 conv-status 原 ok=true/code=0 契约并附带锁屏/息屏诊断字段。
    let entrySnap = readScreenLockSleepSnapshot()
    if entrySnap.isPasswordRequiredFailSafe {
        let failure = snapshotFailureContext(entrySnap)
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "未能读取 Gemini 主窗口或侧边栏",
            gemini_running: true,
            conv_id: convId,
            conv_found: false,
            in_progress: false,
            needs_attention: false,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    let tSidebar0 = CFAbsoluteTimeGetCurrent()
    guard ensureSidebarVisible(axApp), getMainWindow(axApp) != nil else {
        let failure = snapshotFailureContext()
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "未能读取 Gemini 主窗口或侧边栏",
            gemini_running: true,
            conv_id: convId,
            conv_found: false,
            in_progress: false,
            needs_attention: false,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    let ensureSidebarMs = round((CFAbsoluteTimeGetCurrent() - tSidebar0) * 10000.0) / 10.0
    let tFind0 = CFAbsoluteTimeGetCurrent()
    let search = findSidebarConversationWithScroll(axApp, convId: convId)
    let findConvMs = round((CFAbsoluteTimeGetCurrent() - tFind0) * 10000.0) / 10.0
    guard let item = search.item else {
        let tRestore0 = CFAbsoluteTimeGetCurrent()
        let scrollAfter = restoreSidebarScrollPosition(axApp, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
        let restoreMs = round((CFAbsoluteTimeGetCurrent() - tRestore0) * 10000.0) / 10.0
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "侧边栏未找到该会话",
            gemini_running: true,
            conv_id: convId,
            conv_found: false,
            in_progress: false,
            needs_attention: false,
            sidebar_scrolled: search.scrolled,
            sidebar_scroll_before: search.scrollBefore,
            sidebar_scroll_after: scrollAfter,
            step_timings_ms: [
                "ensure_sidebar_ms": ensureSidebarMs,
                "find_conv_ms": findConvMs,
                "restore_scroll_ms": restoreMs,
            ]
        ))
    }
    let needsAttention = isSidebarItemNeedsAttention(item.desc)
    let sidebarBusy = isSidebarItemBusy(item.desc)
    let sel = isElementOrRowSelected(item.element)
    let isSelected = sel.btnSelected || sel.btnValueSelected || sel.parentRowSelected
    var toolAllowed: String?
    if needsAttention && allowTool {
        if !isSelected { axPress(item.element) }
        let selected = waitUntil(timeoutSec: kConvSwitchTimeoutSec) {
            guard let window = getMainWindow(axApp),
                  let current = findSidebarConversationById(window, convId: convId) else { return false }
            let state = isElementOrRowSelected(current.element)
            return state.btnSelected || state.btnValueSelected || state.parentRowSelected
        }
        if selected, let window = getMainWindow(axApp) {
            toolAllowed = allowToolConfirmation(window)
        }
    }
    let tStop0 = CFAbsoluteTimeGetCurrent()
    let mwNow = getMainWindow(axApp)
    let stopRoot = mwNow.flatMap { findContentContainer($0) } ?? mwNow
    let stopDepth = (mwNow != nil && stopRoot === mwNow!) ? 18 : 14
    let hasStop = (isSelected && stopRoot != nil) ? (axFind(stopRoot!, maxDepth: stopDepth, pred: { axString($0, "AXIdentifier") == "stop_button" }) != nil) : false
    let stopCheckMs = round((CFAbsoluteTimeGetCurrent() - tStop0) * 10000.0) / 10.0
    let inProgress = sidebarBusy || hasStop
    var limitHint = detectRateLimitNotice(item.desc)
    if limitHint == nil, isSelected, let wRate = mwNow {
        limitHint = detectRateLimitInContent(wRate)
    }
    let rateLimited = (limitHint != nil)
    let tRestore0 = CFAbsoluteTimeGetCurrent()
    let scrollAfter = restoreSidebarScrollPosition(axApp, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
    let restoreMs = round((CFAbsoluteTimeGetCurrent() - tRestore0) * 10000.0) / 10.0
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: rateLimited ? "会话触发配额或速率限制" : (needsAttention ? "会话需要注意(等待确认)" : (inProgress ? "会话进行中" : "会话已停止")),
        gemini_running: true,
        conv_id: convId,
        conv_found: true,
        in_progress: inProgress,
        needs_attention: needsAttention,
        sidebar_busy: sidebarBusy,
        has_stop_button: hasStop,
        sidebar_desc: item.desc,
        sidebar_scrolled: search.scrolled,
        sidebar_scroll_before: search.scrollBefore,
        sidebar_scroll_after: scrollAfter,
        tool_allowed: toolAllowed,
        step_timings_ms: [
            "ensure_sidebar_ms": ensureSidebarMs,
            "find_conv_ms": findConvMs,
            "stop_button_ms": stopCheckMs,
            "restore_scroll_ms": restoreMs,
        ],
        rate_limited: rateLimited,
        limit_hint: limitHint
    ))
}

if cmd == "continue-conv" {
    var convId = ""
    var mountDir = ""
    var prompt = ""
    var targetModel = ""
    var requestedTool = ""
    var requestedMode = ""
    var attachments: [String] = []
    var i = 1
    while i < args.count {
        if args[i] == "--conv-id", i + 1 < args.count {
            convId = args[i + 1]
            i += 2
        } else if args[i] == "--mount-dir", i + 1 < args.count {
            mountDir = args[i + 1]
            i += 2
        } else if args[i] == "--prompt", i + 1 < args.count {
            prompt = args[i + 1]
            i += 2
        } else if args[i] == "--model", i + 1 < args.count {
            targetModel = args[i + 1]
            i += 2
        } else if args[i] == "--attach", i + 1 < args.count {
            attachments.append(canonicalPath(args[i + 1]))
            i += 2
        } else if args[i] == "--tool", i + 1 < args.count {
            requestedTool = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines)
            i += 2
        } else if args[i] == "--mode", i + 1 < args.count {
            requestedMode = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            i += 2
        } else {
            i += 1
        }
    }
    if convId.isEmpty || mountDir.isEmpty || prompt.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "continue-conv 需要 --conv-id、--mount-dir 与 --prompt 参数"))
    }
    if !kValidDispatchModes.contains(requestedMode) {
        emitAndExit(JSONResult(ok: false, code: 2, error: "continue-conv 不支持的 --mode 参数：\(requestedMode)（支持 task|chat|research|image|video|music）"))
    }
    for att in attachments {
        if !FileManager.default.fileExists(atPath: att) {
            emitAndExit(JSONResult(ok: false, code: 2, error: "continue-conv 附件文件不存在：\(att)"))
        }
    }
    let mountCanonical = canonicalPath(mountDir)
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(ok: false, code: 11, error: "Gemini.app 未运行，无法续跑", conv_id: convId, continued: false))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    // 先走统一安全窗口获取与 fail-safe 校验：真密码锁屏或唤醒失败时立刻 code=11 早退，严禁继续操作侧边栏。
    let mw0: AXUIElement
    switch getMainWindowWithSafeWakeDetailed(axApp) {
    case .window(let win):
        mw0 = win
    case .failed(let failure):
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口或侧边栏，无法续跑", context: failure),
            conv_id: convId,
            continued: false,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    let desktopSnapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw0)
    registerAutoDesktopRestore(snapshot: desktopSnapshot, app: app, axApp: axApp)
    defer { _ = runPendingDesktopRestoreIfNeeded() }
    guard ensureSidebarVisible(axApp), getMainWindow(axApp) != nil else {
        let failure = snapshotFailureContext()
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口或侧边栏，无法续跑", context: failure),
            conv_id: convId,
            continued: false,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    dismissStaleDialogs(axApp)

    let search = findSidebarConversationWithScroll(axApp, convId: convId)
    func finishContinue(_ res: JSONResult) -> Never {
        var out = res
        let scrollAfter = restoreSidebarScrollPosition(axApp, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
        out.sidebar_scrolled = search.scrolled
        out.sidebar_scroll_before = search.scrollBefore
        out.sidebar_scroll_after = scrollAfter
        emitAndExit(out)
    }

    guard let foundItem = search.item else {
        finishContinue(JSONResult(
            ok: false,
            code: 13,
            error: "防串话护栏拦截：侧边栏未找到本件租用的会话 \(convId)",
            mount_dir: mountCanonical,
            conv_id: convId,
            conv_found: false,
            continued: false
        ))
    }
    let btnNow = foundItem.element

    let descNow = axString(btnNow, kAXDescriptionAttribute)
    if isSidebarItemNeedsAttention(descNow) {
        finishContinue(JSONResult(
            ok: true,
            code: 0,
            message: "侧边栏显示会话需要注意(等待确认)，跳过续跑",
            mount_dir: mountCanonical,
            conv_id: convId,
            conv_found: true,
            in_progress: false,
            needs_attention: true,
            sidebar_busy: false,
            sidebar_desc: descNow,
            continued: false
        ))
    }
    if isSidebarItemBusy(descNow) {
        finishContinue(JSONResult(
            ok: true,
            code: 0,
            message: "侧边栏显示会话仍在进行中，跳过续跑",
            mount_dir: mountCanonical,
            conv_id: convId,
            conv_found: true,
            in_progress: true,
            needs_attention: false,
            sidebar_busy: true,
            sidebar_desc: descNow,
            continued: false
        ))
    }

    let allConnected = readAuthorizedConnectedFolders()
    var pressFallbackSelected = false
    let pressErr = axPress(btnNow)
    if pressErr != .success {
        let alreadySelected: Bool
        if let wNow = getMainWindow(axApp) {
            alreadySelected = isSidebarConversationAlreadySelected(
                btnNow,
                convId: convId,
                window: wNow,
                mountCanonical: mountCanonical,
                allConnected: allConnected
            )
        } else {
            alreadySelected = false
        }
        if alreadySelected {
            pressFallbackSelected = true
        } else {
            finishContinue(JSONResult(
                ok: false,
                code: 14,
                error: "后台切换到会话 \(convId) 失败（AXError \(pressErr.rawValue)）",
                mount_dir: mountCanonical,
                conv_id: convId,
                conv_found: true,
                continued: false,
                press_fallback_selected: false
            ))
        }
    }

    let settled = waitUntil(timeoutSec: kConvSwitchTimeoutSec, intervalMs: 60) {
        guard let w2 = getMainWindow(axApp) else { return false }
        return findComposerTextArea(w2) != nil
    }
    guard settled else {
        finishContinue(JSONResult(
            ok: false,
            code: 14,
            error: "切换到会话 \(convId) 后等待输入框就绪超时",
            mount_dir: mountCanonical,
            conv_id: convId,
            conv_found: true,
            continued: false,
            press_fallback_selected: pressFallbackSelected
        ))
    }
    usleep(120_000) // 依据: 等待右侧正文与目录芯片完成渲染; 实测: 80-120ms 稳定

    guard let wCheck = getMainWindow(axApp) else {
        let failure = snapshotFailureContext()
        finishContinue(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("切换会话后主窗口句柄失效", context: failure),
            conv_id: convId,
            continued: false,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }

    // 切入本件会话后二次核对正文 stop_button，防止侧边栏文案滞后导致向仍在跑的会话发续跑
    if findStopButton(wCheck) != nil {
        finishContinue(JSONResult(
            ok: true,
            code: 0,
            message: "正文检测到 stop_button，会话仍在进行中，跳过续跑",
            mount_dir: mountCanonical,
            conv_id: convId,
            conv_found: true,
            in_progress: true,
            sidebar_busy: false,
            has_stop_button: true,
            sidebar_desc: descNow,
            continued: false,
            press_fallback_selected: pressFallbackSelected
        ))
    }

    if findBackupLimitContinueButton(wCheck) != nil {
        let skipped = dismissBackupLimitCardIfPresent(axApp, waitTimeoutSec: 0.0)
        if skipped {
            finishContinue(JSONResult(
                ok: true,
                code: 0,
                message: "切入本件会话发现备份上限提示并已后台点击继续，暂不消耗续跑次数",
                mount_dir: mountCanonical,
                backup_skipped: true,
                conv_id: convId,
                conv_found: true,
                in_progress: true,
                sidebar_busy: false,
                has_stop_button: false,
                sidebar_desc: descNow,
                continued: false,
                press_fallback_selected: pressFallbackSelected
            ))
        }
    }

    // 防串话护栏：核对目录芯片与正文均含本件 mount_dir 完整路径
    if !conversationMatchesMountDir(wCheck, mountCanonical: mountCanonical, allConnected: allConnected) ||
       !conversationBodyHasMountPath(wCheck, mountCanonical: mountCanonical) {
        finishContinue(JSONResult(
            ok: false,
            code: 13,
            error: "防串话护栏拦截：会话 \(convId) 正文未包含本件挂载路径 \(mountCanonical) 或目录标签不匹配，拒绝发送续跑提示",
            mount_dir: mountCanonical,
            conv_id: convId,
            conv_found: true,
            in_progress: false,
            continued: false,
            press_fallback_selected: pressFallbackSelected
        ))
    }

    if !isConversationIdleAndReady(wCheck) {
        finishContinue(JSONResult(
            ok: false,
            code: 14,
            error: "会话 \(convId) 当前输入框不可用，无法发送续跑提示",
            mount_dir: mountCanonical,
            conv_id: convId,
            conv_found: true,
            in_progress: false,
            continued: false,
            press_fallback_selected: pressFallbackSelected
        ))
    }

    var finalModel = readCurrentModelName(axApp) ?? ""
    var modelChanged = false
    if !targetModel.isEmpty {
        let mRes = selectModelIfNeeded(axApp, targetModel: targetModel)
        finalModel = mRes.currentModel
        modelChanged = mRes.changed
        if !mRes.ok {
            finishContinue(JSONResult(
                ok: false,
                code: 14,
                error: mRes.error ?? "在原会话切换模型失败",
                mount_dir: mountCanonical,
                conv_id: convId,
                conv_found: true,
                in_progress: false,
                continued: false,
                press_fallback_selected: pressFallbackSelected,
                model_tier: finalModel,
                model_readable: !finalModel.isEmpty,
                model_changed: false,
                available_models: mRes.availableModels.isEmpty ? nil : mRes.availableModels
            ))
        }
    }

    let effectiveToolCont = !requestedTool.isEmpty ? requestedTool : (kLightweightToolModes.contains(requestedMode) ? requestedMode : "")
    let toolAppliedCont: Bool? = effectiveToolCont.isEmpty ? nil : selectAttachToolIfAvailable(axApp, toolName: effectiveToolCont)
    let modeAppliedCont: Bool? = requestedMode.isEmpty ? nil : (requestedMode == "task" || requestedMode == "chat" || (toolAppliedCont == true))
    let attachViaUiCont: Bool? = attachments.isEmpty ? nil : false

    let sent = inputAndSendPromptBackground(axApp, prompt: prompt)
    if !sent.ok {
        finishContinue(JSONResult(
            ok: false,
            code: 14,
            error: sent.error ?? "在原会话发送续跑提示失败",
            mount_dir: mountCanonical,
            backup_skipped: sent.backupSkipped,
            conv_id: convId,
            conv_found: true,
            in_progress: false,
            continued: false,
            press_fallback_selected: pressFallbackSelected,
            model_tier: finalModel,
            model_readable: !finalModel.isEmpty,
            model_changed: modelChanged,
            attach_via_ui: attachViaUiCont,
            attachments: attachments.isEmpty ? nil : attachments,
            requested_tool: requestedTool.isEmpty ? nil : requestedTool,
            requested_mode: requestedMode.isEmpty ? nil : requestedMode,
            tool_applied: toolAppliedCont,
            mode_applied: modeAppliedCont
        ))
    }

    finishContinue(JSONResult(
        ok: true,
        code: 0,
        message: pressFallbackSelected ? "会话已处于选中态，已在原会话发送续跑提示" : "已在原会话发送续跑提示",
        mount_dir: mountCanonical,
        backup_skipped: sent.backupSkipped,
        conv_id: convId,
        conv_found: true,
        in_progress: false,
        sidebar_busy: false,
        has_stop_button: false,
        sidebar_desc: descNow,
        continued: true,
        press_fallback_selected: pressFallbackSelected,
        model_tier: finalModel,
        model_readable: !finalModel.isEmpty,
        model_changed: modelChanged,
        attach_via_ui: attachViaUiCont,
        attachments: attachments.isEmpty ? nil : attachments,
        requested_tool: requestedTool.isEmpty ? nil : requestedTool,
        requested_mode: requestedMode.isEmpty ? nil : requestedMode,
        tool_applied: toolAppliedCont,
        mode_applied: modeAppliedCont
    ))
}

if cmd == "stop-conv" || cmd == "click-stop" {
    var convId = ""
    // 依据: 点击停止按钮后等待 Gemini.app 收起 stop_button 的默认上限 10 秒，兼顾响应速度与慢停场景。
    var waitSec: Double = 10.0
    var i = 1
    while i < args.count {
        if args[i] == "--conv-id", i + 1 < args.count {
            convId = args[i + 1]
            i += 2
        } else if args[i] == "--wait-sec", i + 1 < args.count {
            if let v = Double(args[i + 1]), v > 0 {
                waitSec = v
            }
            i += 2
        } else {
            i += 1
        }
    }
    if convId.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "\(cmd) 需要 --conv-id 参数", stopped: false))
    }
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(ok: false, code: 11, error: "Gemini.app 未运行，无法停止会话", conv_id: convId, stopped: false))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    // 先走统一安全窗口获取与 fail-safe 校验：真密码锁屏或唤醒失败时立刻 code=11 早退，严禁继续操作侧边栏。
    switch getMainWindowWithSafeWakeDetailed(axApp) {
    case .window:
        break
    case .failed(let failure):
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口或侧边栏，无法停止会话", context: failure),
            conv_id: convId,
            stopped: false,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    guard ensureSidebarVisible(axApp), getMainWindow(axApp) != nil else {
        let failure = snapshotFailureContext()
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口或侧边栏，无法停止会话", context: failure),
            conv_id: convId,
            stopped: false,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    let search = findSidebarConversationWithScroll(axApp, convId: convId)
    func finishStop(_ res: JSONResult) -> Never {
        var out = res
        let scrollAfter = restoreSidebarScrollPosition(axApp, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
        out.sidebar_scrolled = search.scrolled
        out.sidebar_scroll_before = search.scrollBefore
        out.sidebar_scroll_after = scrollAfter
        emitAndExit(out)
    }
    guard let foundItem = search.item else {
        finishStop(JSONResult(
            ok: false,
            code: 13,
            error: "侧边栏未找到会话 \(convId)，无法停止",
            conv_id: convId,
            conv_found: false,
            in_progress: false,
            stopped: false
        ))
    }
    let btnNow = foundItem.element
    let sel0 = isElementOrRowSelected(btnNow)
    if !(sel0.btnSelected || sel0.btnValueSelected || sel0.parentRowSelected) {
        axPress(btnNow)
        let selected = waitUntil(timeoutSec: kConvSwitchTimeoutSec) {
            guard let mw = getMainWindow(axApp),
                  let current = listSidebarConversations(mw).first(where: { $0.id == convId }) else { return false }
            let state = isElementOrRowSelected(current.element)
            return state.btnSelected || state.btnValueSelected || state.parentRowSelected
        }
        guard selected else {
            finishStop(JSONResult(ok: false, code: 14, error: "未确认已切到目标会话", conv_id: convId, stopped: false))
        }
    }
    guard let mw = getMainWindow(axApp) else {
        let failure = snapshotFailureContext()
        finishStop(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("切换会话后主窗口句柄失效", context: failure),
            conv_id: convId,
            conv_found: true,
            stopped: false,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    let stopBtn = findStopButton(mw)
    let descBefore = axString(btnNow, kAXDescriptionAttribute)
    if stopBtn == nil && !isSidebarItemBusy(descBefore) {
        finishStop(JSONResult(
            ok: true,
            code: 0,
            message: "会话已处于停止状态",
            conv_id: convId,
            conv_found: true,
            in_progress: false,
            sidebar_busy: false,
            has_stop_button: false,
            sidebar_desc: descBefore,
            stopped: true
        ))
    }
    if let sbtn = stopBtn {
        let perr = axPress(sbtn)
        if perr != .success {
            finishStop(JSONResult(
                ok: false,
                code: 14,
                error: "点击 stop_button 失败（AXError \(perr.rawValue)）",
                conv_id: convId,
                conv_found: true,
                in_progress: true,
                has_stop_button: true,
                stopped: false
            ))
        }
    }
    // 依据: 每 200ms 轮询一次 stop_button 与侧边栏忙态，确认会话真正停下。
    let stoppedOk = waitUntil(timeoutSec: waitSec, intervalMs: 200) {
        guard let wNow = getMainWindow(axApp) else { return false }
        let hasStopNow = findStopButton(wNow) != nil
        let descNow = axString(btnNow, kAXDescriptionAttribute)
        return !hasStopNow && !isSidebarItemBusy(descNow)
    }
    let descAfter = axString(btnNow, kAXDescriptionAttribute)
    if stoppedOk {
        finishStop(JSONResult(
            ok: true,
            code: 0,
            message: "已点击停止并确认会话停下",
            conv_id: convId,
            conv_found: true,
            in_progress: false,
            sidebar_busy: false,
            has_stop_button: false,
            sidebar_desc: descAfter,
            stopped: true
        ))
    }
    finishStop(JSONResult(
        ok: false,
        code: 14,
        error: "点击停止后等待 \(String(format: "%.1f", waitSec))s 超时，会话仍在运行",
        conv_id: convId,
        conv_found: true,
        in_progress: true,
        sidebar_busy: isSidebarItemBusy(descAfter),
        has_stop_button: true,
        sidebar_desc: descAfter,
        stopped: false
    ))
}

if cmd == "rename-conv" {
    var convId = ""
    var newTitle = ""
    var i = 1
    while i < args.count {
        if args[i] == "--conv-id", i + 1 < args.count {
            convId = args[i + 1]
            i += 2
        } else if args[i] == "--title", i + 1 < args.count {
            newTitle = args[i + 1]
            i += 2
        } else {
            i += 1
        }
    }
    newTitle = newTitle.trimmingCharacters(in: .whitespacesAndNewlines)
    if convId.isEmpty || newTitle.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "rename-conv 需要 --conv-id 与 --title 参数", renamed: false))
    }
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(ok: false, code: 11, error: "Gemini.app 未运行，无法重命名会话", conv_id: convId, renamed: false))
    }
    if app.isHidden {
        emitAndExit(JSONResult(
            ok: false,
            code: 14,
            error: "Gemini.app 当前处于最小化或隐藏状态，跳过重命名以避免 macOS 滞后弹出 AXSheet（保持普通后台窗口即可正常静默重命名）",
            conv_id: convId,
            renamed: false
        ))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    // 先尝试安全唤醒与 fail-safe 校验：真密码锁屏或唤醒失败时立刻 code=11 早退，严禁继续操作侧边栏；
    // 拿到主窗口后再校验最小化，防止免密护盾解除后暴露出的最小化窗口绕过 AXSheet 保护直接触发重命名。
    let mwPre: AXUIElement
    switch getMainWindowWithSafeWakeDetailed(axApp) {
    case .window(let win):
        mwPre = win
    case .failed(let failure):
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口或侧边栏，无法重命名会话", context: failure),
            conv_id: convId,
            renamed: false,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    if axBool(mwPre, kAXMinimizedAttribute) == true {
        emitAndExit(JSONResult(
            ok: false,
            code: 14,
            error: "Gemini.app 当前处于最小化或隐藏状态，跳过重命名以避免 macOS 滞后弹出 AXSheet（保持普通后台窗口即可正常静默重命名）",
            conv_id: convId,
            renamed: false
        ))
    }
    guard ensureSidebarVisible(axApp), getMainWindow(axApp) != nil else {
        let failure = snapshotFailureContext()
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口或侧边栏，无法重命名会话", context: failure),
            conv_id: convId,
            renamed: false,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    dismissStaleDialogs(axApp)
    let search = findSidebarConversationWithScroll(axApp, convId: convId)
    func finishRename(_ res: JSONResult) -> Never {
        var out = res
        let scrollAfter = restoreSidebarScrollPosition(axApp, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
        out.sidebar_scrolled = search.scrolled
        out.sidebar_scroll_before = search.scrollBefore
        out.sidebar_scroll_after = scrollAfter
        emitAndExit(out)
    }
    guard let foundItem = search.item else {
        finishRename(JSONResult(
            ok: false,
            code: 13,
            error: "侧边栏未找到会话 \(convId)，无法重命名",
            conv_id: convId,
            conv_found: false,
            renamed: false
        ))
    }
    let btnNow = foundItem.element

    func findRenameMenuItem(_ menu: AXUIElement) -> AXUIElement? {
        var items: [AXUIElement] = []
        axFindAll(menu, maxDepth: kRenameMenuItemDepth, pred: { axString($0, kAXRoleAttribute) == "AXMenuItem" }, out: &items)
        for it in items {
            let t = axString(it, kAXTitleAttribute)
            let d = axString(it, kAXDescriptionAttribute)
            if isRenameMenuItem(title: t, desc: d) {
                return it
            }
        }
        return nil
    }

    func findOpenContextMenu() -> AXUIElement? {
        // 实测(v1.153): Gemini 侧栏每个会话 AXCell 内自带与按钮同级的 AXMenu（id=sidebar.conversation.<cid>），
        // 优先在 btnNow 同级/父节点内按 convId 精确匹配，避免误命中其他会话的隐藏 AXMenu。
        if let parent = axParent(btnNow) {
            for child in axChildren(parent) {
                if axString(child, kAXRoleAttribute) == "AXMenu" {
                    let mid = axString(child, "AXIdentifier")
                    let hasRename = findRenameMenuItem(child) != nil
                    let fw = Double(axFrame(child)?.size.width ?? 0)
                    if isMatchingConversationContextMenu(
                        menuId: mid,
                        hasRenameItem: hasRename,
                        frameWidth: fw,
                        targetConvId: convId,
                        inTargetCell: true
                    ) {
                        return child
                    }
                }
            }
        }
        if let mw = getMainWindow(axApp) {
            var menus: [AXUIElement] = []
            axFindAll(mw, maxDepth: kRenameMenuScanDepth, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &menus)
            for m in menus {
                let mid = axString(m, "AXIdentifier")
                let hasRename = findRenameMenuItem(m) != nil
                let fw = Double(axFrame(m)?.size.width ?? 0)
                if isMatchingConversationContextMenu(
                    menuId: mid,
                    hasRenameItem: hasRename,
                    frameWidth: fw,
                    targetConvId: convId,
                    inTargetCell: false
                ) {
                    return m
                }
            }
        }
        for child in axChildren(axApp) {
            if axString(child, kAXRoleAttribute) == "AXMenu" {
                let mid = axString(child, "AXIdentifier")
                let hasRename = findRenameMenuItem(child) != nil
                let fw = Double(axFrame(child)?.size.width ?? 0)
                if isMatchingConversationContextMenu(
                    menuId: mid,
                    hasRenameItem: hasRename,
                    frameWidth: fw,
                    targetConvId: convId,
                    inTargetCell: false
                ) {
                    return child
                }
            }
            var subMenus: [AXUIElement] = []
            axFindAll(child, maxDepth: kRenameMenuItemDepth, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &subMenus)
            for m in subMenus {
                let mid = axString(m, "AXIdentifier")
                let hasRename = findRenameMenuItem(m) != nil
                let fw = Double(axFrame(m)?.size.width ?? 0)
                if isMatchingConversationContextMenu(
                    menuId: mid,
                    hasRenameItem: hasRename,
                    frameWidth: fw,
                    targetConvId: convId,
                    inTargetCell: false
                ) {
                    return m
                }
            }
        }
        return nil
    }

    func findSidebarMoreButton(_ convBtn: AXUIElement) -> AXUIElement? {
        var cur: AXUIElement? = convBtn
        for _ in 0..<kRenameParentMaxHops {
            guard let parent = cur.flatMap({ axParent($0) }) else { break }
            let role = axString(parent, kAXRoleAttribute)
            if role == "AXOutline" || role == "AXScrollArea" { break }
            var candidates: [AXUIElement] = []
            axFindAll(parent, maxDepth: kRenameParentMaxHops, pred: { el in
                if CFEqual(el, convBtn) { return false }
                let r = axString(el, kAXRoleAttribute)
                if r == "AXMenuButton" { return true }
                guard r == "AXButton" else { return false }
                let id = axString(el, "AXIdentifier").lowercased()
                let desc = axString(el, kAXDescriptionAttribute).lowercased()
                let title = axString(el, kAXTitleAttribute).lowercased()
                let help = axString(el, kAXHelpAttribute).lowercased()
                let all = "\(id) \(desc) \(title) \(help)"
                return all.contains("more") || all.contains("menu") || all.contains("options") ||
                       all.contains("ellipsis") || all.contains("更多") || all.contains("选项") || all.contains("菜单")
            }, out: &candidates)
            if let first = candidates.first {
                return first
            }
            cur = parent
        }
        return nil
    }

    var openedMenu: AXUIElement? = nil
    if let moreBtn = findSidebarMoreButton(btnNow) {
        _ = axPress(moreBtn)
        _ = waitUntil(timeoutSec: kRenameMenuAppearTimeoutSec, intervalMs: kRenamePollIntervalMs) {
            openedMenu = findOpenContextMenu()
            return openedMenu != nil
        }
    }
    if openedMenu == nil {
        // 实测(v1.153): 对侧栏按钮调用 AXShowMenu 可能返回 -25204，但同级 AXMenu 仍可被定位与点击。
        _ = AXUIElementPerformAction(btnNow, kAXShowMenuAction as CFString)
        _ = waitUntil(timeoutSec: kRenameMenuAppearTimeoutSec, intervalMs: kRenamePollIntervalMs) {
            openedMenu = findOpenContextMenu()
            return openedMenu != nil
        }
    }
    if openedMenu == nil, let parent = axParent(btnNow) {
        _ = AXUIElementPerformAction(parent, kAXShowMenuAction as CFString)
        _ = waitUntil(timeoutSec: kRenameMenuAppearTimeoutSec, intervalMs: kRenamePollIntervalMs) {
            openedMenu = findOpenContextMenu()
            return openedMenu != nil
        }
    }

    guard let menu = openedMenu else {
        finishRename(JSONResult(
            ok: false,
            code: 14,
            error: "未能打开侧边栏会话菜单（未找到更多菜单按钮且 AXShowMenu 未弹出菜单）",
            conv_id: convId,
            conv_found: true,
            renamed: false
        ))
    }
    guard let renameItem = findRenameMenuItem(menu) else {
        _ = axCancel(menu)
        finishRename(JSONResult(
            ok: false,
            code: 14,
            error: "侧边栏会话菜单未找到「重命名/Rename」菜单项，已取消不盲点",
            conv_id: convId,
            conv_found: true,
            renamed: false
        ))
    }

    let pressRenameErr = axPress(renameItem)
    if pressRenameErr != .success {
        _ = axCancel(menu)
        finishRename(JSONResult(
            ok: false,
            code: 14,
            error: "点击重命名菜单项失败（AXError \(pressRenameErr.rawValue)）",
            conv_id: convId,
            conv_found: true,
            renamed: false
        ))
    }

    func findRenameSheetOrDialog() -> AXUIElement? {
        if let mw = getMainWindow(axApp),
           let sheet = axFind(mw, maxDepth: kRenameMenuScanDepth, pred: {
               let r = axString($0, kAXRoleAttribute)
               return r == "AXSheet" || r == "AXDialog" || r == "AXPopover"
           }) {
            return sheet
        }
        for win in (axAttr(axApp, kAXWindowsAttribute) as? [AXUIElement] ?? []) {
            let sub = axString(win, kAXSubroleAttribute)
            let role = axString(win, kAXRoleAttribute)
            if sub == "AXDialog" || sub == "AXSystemDialog" || role == "AXSheet" || role == "AXDialog" {
                return win
            }
        }
        return nil
    }

    func dismissRenameDialogIfPresent() {
        guard let sheet = findRenameSheetOrDialog() else { return }
        if let cancelBtn = axFind(sheet, maxDepth: kRenameMenuScanDepth, pred: {
            guard axString($0, kAXRoleAttribute) == "AXButton" else { return false }
            let id = axString($0, "AXIdentifier").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            let t = axString($0, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            let d = axString($0, kAXDescriptionAttribute).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            if id == "tab_stop_取消" || id == "tab_stop_cancel" { return true }
            return t == "取消" || t == "cancel" || d == "取消" || d == "cancel"
        }) {
            _ = axPress(cancelBtn)
            return
        }
        _ = axCancel(sheet)
    }

    var renameContainer: AXUIElement? = nil
    var renameField: AXUIElement? = nil
    _ = waitUntil(timeoutSec: kRenameFieldAppearTimeoutSec, intervalMs: kRenamePollIntervalMs) {
        if let sheet = findRenameSheetOrDialog(),
           let tf = axFind(sheet, maxDepth: kRenameMenuScanDepth, pred: {
               let r = axString($0, kAXRoleAttribute)
               return r == "AXTextField" || r == "AXTextArea"
           }) {
            renameContainer = sheet
            renameField = tf
            return true
        }
        if let mw = getMainWindow(axApp),
           let area = findSidebarScrollArea(mw),
           let tf = axFind(area, maxDepth: kRenameMenuScanDepth, pred: {
               axString($0, kAXRoleAttribute) == "AXTextField"
           }) {
            renameContainer = area
            renameField = tf
            return true
        }
        return false
    }

    guard let tf = renameField else {
        dismissRenameDialogIfPresent()
        finishRename(JSONResult(
            ok: false,
            code: 14,
            error: "点击重命名后未找到标题输入框(AXTextField)，已自动尝试关闭残留弹窗",
            conv_id: convId,
            conv_found: true,
            renamed: false
        ))
    }

    let setErr = AXUIElementSetAttributeValue(tf, kAXValueAttribute as CFString, newTitle as CFTypeRef)
    if setErr != .success {
        dismissRenameDialogIfPresent()
        finishRename(JSONResult(
            ok: false,
            code: 14,
            error: "写入重命名标题失败（AXError \(setErr.rawValue)）",
            conv_id: convId,
            conv_found: true,
            renamed: false
        ))
    }
    usleep(120_000) // 依据: 等待 SwiftUI AXTextField 绑定同步后再点击确认按钮

    var confirmed = false
    if let container = renameContainer,
       let confirmBtn = axFind(container, maxDepth: kRenameMenuScanDepth, pred: {
           guard axString($0, kAXRoleAttribute) == "AXButton" else { return false }
           return isRenameConfirmButton(
               id: axString($0, "AXIdentifier"),
               title: axString($0, kAXTitleAttribute),
               desc: axString($0, kAXDescriptionAttribute),
               enabled: axBool($0, kAXEnabledAttribute)
           )
       }) {
        if axPress(confirmBtn) == .success {
            confirmed = true
        }
    }
    if !confirmed {
        if AXUIElementPerformAction(tf, kAXConfirmAction as CFString) == .success {
            confirmed = true
        }
    }
    guard confirmed else {
        dismissRenameDialogIfPresent()
        finishRename(JSONResult(
            ok: false,
            code: 14,
            error: "未能确认提交重命名标题（未找到确认按钮且 AXConfirm 失败）",
            conv_id: convId,
            conv_found: true,
            renamed: false
        ))
    }

    _ = waitUntil(timeoutSec: kRenameConfirmWaitSec, intervalMs: kRenamePollIntervalMs) {
        guard let mw = getMainWindow(axApp) else { return false }
        if let current = listSidebarConversations(mw).first(where: { $0.id == convId }) {
            if current.desc.contains(newTitle) || axString(current.element, kAXTitleAttribute).contains(newTitle) {
                return true
            }
        }
        let stillSheet = axFind(mw, maxDepth: kRenameMenuItemDepth, pred: { axString($0, kAXRoleAttribute) == "AXSheet" }) != nil
        return !stillSheet
    }

    let descAfter: String
    if let mw = getMainWindow(axApp), let current = listSidebarConversations(mw).first(where: { $0.id == convId }) {
        descAfter = current.desc
    } else {
        descAfter = axString(btnNow, kAXDescriptionAttribute)
    }
    finishRename(JSONResult(
        ok: true,
        code: 0,
        message: "已重命名会话",
        conv_id: convId,
        conv_found: true,
        sidebar_desc: descAfter,
        renamed: true,
        conv_title: newTitle
    ))
}

if cmd == "read-model" {
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(ok: false, code: 11, error: "Gemini.app 未运行，无法读取模型档位", model_readable: false))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    if case .failed(let failure) = getMainWindowWithSafeWakeDetailed(axApp) {
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法读取模型档位", context: failure),
            model_readable: false,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    if let name = readCurrentModelName(axApp) {
        emitAndExit(JSONResult(ok: true, code: 0, message: "读取到模型档位控件", model_tier: name, model_readable: true))
    }
    emitAndExit(JSONResult(ok: true, code: 0, message: "AX 树未暴露模型/思考档位控件，读不到", model_readable: false))
}

if cmd == "list-models" {
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(ok: false, code: 11, error: "Gemini.app 未运行，无法列举模型", model_readable: false))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    if case .failed(let failure) = getMainWindowWithSafeWakeDetailed(axApp) {
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法列举模型", context: failure),
            model_readable: false,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    let startModel = readCurrentModelName(axApp) ?? ""
    guard !startModel.isEmpty else {
        emitAndExit(JSONResult(ok: true, code: 0, message: "AX 树未暴露模型/思考档位控件，读不到", model_readable: false, available_models: []))
    }
    guard let nextItem = findNextModelMenuItem(axApp) else {
        emitAndExit(JSONResult(ok: true, code: 0, message: "未找到下一个模型菜单项，仅返回当前模型", model_tier: startModel, model_readable: true, available_models: [startModel]))
    }
    var seen: [String] = [startModel]
    var cur = startModel
    for _ in 0..<10 {
        let nxt = pressNextModelAndWait(axApp, nextItem: nextItem, prevModel: cur)
        cur = nxt
        if !nxt.isEmpty && !seen.contains(nxt) {
            seen.append(nxt)
        }
        if nxt.isEmpty || nxt == startModel {
            break
        }
    }
    for _ in 0..<10 where !startModel.isEmpty && cur != startModel {
        cur = pressNextModelAndWait(axApp, nextItem: nextItem, prevModel: cur)
    }
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: "已列举当前可切换模型并恢复原模型",
        model_tier: cur.isEmpty ? startModel : cur,
        model_readable: true,
        available_models: seen
    ))
}

if cmd == "list-notebooks" {
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "Gemini.app 未运行",
            gemini_running: false,
            notebooks: []
        ))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    let entrySnap = readScreenLockSleepSnapshot()
    if entrySnap.isPasswordRequiredFailSafe {
        let failure = snapshotFailureContext(entrySnap)
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法列举笔记本", context: failure),
            gemini_running: true,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue,
            notebooks: []
        ))
    }
    let t0 = CFAbsoluteTimeGetCurrent()
    guard let mw = getMainWindow(axApp) else {
        let failure = snapshotFailureContext()
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法列举笔记本", context: failure),
            gemini_running: true,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue,
            notebooks: []
        ))
    }
    let res = listSidebarNotebooks(mw)
    let scanMs = round((CFAbsoluteTimeGetCurrent() - t0) * 10000.0) / 10.0
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: "已只读扫描侧边栏笔记本（共 \(res.notebooks.count) 个）",
        gemini_running: true,
        step_timings_ms: ["sidebar_scan_ms": scanMs],
        notebooks: res.notebooks,
        notebooks_expanded: res.expanded
    ))
}

if cmd == "list-tools" {
    let skipMenuProbe = args.contains("--no-menu-probe")
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "Gemini.app 未运行",
            gemini_running: false,
            attach_menu_items: [],
            sidebar_features: [],
            supported_modes: kSupportedModesList,
            attach_via_ui_supported: false
        ))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    let entrySnap = readScreenLockSleepSnapshot()
    if entrySnap.isPasswordRequiredFailSafe {
        let failure = snapshotFailureContext(entrySnap)
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法探测工具列表", context: failure),
            gemini_running: true,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    guard let mw = getMainWindow(axApp) else {
        let failure = snapshotFailureContext()
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法探测工具列表", context: failure),
            gemini_running: true,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    let features = listSidebarFeatures(mw)
    let curModel = readCurrentModelName(axApp) ?? ""
    var attachItems: [String] = []
    let canProbeMenu = !skipMenuProbe && !app.isHidden && axBool(mw, kAXMinimizedAttribute) != true
    if canProbeMenu {
        let snap = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw)
        let probe = withBackgroundAttachMenu(axApp) { menu, items -> ([String], Bool) in
            let titles = items.map { axString($0, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
            axCancel(menu)
            return (titles, false)
        }
        if probe.ok, let vals = probe.value {
            attachItems = vals
        }
        if let prev = snap.prevNonGeminiApp,
           NSWorkspace.shared.frontmostApplication?.bundleIdentifier == kGeminiBundleID {
            _ = restorePreviousNonGeminiApp(prev, geminiPID: app.processIdentifier)
        }
    }
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: "已探测 Gemini.app 可用工具与模式",
        gemini_running: true,
        model_tier: curModel.isEmpty ? nil : curModel,
        model_readable: !curModel.isEmpty,
        attach_menu_items: attachItems,
        sidebar_features: features,
        supported_modes: kSupportedModesList,
        attach_via_ui_supported: false
    ))
}

if cmd == "read-conv-reply" {
    var convId = ""
    var i = 1
    while i < args.count {
        if args[i] == "--conv-id", i + 1 < args.count {
            convId = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines)
            i += 2
        } else {
            i += 1
        }
    }
    if convId.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "read-conv-reply 需要 --conv-id 参数"))
    }
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(ok: false, code: 11, error: "Gemini.app 未运行", gemini_running: false, conv_id: convId, conv_found: false))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    let mw0: AXUIElement
    switch getMainWindowWithSafeWakeDetailed(axApp) {
    case .window(let win):
        mw0 = win
    case .failed(let failure):
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法提取会话回复", context: failure),
            gemini_running: true,
            conv_id: convId,
            conv_found: false,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
    let desktopSnapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw0)
    registerAutoDesktopRestore(snapshot: desktopSnapshot, app: app, axApp: axApp)
    defer { _ = runPendingDesktopRestoreIfNeeded() }
    guard ensureSidebarVisible(axApp), let mw1 = getMainWindow(axApp) else {
        emitAndExit(JSONResult(ok: false, code: 11, error: "未能展开 Gemini 侧边栏", gemini_running: true, conv_id: convId, conv_found: false))
    }
    let origSelectedId = findCurrentlySelectedConversationId(mw1)
    let search = findSidebarConversationWithScroll(axApp, convId: convId)
    guard let foundItem = search.item else {
        restoreViewAfterReadOnlyScan(axApp, origConvId: nil, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
        emitAndExit(JSONResult(ok: false, code: 13, error: "侧边栏未找到会话 \(convId)", gemini_running: true, conv_id: convId, conv_found: false))
    }
    let sel0 = isElementOrRowSelected(foundItem.element)
    let alreadySel = sel0.btnSelected || sel0.btnValueSelected || sel0.parentRowSelected
    if !alreadySel {
        _ = axPress(foundItem.element)
        _ = waitUntil(timeoutSec: kConvSwitchTimeoutSec, intervalMs: 60) {
            guard let w = getMainWindow(axApp),
                  let cur = findSidebarConversationById(w, convId: convId) else { return false }
            let st = isElementOrRowSelected(cur.element)
            return st.btnSelected || st.btnValueSelected || st.parentRowSelected
        }
        usleep(180_000)
    }
    let replyText = getMainWindow(axApp).map { extractConversationReplyText($0) } ?? ""
    if !alreadySel {
        restoreViewAfterReadOnlyScan(axApp, origConvId: origSelectedId, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
    } else {
        _ = restoreSidebarScrollPosition(axApp, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
    }
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: replyText.isEmpty ? "已读取会话（未提取到回复正文）" : "已提取会话最新助手回复",
        gemini_running: true,
        conv_id: convId,
        conv_found: true,
        reply_text: replyText
    ))
}

if cmd == "list-gems" {
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(ok: true, code: 0, message: "Gemini.app 未运行", gemini_running: false, gems: []))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    let mw0: AXUIElement
    switch getMainWindowWithSafeWakeDetailed(axApp) {
    case .window(let win):
        mw0 = win
    case .failed(let failure):
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法列举智能体", context: failure),
            gemini_running: true,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue,
            gems: []
        ))
    }
    let desktopSnapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw0)
    registerAutoDesktopRestore(snapshot: desktopSnapshot, app: app, axApp: axApp)
    defer { _ = runPendingDesktopRestoreIfNeeded() }
    _ = ensureSidebarVisible(axApp)
    guard let mw1 = getMainWindow(axApp) else {
        emitAndExit(JSONResult(ok: false, code: 11, error: "未能读取 Gemini 主窗口", gemini_running: true, gems: []))
    }
    let origSelectedId = findCurrentlySelectedConversationId(mw1)
    let scrollBefore = readSidebarScrollPos(mw1)
    guard let gemsBtn = findSidebarButtonByLabels(mw1, labels: ["智能体", "gems", "gem"]) else {
        emitAndExit(JSONResult(ok: false, code: 12, error: "未在侧边栏找到「智能体 / Gems」按钮", gemini_running: true, gems: []))
    }
    _ = axPress(gemsBtn)
    usleep(350_000)
    var scanned: [(info: GemInfo, element: AXUIElement)] = []
    _ = waitUntil(timeoutSec: 1.5, intervalMs: 100) {
        guard let w = getMainWindow(axApp) else { return false }
        scanned = scanGemsInContent(w)
        return !scanned.isEmpty
    }
    let gemList = scanned.map { $0.info }
    restoreViewAfterReadOnlyScan(axApp, origConvId: origSelectedId, scrollBefore: scrollBefore, didScroll: scrollBefore != nil)
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: "已扫描可用智能体（共 \(gemList.count) 个）",
        gemini_running: true,
        gems: gemList
    ))
}

if cmd == "list-library" {
    var kindArg = "all"
    var i = 1
    while i < args.count {
        if args[i] == "--kind", i + 1 < args.count {
            kindArg = args[i + 1]
            i += 2
        } else {
            i += 1
        }
    }
    guard let validKind = parseLibraryKind(kindArg) else {
        emitAndExit(JSONResult(ok: false, code: 2, error: "list-library 不支持的 --kind 参数：\(kindArg)（支持 all|doc|image|video）"))
    }
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(ok: true, code: 0, message: "Gemini.app 未运行", gemini_running: false, library_items: []))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    let mw0: AXUIElement
    switch getMainWindowWithSafeWakeDetailed(axApp) {
    case .window(let win):
        mw0 = win
    case .failed(let failure):
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法扫描库内容", context: failure),
            gemini_running: true,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue,
            library_items: []
        ))
    }
    let desktopSnapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw0)
    registerAutoDesktopRestore(snapshot: desktopSnapshot, app: app, axApp: axApp)
    defer { _ = runPendingDesktopRestoreIfNeeded() }
    _ = ensureSidebarVisible(axApp)
    guard let mw1 = getMainWindow(axApp) else {
        emitAndExit(JSONResult(ok: false, code: 11, error: "未能读取 Gemini 主窗口", gemini_running: true, library_items: []))
    }
    let origSelectedId = findCurrentlySelectedConversationId(mw1)
    let scrollBefore = readSidebarScrollPos(mw1)
    guard let libBtn = findSidebarButtonByLabels(mw1, labels: ["库", "library"]) else {
        emitAndExit(JSONResult(ok: false, code: 12, error: "未在侧边栏找到「库 / Library」按钮", gemini_running: true, library_items: []))
    }
    _ = axPress(libBtn)
    usleep(350_000)
    var items: [LibraryItemInfo] = []
    _ = waitUntil(timeoutSec: 1.5, intervalMs: 100) {
        guard let w = getMainWindow(axApp) else { return false }
        items = scanLibraryItemsInContent(w, kind: validKind)
        return !items.isEmpty
    }
    restoreViewAfterReadOnlyScan(axApp, origConvId: origSelectedId, scrollBefore: scrollBefore, didScroll: scrollBefore != nil)
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: "已扫描库内容（kind=\(validKind)，共 \(items.count) 项）",
        gemini_running: true,
        library_items: items
    ))
}

if cmd == "list-scheduled" {
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(ok: true, code: 0, message: "Gemini.app 未运行", gemini_running: false, scheduled_items: []))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    let mw0: AXUIElement
    switch getMainWindowWithSafeWakeDetailed(axApp) {
    case .window(let win):
        mw0 = win
    case .failed(let failure):
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法扫描已排定任务", context: failure),
            gemini_running: true,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue,
            scheduled_items: []
        ))
    }
    let desktopSnapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw0)
    registerAutoDesktopRestore(snapshot: desktopSnapshot, app: app, axApp: axApp)
    defer { _ = runPendingDesktopRestoreIfNeeded() }
    _ = ensureSidebarVisible(axApp)
    guard let mw1 = getMainWindow(axApp) else {
        emitAndExit(JSONResult(ok: false, code: 11, error: "未能读取 Gemini 主窗口", gemini_running: true, scheduled_items: []))
    }
    let origSelectedId = findCurrentlySelectedConversationId(mw1)
    let scrollBefore = readSidebarScrollPos(mw1)
    guard let schedBtn = findSidebarButtonByLabels(mw1, labels: ["已排定", "scheduled", "scheduled actions"]) else {
        emitAndExit(JSONResult(ok: false, code: 12, error: "未在侧边栏找到「已排定 / Scheduled」按钮", gemini_running: true, scheduled_items: []))
    }
    _ = axPress(schedBtn)
    usleep(350_000)
    var items: [ScheduledItemInfo] = []
    _ = waitUntil(timeoutSec: 1.5, intervalMs: 100) {
        guard let w = getMainWindow(axApp) else { return false }
        items = scanScheduledItemsInContent(w)
        return !items.isEmpty
    }
    restoreViewAfterReadOnlyScan(axApp, origConvId: origSelectedId, scrollBefore: scrollBefore, didScroll: scrollBefore != nil)
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: "已扫描已排定任务（共 \(items.count) 项）",
        gemini_running: true,
        scheduled_items: items
    ))
}

if cmd == "download-conv-media" {
    var convId = ""
    var outDir = ""
    var i = 1
    while i < args.count {
        if args[i] == "--conv-id", i + 1 < args.count {
            convId = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines)
            i += 2
        } else if args[i] == "--out-dir", i + 1 < args.count {
            outDir = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines)
            i += 2
        } else {
            i += 1
        }
    }
    if convId.isEmpty || outDir.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "download-conv-media 需要 --conv-id 与 --out-dir 参数"))
    }
    let outDirCanon = canonicalPath(outDir)
    do {
        try FileManager.default.createDirectory(atPath: outDirCanon, withIntermediateDirectories: true)
    } catch {
        emitAndExit(JSONResult(ok: false, code: 2, error: "无法创建输出目录 \(outDirCanon)：\(error.localizedDescription)"))
    }
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(ok: false, code: 11, error: "Gemini.app 未运行", gemini_running: false, conv_id: convId, conv_found: false, downloaded_files: []))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    let mw0: AXUIElement
    switch getMainWindowWithSafeWakeDetailed(axApp) {
    case .window(let win):
        mw0 = win
    case .failed(let failure):
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法回收会话媒体", context: failure),
            gemini_running: true,
            conv_id: convId,
            conv_found: false,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue,
            downloaded_files: []
        ))
    }
    let desktopSnapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw0)
    registerAutoDesktopRestore(snapshot: desktopSnapshot, app: app, axApp: axApp)
    defer { _ = runPendingDesktopRestoreIfNeeded() }
    guard ensureSidebarVisible(axApp), let mw1 = getMainWindow(axApp) else {
        emitAndExit(JSONResult(ok: false, code: 11, error: "未能展开 Gemini 侧边栏", gemini_running: true, conv_id: convId, conv_found: false, downloaded_files: []))
    }
    let origSelectedId = findCurrentlySelectedConversationId(mw1)
    let search = findSidebarConversationWithScroll(axApp, convId: convId)
    guard let foundItem = search.item else {
        restoreViewAfterReadOnlyScan(axApp, origConvId: nil, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
        emitAndExit(JSONResult(ok: false, code: 13, error: "侧边栏未找到会话 \(convId)", gemini_running: true, conv_id: convId, conv_found: false, downloaded_files: []))
    }
    let sel0 = isElementOrRowSelected(foundItem.element)
    let alreadySel = sel0.btnSelected || sel0.btnValueSelected || sel0.parentRowSelected
    if !alreadySel {
        _ = axPress(foundItem.element)
        _ = waitUntil(timeoutSec: kConvSwitchTimeoutSec, intervalMs: 60) {
            guard let w = getMainWindow(axApp),
                  let cur = findSidebarConversationById(w, convId: convId) else { return false }
            let st = isElementOrRowSelected(cur.element)
            return st.btnSelected || st.btnValueSelected || st.parentRowSelected
        }
        usleep(200_000)
    }

    let downloadsDir = NSHomeDirectory() + "/Downloads"
    let beforeSnap = snapshotMediaFilesInDirectory(downloadsDir)
    let triggeredCount = getMainWindow(axApp).map { triggerMediaDownloadsInContent(axApp, $0) } ?? 0

    let expectedCount = max(1, triggeredCount)
    var newFileNames: [String] = []
    if triggeredCount > 0 {
        _ = waitUntil(timeoutSec: 3.0, intervalMs: 250) {
            let afterSnap = snapshotMediaFilesInDirectory(downloadsDir)
            let added = afterSnap.compactMap { name, mtime -> String? in
                if let oldMtime = beforeSnap[name] {
                    return mtime > oldMtime ? name : nil
                }
                return name
            }
            if !added.isEmpty {
                newFileNames = added.sorted()
                if added.count >= expectedCount {
                    return true
                }
            }
            return false
        }
        if newFileNames.count < expectedCount {
            let afterSnap = snapshotMediaFilesInDirectory(downloadsDir)
            let finalAdded = afterSnap.compactMap { name, mtime -> String? in
                if let oldMtime = beforeSnap[name] {
                    return mtime > oldMtime ? name : nil
                }
                return name
            }.sorted()
            if finalAdded.count >= newFileNames.count {
                newFileNames = finalAdded
            }
        }
    }

    let copiedPaths = copyDownloadedMediaFiles(newFileNames: newFileNames, downloadsDir: downloadsDir, outDir: outDirCanon)

    if !alreadySel {
        restoreViewAfterReadOnlyScan(axApp, origConvId: origSelectedId, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
    } else {
        _ = restoreSidebarScrollPosition(axApp, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
    }
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: copiedPaths.isEmpty ? "已完成媒体回收检查（未发现新增媒体文件）" : "已回收 \(copiedPaths.count) 个媒体文件到 \(outDirCanon)",
        gemini_running: true,
        conv_id: convId,
        conv_found: true,
        downloaded_files: copiedPaths
    ))
}

if cmd == "delete-conv" {
    var requestedIds: [String] = []
    var requestedSet: Set<String> = []
    var dryRun = false
    var i = 1
    while i < args.count {
        if args[i] == "--conv-id" {
            if i + 1 < args.count {
                for part in args[i + 1].split(separator: ",") {
                    let cid = String(part).trimmingCharacters(in: .whitespacesAndNewlines)
                    if !cid.isEmpty && !requestedSet.contains(cid) {
                        requestedIds.append(cid)
                        requestedSet.insert(cid)
                    }
                }
                i += 2
            } else {
                emitAndExit(JSONResult(ok: false, code: 2, error: "delete-conv 的 --conv-id 参数不能为空"))
            }
        } else if args[i] == "--dry-run" {
            dryRun = true
            i += 1
        } else {
            i += 1
        }
    }
    if requestedIds.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "delete-conv 需要至少一个 --conv-id 参数"))
    }
    // 硬安全校验：绝不允许删除非 sidebar.conversation.* 或 notebooks/* 项
    for cid in requestedIds {
        if !isValidDeletableConversationId(cid) {
            emitAndExit(JSONResult(
                ok: false,
                code: 2,
                error: "安全拦截：delete-conv 仅允许删除 sidebar.conversation.* 会话，拒绝非法 ID：\(cid)",
                dry_run: dryRun,
                failed: [cid]
            ))
        }
    }
    guard let app = getGeminiApp() else {
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: "Gemini.app 未运行，无法删除会话",
            gemini_running: false,
            dry_run: dryRun,
            failed: requestedIds
        ))
    }
    let axApp = AXUIElementCreateApplication(app.processIdentifier)
    let entrySnap = readScreenLockSleepSnapshot()
    if entrySnap.isPasswordRequiredFailSafe {
        let failure = snapshotFailureContext(entrySnap)
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法删除会话", context: failure),
            gemini_running: true,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue,
            dry_run: dryRun,
            failed: requestedIds
        ))
    }
    guard let mw0 = getMainWindow(axApp) else {
        let failure = snapshotFailureContext()
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法删除会话", context: failure),
            gemini_running: true,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue,
            dry_run: dryRun,
            failed: requestedIds
        ))
    }
    let snapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw0)
    registerAutoDesktopRestore(snapshot: snapshot, app: app, axApp: axApp)
    defer { _ = runPendingDesktopRestoreIfNeeded() }

    func isConversationBusyInSidebarOrWindow(_ item: SidebarConvItem, window mw: AXUIElement) -> Bool {
        if isSidebarItemBusy(item.desc) { return true }
        let sel = isElementOrRowSelected(item.element)
        if sel.btnSelected || sel.btnValueSelected || sel.parentRowSelected {
            if findStopButton(mw) != nil { return true }
        }
        return false
    }

    if dryRun {
        var visibleItems = listSidebarConversations(mw0, filterIds: requestedSet)
        if visibleItems.isEmpty && !hasAnySidebarConversation(mw0) {
            if ensureSidebarVisible(axApp), let mw1 = getMainWindow(axApp) {
                visibleItems = listSidebarConversations(mw1, filterIds: requestedSet)
            }
        }
        let mwCheck = getMainWindow(axApp) ?? mw0
        var byId: [String: SidebarConvItem] = [:]
        for it in visibleItems where byId[it.id] == nil { byId[it.id] = it }
        var matchedIds: [String] = []
        var missingIds: [String] = []
        var skippedBusyIds: [String] = []
        for cid in requestedIds {
            guard let item = byId[cid] else {
                missingIds.append(cid)
                continue
            }
            if isConversationBusyInSidebarOrWindow(item, window: mwCheck) {
                skippedBusyIds.append(cid)
            } else {
                matchedIds.append(cid)
            }
        }
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "delete-conv dry-run 完成（未执行删除：可删 \(matchedIds.count) 条，忙碌跳过 \(skippedBusyIds.count) 条，未找到 \(missingIds.count) 条）",
            gemini_running: true,
            dry_run: true,
            matched: matchedIds,
            missing: missingIds,
            skipped_busy: skippedBusyIds
        ))
    }

    guard ensureSidebarVisible(axApp), let mwReady = getMainWindow(axApp) else {
        let failure = snapshotFailureContext()
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("未能读取 Gemini 主窗口或侧边栏，无法删除会话", context: failure),
            gemini_running: true,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue,
            dry_run: false,
            failed: requestedIds
        ))
    }

    let origScrollPos = readSidebarScrollPos(mwReady)
    var didAnyScroll = false
    dismissStaleDialogs(axApp)

    func findDeleteDialog() -> AXUIElement? {
        if let mw = getMainWindow(axApp),
           let sheet = axFind(mw, maxDepth: 10, pred: {
               let r = axString($0, kAXRoleAttribute)
               return r == "AXSheet" || r == "AXDialog"
           }) {
            return sheet
        }
        for win in (axAttr(axApp, kAXWindowsAttribute) as? [AXUIElement] ?? []) {
            let sub = axString(win, kAXSubroleAttribute)
            let role = axString(win, kAXRoleAttribute)
            if sub == "AXDialog" || sub == "AXSystemDialog" || role == "AXSheet" || role == "AXDialog" {
                return win
            }
        }
        return nil
    }

    func findDeleteItemInMenu(_ menu: AXUIElement) -> AXUIElement? {
        var mItems: [AXUIElement] = []
        axFindAll(menu, maxDepth: kRenameMenuItemDepth, pred: { axString($0, kAXRoleAttribute) == "AXMenuItem" }, out: &mItems)
        for it in mItems {
            if isDeleteMenuItem(title: axString(it, kAXTitleAttribute), desc: axString(it, kAXDescriptionAttribute)) {
                return it
            }
        }
        return nil
    }

    func findDeleteMenuItemInOpenMenus(btnNow: AXUIElement, targetConvId: String) -> (menu: AXUIElement, item: AXUIElement)? {
        // 实测(v1.153+): 侧栏每个会话 AXCell 内自带隐藏的同级 AXMenu（id=sidebar.conversation.<cid>），
        // 必须按 targetConvId 与可见宽度精确匹配，避免误命中其他会话或未展开的 AXMenu。
        if let parent = axParent(btnNow) {
            for child in axChildren(parent) {
                if axString(child, kAXRoleAttribute) == "AXMenu",
                   let delItem = findDeleteItemInMenu(child) {
                    let mid = axString(child, "AXIdentifier")
                    let fw = Double(axFrame(child)?.size.width ?? 0)
                    if isMatchingConversationContextMenu(
                        menuId: mid,
                        hasRenameItem: true,
                        frameWidth: fw,
                        targetConvId: targetConvId,
                        inTargetCell: true
                    ) {
                        return (child, delItem)
                    }
                }
            }
        }
        for child in axChildren(axApp) {
            if axString(child, kAXRoleAttribute) == "AXMenu",
               let delItem = findDeleteItemInMenu(child) {
                let mid = axString(child, "AXIdentifier")
                let fw = Double(axFrame(child)?.size.width ?? 0)
                if isMatchingConversationContextMenu(
                    menuId: mid,
                    hasRenameItem: true,
                    frameWidth: fw,
                    targetConvId: targetConvId,
                    inTargetCell: false
                ) {
                    return (child, delItem)
                }
            }
            var subMenus: [AXUIElement] = []
            axFindAll(child, maxDepth: kRenameMenuItemDepth, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &subMenus)
            for m in subMenus {
                if let delItem = findDeleteItemInMenu(m) {
                    let mid = axString(m, "AXIdentifier")
                    let fw = Double(axFrame(m)?.size.width ?? 0)
                    if isMatchingConversationContextMenu(
                        menuId: mid,
                        hasRenameItem: true,
                        frameWidth: fw,
                        targetConvId: targetConvId,
                        inTargetCell: false
                    ) {
                        return (m, delItem)
                    }
                }
            }
        }
        if let mw = getMainWindow(axApp) {
            var menus: [AXUIElement] = []
            axFindAll(mw, maxDepth: kRenameMenuScanDepth, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &menus)
            for m in menus {
                if let delItem = findDeleteItemInMenu(m) {
                    let mid = axString(m, "AXIdentifier")
                    let fw = Double(axFrame(m)?.size.width ?? 0)
                    if isMatchingConversationContextMenu(
                        menuId: mid,
                        hasRenameItem: true,
                        frameWidth: fw,
                        targetConvId: targetConvId,
                        inTargetCell: false
                    ) {
                        return (m, delItem)
                    }
                }
            }
        }
        return nil
    }

    var deletedIds: [String] = []
    var missingIds: [String] = []
    var skippedBusyIds: [String] = []
    var failedIds: [String] = []

    for cid in requestedIds {
        let search = findSidebarConversationWithScroll(axApp, convId: cid)
        if search.scrolled { didAnyScroll = true }
        guard let item = search.item, let mwCur = getMainWindow(axApp) else {
            missingIds.append(cid)
            continue
        }
        if isConversationBusyInSidebarOrWindow(item, window: mwCur) {
            skippedBusyIds.append(cid)
            continue
        }

        var btnNow = item.element
        // 实测(v1.159.5): 侧栏 AXOutline 会在树中暴露视口外行，直接对视口外行 AXShowMenu 不会弹菜单。
        // 先尝试 AXScrollToVisible；若首次 AXShowMenu 未弹菜单，再后台 AXPress 选中（会滚入视口）并重试 AXShowMenu 或工具栏 more_button。
        _ = AXUIElementPerformAction(btnNow, "AXScrollToVisible" as CFString)
        if let parentRow = axParent(btnNow) {
            _ = AXUIElementPerformAction(parentRow, "AXScrollToVisible" as CFString)
        }

        func triggerRowContextMenu(_ targetBtn: AXUIElement, waitSec: Double) -> (menu: AXUIElement, item: AXUIElement)? {
            let sem = DispatchSemaphore(value: 0)
            DispatchQueue.global(qos: .userInteractive).async {
                AXUIElementSetMessagingTimeout(targetBtn, 2.5)
                _ = AXUIElementPerformAction(targetBtn, kAXShowMenuAction as CFString)
                sem.signal()
            }
            var found: (menu: AXUIElement, item: AXUIElement)? = nil
            _ = waitUntil(timeoutSec: waitSec, intervalMs: kRenamePollIntervalMs) {
                found = findDeleteMenuItemInOpenMenus(btnNow: targetBtn, targetConvId: cid)
                return found != nil
            }
            if found == nil {
                _ = sem.wait(timeout: .now() + 1.5)
            }
            return found
        }

        func triggerToolbarMoreMenu() -> (menu: AXUIElement, item: AXUIElement)? {
            guard let mwNow = getMainWindow(axApp),
                  let moreBtn = axFind(mwNow, maxDepth: 8, pred: {
                      axString($0, kAXRoleAttribute) == "AXButton" && axString($0, "AXIdentifier") == "more_button"
                  }) else {
                return nil
            }
            let sem = DispatchSemaphore(value: 0)
            DispatchQueue.global(qos: .userInteractive).async {
                AXUIElementSetMessagingTimeout(moreBtn, 2.5)
                let err = AXUIElementPerformAction(moreBtn, kAXPressAction as CFString)
                if err != .success {
                    _ = AXUIElementPerformAction(moreBtn, kAXShowMenuAction as CFString)
                }
                sem.signal()
            }
            var found: (menu: AXUIElement, item: AXUIElement)? = nil
            _ = waitUntil(timeoutSec: kDeleteMenuAppearTimeoutSec, intervalMs: kRenamePollIntervalMs) {
                for ch in axChildren(axApp) {
                    if axString(ch, kAXRoleAttribute) == "AXMenu", let delItem = findDeleteItemInMenu(ch) {
                        found = (ch, delItem)
                        return true
                    }
                }
                if let mwMenu = getMainWindow(axApp) {
                    var menus: [AXUIElement] = []
                    axFindAll(mwMenu, maxDepth: 10, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &menus)
                    for m in menus {
                        let mid = axString(m, "AXIdentifier")
                        if mid.hasPrefix("sidebar.conversation.") { continue }
                        if let delItem = findDeleteItemInMenu(m) {
                            found = (m, delItem)
                            return true
                        }
                    }
                }
                return false
            }
            if found == nil {
                _ = sem.wait(timeout: .now() + 1.5)
            }
            return found
        }

        func isButtonInVisibleViewport(_ el: AXUIElement, window: AXUIElement) -> Bool {
            guard let ef = axFrame(el), let wf = axFrame(window), ef.size.height > 1 else { return false }
            return ef.origin.y >= wf.origin.y + 40 && (ef.origin.y + ef.size.height) <= (wf.origin.y + wf.size.height - 16)
        }

        var foundPair: (menu: AXUIElement, item: AXUIElement)? = nil
        if isButtonInVisibleViewport(btnNow, window: mwCur) {
            foundPair = triggerRowContextMenu(btnNow, waitSec: 0.9)
        }
        if foundPair == nil {
            // 回退路径：后台 AXPress 选中该会话，等待 SwiftUI 平滑滚动动画落定后再弹菜单
            let scrollBeforeSelect = readSidebarScrollPos(mwCur) ?? -1
            _ = axPress(btnNow)
            var lastScroll = scrollBeforeSelect
            var stableTicks = 0
            _ = waitUntil(timeoutSec: 1.4, intervalMs: 90) {
                guard let w = getMainWindow(axApp) else { return false }
                let curScroll = readSidebarScrollPos(w) ?? lastScroll
                if abs(curScroll - lastScroll) < 0.001 {
                    stableTicks += 1
                } else {
                    stableTicks = 0
                    lastScroll = curScroll
                }
                if let ref = findSidebarConversationById(w, convId: cid),
                   isButtonInVisibleViewport(ref.element, window: w),
                   stableTicks >= 2 {
                    return true
                }
                return stableTicks >= 4
            }
            usleep(180_000)
            if let mwRef = getMainWindow(axApp), let refreshed = findSidebarConversationById(mwRef, convId: cid) {
                btnNow = refreshed.element
                if isConversationBusyInSidebarOrWindow(refreshed, window: mwRef) {
                    skippedBusyIds.append(cid)
                    continue
                }
            }
            foundPair = triggerRowContextMenu(btnNow, waitSec: 1.4) ?? triggerToolbarMoreMenu()
        }

        guard let pair = foundPair else {
            failedIds.append(cid)
            continue
        }

        let pressErr = axPress(pair.item)
        if pressErr != .success {
            _ = axCancel(pair.menu)
            failedIds.append(cid)
            continue
        }

        // 若弹出二次确认弹窗（AXSheet/AXDialog），自动点击确认删除；若无需确认则直接验证侧边栏已消失
        var dialogEl: AXUIElement? = nil
        var goneEarly = false
        _ = waitUntil(timeoutSec: kDeleteConfirmTimeoutSec, intervalMs: 50) {
            if let d = findDeleteDialog() {
                dialogEl = d
                return true
            }
            if let w = getMainWindow(axApp), findSidebarConversationById(w, convId: cid) == nil {
                goneEarly = true
                return true
            }
            return false
        }

        if !goneEarly, let dlg = dialogEl {
            if let confirmBtn = axFind(dlg, maxDepth: 10, pred: { el in
                guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
                return isDeleteConfirmButton(
                    id: axString(el, "AXIdentifier"),
                    title: axString(el, kAXTitleAttribute),
                    desc: axString(el, kAXDescriptionAttribute),
                    enabled: axBool(el, kAXEnabledAttribute)
                )
            }) {
                _ = axPress(confirmBtn)
            } else {
                _ = axCancel(dlg)
                failedIds.append(cid)
                continue
            }
        }

        let disappeared = goneEarly || waitUntil(timeoutSec: kDeleteDisappearTimeoutSec, intervalMs: 60) {
            guard let w = getMainWindow(axApp) else { return false }
            return findSidebarConversationById(w, convId: cid) == nil
        }
        if disappeared {
            deletedIds.append(cid)
        } else {
            dismissStaleDialogs(axApp)
            failedIds.append(cid)
        }
    }

    let scrollAfter = restoreSidebarScrollPosition(axApp, scrollBefore: origScrollPos, didScroll: didAnyScroll)
    let r = runPendingDesktopRestoreIfNeeded() ?? restoreDesktopAfterFolderMenu(snapshot: snapshot, app: app, axApp: axApp)
    let desktopRestored = r.restored
    let restoreSteps = r.steps

    let allOk = failedIds.isEmpty
    emitAndExit(JSONResult(
        ok: allOk,
        code: allOk ? 0 : 14,
        message: "delete-conv 完成（已删 \(deletedIds.count) 条，忙碌跳过 \(skippedBusyIds.count) 条，未找到 \(missingIds.count) 条，失败 \(failedIds.count) 条）",
        error: allOk ? nil : "部分会话删除失败：\(failedIds.joined(separator: ", "))",
        gemini_running: true,
        desktop_restored: desktopRestored,
        gemini_prev_state: snapshot.geminiPrevState,
        restore_steps: restoreSteps.isEmpty ? nil : restoreSteps,
        sidebar_scrolled: didAnyScroll,
        sidebar_scroll_before: origScrollPos,
        sidebar_scroll_after: scrollAfter,
        dry_run: false,
        missing: missingIds,
        deleted: deletedIds,
        skipped_busy: skippedBusyIds,
        failed: failedIds
    ))
}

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

// MARK: - Subcommand: guardian (Event-Driven AXObserver + Sidebar Sweep Daemon)

final class GuardianController {
    let policyPath: String
    let stateDir: String
    let cliModeOverride: String?
    let cliSweepOverride: Double?
    let cliDebounceOverride: Int?

    var policy: ApprovalPolicy
    var lastPolicyMtime: Date? = nil
    var isTrusted: Bool = false
    var observer: AXObserver? = nil
    var observedAppElement: AXUIElement? = nil
    var observedPid: pid_t = 0
    var debounceTimer: Timer? = nil
    var retryTimer: Timer? = nil
    var sweepTimer: Timer? = nil
    var currentSweepInterval: Double = 4.0

    // 强引用持有信号源与工作区通知观察者，防止 swiftc -O 下 ARC 提前释放
    var sigTermSource: DispatchSourceSignal? = nil
    var sigIntSource: DispatchSourceSignal? = nil
    var workspaceObservers: [NSObjectProtocol] = []

    let startedAt = isoTimestampNow()
    var approvedTotal = 0
    var blockedTotal = 0
    var circuitTrippedTotal = 0
    var lastEventAt: String? = nil
    var lastSweepAt: String? = nil

    // 熔断器（统一使用 normalizeCircuitKey）与会话级侧栏退避（避免已拦截会话每 4s 反复切入切出）
    var clickHistory: [String: [TimeInterval]] = [:]
    var trippedUntil: [String: TimeInterval] = [:]
    var convBackoffUntil: [String: TimeInterval] = [:]

    static let observedNotifications: [String] = [
        kAXCreatedNotification,
        kAXLayoutChangedNotification,
        kAXTitleChangedNotification,
        kAXMainWindowChangedNotification,
        kAXFocusedUIElementChangedNotification,
    ]

    init(policyPath: String, stateDir: String, modeOverride: String?, sweepOverride: Double?, debounceOverride: Int?) {
        self.policyPath = policyPath
        self.stateDir = stateDir
        self.cliModeOverride = modeOverride
        self.cliSweepOverride = sweepOverride
        self.cliDebounceOverride = debounceOverride
        self.policy = loadApprovalPolicy(path: policyPath)
        self.refreshPolicyIfNeeded(force: true)
    }

    deinit {
        cleanupResources()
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
        try? FileManager.default.createDirectory(atPath: stateDir, withIntermediateDirectories: true)
        let statusPath = stateDir + "/guardian.json"
        let tmpPath = stateDir + "/.guardian.json.tmp.\(getpid())"
        var obj: [String: Any] = [
            "pid": Int(getpid()),
            "started_at": startedAt,
            "updated_at": isoTimestampNow(),
            "state": isTrusted ? "running" : "waiting_tcc",
            "trusted": isTrusted,
            "mode": effectiveMode(),
            "policy_path": policyPath,
            "sweep_interval_sec": currentSweepInterval,
            "debounce_ms": cliDebounceOverride ?? policy.debounce_ms,
            "gemini_pid": Int(observedPid),
            "ax_observer_active": observer != nil,
            "approved_total": approvedTotal,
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
        let key = normalizeCircuitKey(convId: ev.conv_id, cardTitle: ev.card_title)
        let now = Date().timeIntervalSince1970
        if ev.decision == "approved" {
            approvedTotal += 1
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
                if policy.notify_on_block {
                    sendMacOSBlockNotification(
                        title: "GeminiDock Guardian 触发防死循环熔断",
                        body: "同一卡片连续点击未消失，已冷却 \(Int(policy.circuit_breaker_cooldown_sec))s"
                    )
                }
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
            CFRunLoopRemoveSource(CFRunLoopGetMain(), AXObserverGetRunLoopSource(obs), .defaultMode)
        }
        observer = nil
        observedAppElement = nil
        observedPid = 0
    }

    func cleanupResources() {
        debounceTimer?.invalidate()
        debounceTimer = nil
        retryTimer?.invalidate()
        retryTimer = nil
        sweepTimer?.invalidate()
        sweepTimer = nil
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
        if observer != nil && observedPid == pid { return }
        detachObserver()

        var obs: AXObserver?
        let err = AXObserverCreate(pid, guardianAXObserverCallback, &obs)
        guard err == .success, let created = obs else { return }
        let axApp = AXUIElementCreateApplication(pid)
        let refcon = Unmanaged.passUnretained(self).toOpaque()
        for n in GuardianController.observedNotifications {
            _ = AXObserverAddNotification(created, axApp, n as CFString, refcon)
        }
        CFRunLoopAddSource(CFRunLoopGetMain(), AXObserverGetRunLoopSource(created), .defaultMode)
        observer = created
        observedAppElement = axApp
        observedPid = pid
        writeStatusFile()
    }

    func scheduleDebouncedVisibleCheck() {
        debounceTimer?.invalidate()
        let delaySec = Double(cliDebounceOverride ?? policy.debounce_ms) / 1000.0
        debounceTimer = Timer.scheduledTimer(withTimeInterval: max(0.05, delaySec), repeats: false) { [weak self] _ in
            self?.runVisibleCheck()
        }
    }

    func runVisibleCheck() {
        refreshPolicyIfNeeded()
        isTrusted = checkAccessibilityTrustedForGemini()
        if !isTrusted {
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
            let curCid = findCurrentlySelectedConversationId(mw)
            if mode == "managed" {
                let managed = loadManagedConversationIds(stateDir: stateDir)
                guard let cid = curCid, managed.contains(cid) else { return false }
            }
            guard let card = discoverConfirmationCardInWindow(mw) else { return false }
            if isCircuitTripped(convId: curCid, cardTitle: card.title) { return false }
            if let ev = approveDiscoveredCard(
                card,
                policy: policy,
                dryRun: false,
                source: "guardian-event",
                convId: curCid,
                stateDirOverride: stateDir
            ) {
                recordApprovalEvent(ev)
                return true
            }
            return false
        }
        if executed == nil {
            retryTimer?.invalidate()
            retryTimer = Timer.scheduledTimer(withTimeInterval: 0.35, repeats: false) { [weak self] _ in
                self?.runVisibleCheck()
            }
        }
    }

    func runPeriodicSweep() {
        refreshPolicyIfNeeded()
        pruneExpiredCircuitState()
        attachObserverIfNeeded()
        lastSweepAt = isoTimestampNow()
        if !isTrusted {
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
                dryRun: false,
                respectForeground: true,
                source: "guardian-sweep",
                stateDir: stateDir,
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

    func installSignalHandlers(lockFd: Int32) {
        signal(SIGTERM, SIG_IGN)
        signal(SIGINT, SIG_IGN)
        let shutdownHandler: () -> Void = { [weak self] in
            self?.cleanupResources()
            self?.removeStatusFile()
            flock(lockFd, LOCK_UN)
            close(lockFd)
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
                self?.attachObserverIfNeeded()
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

if cmd == "guardian" {
    var modeOverride: String? = nil
    var policyPathArg: String? = nil
    var stateDirArg: String? = nil
    var sweepOverride: Double? = nil
    var debounceOverride: Int? = nil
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
        } else {
            i += 1
        }
    }

    // 不在无 TCC 权限时直接 exit(10) 导致 launchd 死循环重启；进入 waiting_tcc 零 CPU 静默等待授权后自动拉起 AXObserver
    let stateDir = resolveStateDirPath(stateDirArg)
    let policyPath = resolveDefaultPolicyPath(policyPathArg)
    try? FileManager.default.createDirectory(atPath: stateDir, withIntermediateDirectories: true)

    // 单实例进程锁
    let guardianLockPath = stateDir + "/guardian.lock"
    let gFd = open(guardianLockPath, O_CREAT | O_RDWR, 0o644)
    if gFd < 0 || flock(gFd, LOCK_EX | LOCK_NB) != 0 {
        if gFd >= 0 { close(gFd) }
        emitAndExit(JSONResult(ok: false, code: 1, error: "guardian 已在运行（\(guardianLockPath) 已被占用）"))
    }

    let controller = GuardianController(
        policyPath: policyPath,
        stateDir: stateDir,
        modeOverride: modeOverride,
        sweepOverride: sweepOverride,
        debounceOverride: debounceOverride
    )
    controller.installSignalHandlers(lockFd: gFd)
    controller.start()
    withExtendedLifetime(controller) {
        RunLoop.main.run()
    }
    controller.cleanupResources()
    controller.removeStatusFile()
    flock(gFd, LOCK_UN)
    close(gFd)
    exit(0)
}

emitAndExit(JSONResult(ok: false, code: 2, error: "未知子命令：\(cmd)"))
