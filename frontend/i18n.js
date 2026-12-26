// AgyMate lightweight bidirectional i18n engine (Simplified Chinese <-> English).
// Preserves original Chinese source text in WeakMaps so switching languages
// is instant, lossless, and works seamlessly with dynamic DOM rendering.
(function () {
  'use strict';

  const STORAGE_KEY = 'agymate-lang';

  // Exact phrase dictionary (zh-CN -> en)
  const EXACT = {
    // Document & Navigation
    'AgyMate 控制台': 'AgyMate',
    '工作区': 'Workspace',
    '快速跳转': 'Quick Find',
    '跳转视图、账号或快捷操作…': 'Jump to view, account, or action…',
    '无匹配项': 'No matches',
    '页面': 'Pages',
    '操作': 'Actions',
    '视图': 'View',
    '外观': 'Theme',
    '语言': 'Language',
    '总览': 'Overview',
    '账单': 'Billing',
    '会话': 'Sessions',
    '子代理': 'Subagents',
    '权益': 'Perks',
    '检测 CLI': 'Check CLI',
    '+ 绑定账号': '+ Link Account',
    '+ 启动 GPU': '+ Start GPU',
    '一键清场': 'Nuke VMs',
    '显存匹配': 'Check VRAM Fit',
    '部署模型': 'Deploy Model',
    '一键部署并挂载': 'Deploy & Mount',
    '后台执行': 'Run Headless',
    '开启转发': 'Start Tunnel',
    '深度体检': 'Run Audit',
    '自动识别套餐': 'Auto-detect Tier',
    'Ultra 20x ($200/月)': 'Ultra 20x ($200/mo)',
    'Ultra 5x ($100/月)': 'Ultra 5x ($100/mo)',
    'Pro ($20/月)': 'Pro ($20/mo)',
    '主导航': 'Primary navigation',
    '设置分组': 'Settings sections',
    '卡片主题': 'Card theme',
    '订阅套餐档位': 'Subscription tier',
    '每实例保留条数': 'Sessions kept per profile',
    '检测中…': 'Checking…',
    '加速卡': 'GPU',
    '加速卡规格': 'GPU Type',
    '量化精度': 'Quantization',
    'Hugging Face GGUF 仓库': 'Hugging Face GGUF repo',
    'VM 端口': 'VM port',
    '会话名': 'Session name',
    '会话名（可选）': 'Session name (optional)',
    '会话 ID（可选）': 'Session ID (optional)',
    '侧栏标题（可选）': 'Sidebar title (optional)',
    '项目目录': 'Project folder',
    '~/code 或 ~/Projects': '~/code or ~/Projects',
    '超时上限 (分钟)': 'Timeout (min)',
    '五段式质量门禁': 'Quality gate',
    '允许弹文件夹菜单建槽': 'Allow folder menu slot creation',
    '预建数量': 'Slot count',
    '高系统内存 (--high-mem)': 'High RAM (--high-mem)',
    '看门狗时长 (h)': 'Watchdog (h)',
    '看门狗最长运行 (小时)': 'Max runtime (h)',
    '空闲释放 (m)': 'Idle stop (m)',
    '空闲自动释放 (分钟)': 'Idle stop (min)',
    '上限': 'Cap',
    '底线': 'Floor',
    '可选': 'Optional',
    '复用已有会话': 'Reuse session',
    'OpenAI 模型别名': 'OpenAI model alias',
    'CPU 仅计算': 'CPU only',
    '配置中': 'Provisioning',
    '部署中': 'Deploying',
    '已完成': 'Done',
    '已失败': 'Failed',
    '已停止': 'Stopped',
    '已打开': 'Open',
    '启动中': 'Starting',
    '排队中': 'Queued',
    '工作台': 'Workbench',
    '保存并验活': 'Save & Verify',
    '重新验活': 'Re-verify',
    '清除密钥': 'Clear Key',
    '启动 VM': 'Start VM',
    '立即启动 VM': 'Launch VM',
    '进入云算力工作台': 'Open Compute Workbench',
    '独立额度池': 'Independent Quota Pools',
    'GCP 赠金与预算护栏': 'GCP Credits & Budget Guard',
    'GEMINI_API_KEY 管理': 'GEMINI_API_KEY',
    '第三方编程代理': 'Third-Party Coding Agents',
    '部署 Hugging Face GGUF': 'Deploy Hugging Face GGUF',
    '本地端口转发': 'Local Port Forwarding',
    '离线 Notebook 执行': 'Offline Notebook Execution',
    '最低显存 (GiB)': 'Min VRAM (GiB)',
    '本地端口': 'Local Port',
    'CCU 上限': 'CCU Cap',
    '高级选项': 'Advanced Options',
    '上下文长度': 'Context Length',
    '留空新开': 'New session if empty',
    '全部，逗号分隔': 'All, comma-separated',
    'HMAC-SHA256（可选）': 'HMAC-SHA256 (optional)',
    '内置 OAuth': 'Built-in OAuth',
    'Gemini.app 后台子代理': 'Gemini.app Subagents',
    '重置设置': 'Reset Settings',
    '保存变更': 'Save Changes',
    '留空复用空闲槽位': 'Reuse idle slot if empty',
    '例如：AgyMate·补单测': 'e.g. AgyMate · Tests',
    '任务书（brief.md）': 'Task Brief (brief.md)',
    '目标、文件范围与验收命令': 'Goal, file scope, and verification command',
    '派发任务': 'Dispatch Task',
    '启动 Colab GPU': 'Start Colab GPU',
    'CCU 上限 / 止损底线': 'CCU Cap / Balance Floor',
    '暂无已连接父目录': 'No connected folders',
    '暂无复用槽位': 'No reusable slots',
    '暂无任务记录': 'No task history',
    '暂无模型部署': 'No model deployments',
    '暂无运行中的 GPU': 'No running GPUs',
    '暂无端口转发': 'No port forwards',
    '未绑定账号': 'No account linked',
    '当前空闲': 'Idle',
    '本机 gcloud 预算体检': 'Local gcloud Budget Check',
    '复制命令': 'Copy Command',
    '打开 Console': 'Open Console',
    '非工作台托管实例 · 消耗 CCU 中': 'External instance · Consuming CCU',
    '7 大独立不竞争额度池心智地图': '7 Independent Non-Competing Quota Pools',
    '每月 GCP & Gemini API 领券与防反薅护栏': 'Monthly GCP / Gemini API Credits & Overcharge Guard',
    'GEMINI_API_KEY 本地安全验活与全工具分发': 'Local GEMINI_API_KEY Verification & Tool Export',
    '第三方编程代理独立池扫描': 'Third-Party Coding Agent Pilot Pool',
    '一键部署 Hugging Face GGUF 成 OpenAI 本地 API': 'One-Click Hugging Face GGUF → Local OpenAI API',
    '模型部署与离线作业': 'Model Deployments & Jobs',
    '活跃云端 GPU 与安全看门狗': 'Active Cloud GPUs & Watchdogs',
    '离线 Notebook 无头执行': 'Headless Notebook Runner',
    '体检': 'Doctor',
    '缓存': 'Storage',
    '设置': 'Settings',
    '检测环境': 'Check Env',
    '预建槽位': 'Prepare Pool',
    '+ 派发任务': '+ Dispatch',
    '派发后台任务': 'Dispatch Background Task',
    '立即后台派发': 'Dispatch Now',
    '已连接父目录': 'Connected Parent Folders',
    '关联目录': 'Connect Folder',
    '复用槽位池': 'Conversation Pool',
    '任务队列与记录': 'Task Queue & History',
    '校验挂载': 'Verify Mount',
    '编译内置助手': 'Build Helper',
    '恢复派发': 'Resume Dispatch',
    '查看结果': 'Result',
    '继续追问': 'Follow Up',
    '追问': 'Follow Up',
    '插话': 'Steer',
    '释放回池': 'Release',
    '移出池': 'Remove',
    '预建复用槽位': 'Prepare Reusable Slots',
    '开始预建': 'Create Slots',
    '启用子代理引擎': 'Enable Subagent Engine',
    '状态目录': 'State Directory',
    '单目录最大空闲槽位': 'Max Idle Slots per Mount',
    '默认任务超时 (m)': 'Default Timeout (m)',
    '自动健康重启与草稿保护': 'Auto Health Restart & Draft Guard',
    '任务完成推送': 'Notify on Task Done',
    '待人工确认预警': 'Notify on Attention Needed',
    '异常失败 / 熔断告警': 'Notify on Failure / Pause',
    '视图切换': 'Navigation',
    '展开或收起侧栏': 'Toggle sidebar',
    '币种': 'Currency',
    '计价币种': 'Currency',
    '美元 ($)': 'USD ($)',
    '人民币 (¥)': 'CNY (¥)',
    '美元': 'USD',
    '人民币': 'CNY',
    '浮窗': 'HUD',
    '同步浮窗': 'Sync HUD',
    '同步窗口浮窗': 'Sync Window HUD',
    '同步中…': 'Syncing…',
    '+ 实例': '+ Profile',
    '新建实例': 'New Profile',
    '切换外观': 'Toggle theme',
    '切换深浅外观': 'Toggle theme',
    '切换语言': 'Switch language',
    '切换中 / EN 语言': 'Switch language (中文 / EN)',
    '刷新': 'Refresh',
    '刷新数据': 'Refresh data',
    '连接中…': 'Connecting…',
    '连接中断，重连中…': 'Disconnected, reconnecting…',

    // Section headers & Overview
    '账号与配额': 'Accounts & Quotas',
    '今日消费': 'Today',
    '本月回本': 'Monthly ROI',
    '本月累计': 'This Month',
    '活跃会话': 'Active',
    '缓存命中': 'Cache Hit',
    '总 Tokens': 'Tokens',
    '15m 速率': '15m Rate',
    '进行中': 'Active',
    '上下文': 'Context',
    '历史检索': 'History',
    '自动修复': 'Auto Fix',
    '注入窗口': 'CDP Targets',
    '模型': 'Models',
    '最近调用': 'Recent Calls',
    '26 周活跃': '26-Week Activity',
    'Colab 算力': 'Colab Compute',
    '余额': 'Balance',
    '速率': 'Rate',
    '算力': 'GPUs',
    '巡检': 'Check',
    '+ 绑定': '+ Link',
    '重连': 'Re-auth',
    '隐藏': 'Hide',
    '聚焦': 'Focus',
    '自愈': 'Heal',
    '扫描': 'Scan',
    '清理': 'Clean',
    '重置': 'Reset',
    '保存': 'Save',
    '创建': 'Create',
    '常规与计价': 'General & Pricing',
    '窗口浮窗': 'Window HUD',
    '通知': 'Notifications',
    '界面': 'Interface',
    '强调色': 'Accent',
    '纯墨单色': 'Obsidian',
    '陶土红': 'Terracotta',
    '钴蓝': 'Cobalt',
    '森林绿': 'Forest',
    '靛蓝': 'Indigo',
    '绯红': 'Crimson',
    '信息密度': 'Density',
    '紧凑': 'Compact',
    '标准': 'Default',
    '宽松': 'Spacious',
    '界面动效': 'Motion',
    '极速 (0ms)': 'Instant (0ms)',
    '独立额度池，互不挤占': 'Independent non-competing pools',
    '127.0.0.1 回环 · VM 看门狗保护': '127.0.0.1 loopback · VM watchdog',
    '计价与阈值': 'Pricing & Alerts',
    '计价口径': 'Pricing Mode',
    '默认币种': 'Currency',
    'USD / CNY 汇率': 'USD / CNY Rate',
    '月订阅基准 ($)': 'Monthly Sub ($)',
    '填 0 自动按套餐估算回本': '0 auto-estimates from plan',
    '低配额预警 (%)': 'Low Quota Alert (%)',
    '上下文预警 (%)': 'Context Alert (%)',
    '客户端注入': 'Window Injection',
    '后台保持与运行窗口连接': 'Stay connected to running windows',
    '窗口监控浮窗': 'Window HUD',
    '停靠位置': 'Corner',
    '生效实例': 'Instances',
    '留空默认全部，逗号分隔': 'Empty = all, comma-separated',
    '发送测试': 'Send Test',
    '启用 Telegram': 'Enable Telegram',
    '完成门槛 (s)': 'Min Duration (s)',
    '超时告警 (s)': 'Stuck Timeout (s)',
    '任务完成提醒': 'On Task Stop',
    '异常中断告警': 'On Error',
    '低配额提醒': 'On Low Quota',
    '启用 Webhook': 'Enable Webhook',
    '地址': 'URL',
    '格式': 'Format',
    '签名密钥': 'Secret',
    'HMAC-SHA256，可选': 'Optional HMAC-SHA256',
    '留空不签名': 'Optional',
    '启用算力监控': 'Enable Monitoring',
    '轮询间隔 (s)': 'Poll Interval (s)',
    '月额度基准': 'Monthly CCU',
    '挂机告警 (m)': 'Idle Alert (m)',
    '低余额预警线': 'Low CCU Alert',
    'CLI 路径': 'CLI Path',
    '跟随系统': 'System',
    '右上角': 'Top Right',
    '自动识别': 'Auto',
    '精简隔离': 'Minimal',
    '标识': 'ID',
    '备注': 'Label',
    '工作账号': 'Work',
    '目录隔离': 'Isolation',
    '初始配置': 'Config Source',
    '同步 MCP': 'Sync MCP',
    '创建后启动': 'Launch Now',
    '确认操作': 'Confirm',
    '详情': 'Details',
    '总占用': 'Total',
    '可释放': 'Reclaimable',
    '保留条数': 'Keep',
    '已扫描': 'Scanned',
    '可清理': 'Cleanable',
    '搜索会话…': 'Search sessions…',
    '暂无账号': 'No accounts yet',
    '暂无进行中会话': 'No active sessions',
    '暂无活跃上下文': 'No active context',
    '暂无历史会话': 'No sessions yet',
    '未找到匹配会话': 'No matching sessions',
    '暂无调用记录': 'No calls yet',
    '暂无体检项': 'No checks yet',
    '暂无 CDP 注入窗口': 'No CDP targets',
    '暂无缓存记录': 'No cached sessions',
    '未绑定 Colab 账号': 'No Colab accounts linked',
    '未命名': 'Untitled',
    '运行': 'Running',
    'Gemini 周': 'Gemini W',
    'Claude 周': 'Claude W',
    'Gemini 日': 'Gemini D',
    'Claude 日': 'Claude D',
    '7天': '7d',
    '5h': '5h',
    '导出 CSV': 'Export CSV',
    '速度': 'Speed',
    '费用': 'Cost',
    '窗口': 'Window',
    '对话库': 'DB',
    '总计': 'Total',
    '状态': 'Status',
    '在线 · 账单': 'Online · Billing',
    '离线 · 账单': 'Offline · Billing',
    '推荐切换': 'Recommended',
    '待命已满': 'Standby 100%',
    '复制交接': 'Copy Handoff',
    '复制最新会话交接简报': 'Copy Latest Session Handoff',
    '交接': 'Handoff',
    '实例窗口': 'Windows',
    '导出最近会话脱敏交接简报到剪贴板': 'Copy redacted handoff brief of the latest active session',
    '暂无可交接的活跃会话': 'No active session available for handoff',
    '生成中…': 'Generating…',
    '未绑定': 'Unlinked',
    '视图 · 1': 'View · 1',
    '视图 · 2': 'View · 2',
    '视图 · 3': 'View · 3',
    '视图 · 4': 'View · 4',
    '视图 · 5': 'View · 5',
    '视图 · 6': 'View · 6',
    '视图 · 7': 'View · 7',
    '视图 · 8': 'View · 8',
    '视图 · 9': 'View · 9',
    '操作 · R': 'Action · R',
    '暂无可清理的缓存': 'No cleanable cache',
    '清理历史缓存': 'Clean Cache',
    '保留活跃及最近会话，仅移除早期闲置缓存，清理后不可恢复。': 'Keeps active and recent sessions; removes older cache permanently.',
    '停止实例': 'Stop Profile',
    '删除实例': 'Delete Profile',
    '将移除该隔离实例的配置与目录，此操作不可撤销。': 'Removes profile config and directory permanently.',
    '关闭该隔离窗口，可随时重启。': 'Closes this sandbox window; restart anytime.',
    '当前仍有活跃任务，停止将直接关闭窗口。': 'Active task running; stopping closes the window immediately.',
    '全池清场': 'Nuke All VMs',
    '终止云端实例': 'Terminate Cloud VMs',
    '将终止所有运行中与孤儿虚拟机，未保存的内存数据将丢失。': 'Terminates active and orphan VMs; unsaved RAM state will be lost.',
    '隐藏账号': 'Hide Account',
    '解绑账号': 'Unbind Account',
    '隐藏该钥匙串账号的 Colab 卡片。': 'Hide this keychain account card from Overview.',
    '移除本地授权凭据，后续可重新绑定。': 'Removes local OAuth token; you can re-link anytime.',

    // Section headers & Overview (legacy aliases)
    '在线实例': 'Online Instances',
    '今日消耗': 'Today Spend',
    '今日账单': 'Today Spend',
    '今日调用': 'Today Calls',
    '订阅回本': 'Subscription ROI',
    '缓存命中率': 'Cache Hit Rate',
    '缓存节省': 'Cache Saved',
    '近15分钟速率': '15m Burn Rate',
    '活跃上下文': 'Active Context',
    '上下文水位': 'Context Windows',
    '历史会话检索': 'Conversation Search',
    '历史会话缓存': 'Session Cache',
    '环境健康检查': 'Environment Health',
    '窗口注入目标': 'CDP Injection Targets',
    '按模型统计': 'By Model',
    '按账号统计': 'By Account',
    '最近调用明细': 'Recent Calls',
    '近 26 周活跃热力图': '26-Week Activity Heatmap',
    '云算力巡检': 'Colab Compute Pool',
    '云算力池': 'Colab Compute Pool',

    // Time presets & Filters
    '统计区间': 'Time Range',
    '数据源': 'Source',
    '今日': 'Today',
    '昨日': 'Yesterday',
    '近5小时': 'Last 5h',
    '近5h': '5h',
    '近7天': 'Last 7d',
    '本月': 'This Month',
    '全部': 'All Time',
    '全部时间': 'All Time',
    '账号': 'Account',
    '全部账号': 'All Accounts',
    '口径': 'Pricing',
    '标准 + 缓存': 'Std + Cache',
    '优惠 + 缓存': 'Promo + Cache',
    '标准无缓存': 'Std (No Cache)',
    '优惠无缓存': 'Promo (No Cache)',
    '导出账单': 'Export CSV',
    '按账号或客户端实例筛选账单': 'Filter billing by account or instance',
    '切换官方标准或优惠费率计价口径': 'Switch standard or promo pricing mode',
    '导出当前筛选条件下的账单明细 CSV': 'Export filtered telemetry to CSV',
    '按5分钟': '5m buckets',
    '按15分钟': '15m buckets',
    '按小时': 'Hourly',
    '按天': 'Daily',
    '按月': 'Monthly',
    '输入': 'Input',
    '输出': 'Output',

    // Table headers
    '时间': 'Time',
    '速度 · 首字': 'Speed · TTFT',
    '等值费用': 'Est. Cost',
    '等效费用': 'Est. Cost',
    '实例': 'Instance',
    '端口': 'Port',
    '窗口标题': 'Window Title',
    '监控浮窗': 'Window HUD',
    '诊断操作': 'Actions',
    '账号 / 实例': 'Account / Instance',
    '会话标题 / 标识': 'Session Title / ID',
    '推理缓存': 'Brain Cache',
    '会话库': 'Session DB',
    '合计占用': 'Total Size',
    '清理策略': 'Policy',

    // v0.6 Project Billing, Forensics, Export & Recap
    '缓存读取': 'Cache',
    '昨日消费': 'Yesterday Spend',
    '近5小时消费': 'Last 5h Spend',
    '近7天消费': 'Last 7d Spend',
    '本月消费': 'This Month Spend',
    '全部时间消费': 'All-Time Spend',
    '分享卡片': 'Share Recap',
    '全部项目': 'All Projects',
    '未关联工作区': 'Unassigned Workspace',
    '查看全部项目': 'All Projects',
    '项目': 'Projects',
    '所属项目': 'Project',
    '配额恢复提醒': 'On Quota Refill',
    '耗尽重置后自动通知恢复可用': 'Notify when a depleted pool refills',
    '可选外部编排器，留空仅用内置 OAuth': 'Optional external CLI; leave empty for built-in OAuth',
    '留空仅用内置 OAuth': 'Leave empty for built-in OAuth',
    '账单复盘卡片': 'Usage Recap Card',
    '纯本地生成 · 不含邮箱与路径': 'Generated locally · No emails or paths',
    '暖纸浅色': 'Light',
    '炭灰深色': 'Dark',
    '纯净浅色': 'Pure Light',
    '曜石深色': 'Obsidian Dark',
    '打开完整窗口': 'Open full window',
    '隐藏项目名称': 'Hide project names',
    '下载 SVG': 'Download SVG',
    '下载 PNG': 'Download PNG',
    '复制图片': 'Copy Image',
    'SVG 复盘卡片已下载': 'SVG recap downloaded',
    'PNG 复盘卡片已下载': 'PNG recap downloaded',
    '复盘卡片已复制到剪贴板': 'Recap image copied to clipboard',
    '上下文法医诊断': 'Context Forensics',
    '最吃上下文的工具排行': 'Top Context-Heavy Tools',
    '峰值上下文': 'Peak Context',
    '膨胀拐点': 'Spikes',
    '缓存断崖': 'Cache Busts',
    '估算缓存浪费': 'Est. Cache Waste',
    '健康': 'Healthy',
    '关注': 'Watch',
    '偏高': 'Critical',
    '脱敏路径与密钥': 'Redact paths & secrets',
    '精简 Markdown': 'Digest MD',
    '完整 Markdown': 'Full MD',
    '复制交接简报': 'Copy Handoff',
    '交接简报': 'Handoff prompt',
    '会话法医与导出': 'Forensics & Export',
    '点击任意调用或会话查看法医详情': 'Click any call or session for forensics',
    '点击任意调用或会话查看详情': 'Click any call or session for details',
    '膨胀': 'Spike',
    '压缩': 'Compact',
    '切换模型': 'Model switch',
    '缓存超时过期': 'Cache TTL',
    '上下文压缩': 'Compaction',
    '系统前缀变动': 'Prefix change',
    '缓存失效': 'Cache miss',
    '最近轮次出现缓存命中断崖，建议尽快执行 /compact 止损。': 'Recent prompt-cache drop detected — consider running /compact soon.',
    '当前上下文体量偏高，建议执行 /compact 释放窗口并降低每轮边际费用。': 'Context size is high — consider running /compact to cut per-turn cost.',
    '连续多轮未压缩且上下文较长，建议执行 /compact 保持响应轻盈。': 'Long uncompacted thread — consider running /compact to keep turns lean.',
    '建议适时执行 /compact 保持上下文轻盈。': 'Consider running /compact to keep context lean.',

    // Status & Badges
    '运行中': 'Running',
    '待确认': 'Waiting',
    '空闲': 'Idle',
    '在线空闲': 'Online · Idle',
    '离线': 'Offline',
    '离线快照': 'Cached Snapshot',
    '正常': 'Healthy',
    '警告': 'Warning',
    '异常': 'Error',
    '运行异常': 'Error',
    '配额正常': 'Healthy',
    '配额': 'Quota',
    '5小时': '5h',
    '周配额': 'Weekly',
    '日配额': 'Daily',
    '月配额': 'Monthly',
    '即将重置': 'Resetting soon',
    '周期已重置': 'Cycle reset',
    '即将耗尽': 'Depleting soon',
    '当前周期暂不适用': 'Not applicable in current cycle',
    '建议压缩': 'Compact soon',
    '已加载': 'Loaded',
    '已就绪': 'Ready',
    '已挂载就绪': 'HUD Active',
    '已成功注入': 'Injected',
    '待注入': 'Pending',
    '未注入': 'Not Injected',
    '未挂载': 'Not Mounted',
    '未开 CDP': 'No CDP',
    '需重启': 'Restart',
    '未开启': 'Disabled',
    '未运行': 'Stopped',
    '待配置': 'Not Configured',
    '需重新授权': 'Re-auth Required',
    '需重连': 'Reconnect Required',
    '消耗中': 'Burning',
    '孤儿实例': 'Orphan VM',
    '孤儿残留实例': 'Orphan VM',
    '受保护保留': 'Protected',
    '可安全清理': 'Cleanable',
    '系统钥匙串': 'Keychain',
    '网页授权': 'Web OAuth',
    '宿主': 'Host',
    '宿主实例': 'Host Instance',
    '主窗口': 'Main',
    '隔离': 'Isolated',
    '隔离实例': 'Isolated Profile',
    'Ultra 套餐': 'Ultra Plan',
    'Pro 套餐': 'Pro Plan',
    '团队套餐': 'Team Plan',
    '免费版': 'Free Plan',

    // Actions & Buttons
    '搜索': 'Search',
    '搜索会话标题、路径或对话内容…': 'Search session titles, workspace paths, or content…',
    '按账号筛选会话': 'Filter sessions by account',
    '安全修复': 'Safe Fix',
    '自动修复常见的钩子配置与目录权限问题': 'Auto-fix common hooks, symlinks, and launcher issues',
    '重注浮窗': 'Re-inject HUD',
    '立即重新扫描客户端窗口并注入监控浮窗': 'Rescan windows and re-inject HUD immediately',
    '+ 新建实例': '+ New Profile',
    '+ 新建隔离实例': '+ New Isolated Profile',
    '+ 绑定云算力账号': '+ Link Colab Account',
    '保留': 'Keep',
    '每个实例保留最近会话条数': 'Recent sessions to keep per instance',
    '每个客户端实例保留最近活跃的会话条数': 'Number of recent active sessions preserved per instance',
    '按账号或实例筛选缓存列表': 'Filter cache list by account or instance',
    '重新扫描': 'Rescan',
    '清理缓存': 'Clean Cache',
    '安全清理早期历史会话文件，自动保护正在运行与最近活跃的会话': 'Safely reclaim old session files while protecting active and recent conversations',
    '立即清理': 'Clean Now',
    '立即重新注入': 'Re-inject Now',
    '置顶': 'Focus',
    '启动': 'Launch',
    '停止': 'Stop',
    '修复': 'Heal',
    '删除': 'Delete',
    '查看详情': 'Inspect',
    '查看异常': 'Inspect Error',
    '清场': 'Nuke VMs',
    '全部清场': 'Nuke All',
    '解绑': 'Unbind',
    '隐藏卡片': 'Hide Card',
    '重新读取': 'Reload',
    '保存设置': 'Save Settings',
    '保存中…': 'Saving…',
    '处理中…': 'Working…',
    '执行中…': 'Running…',
    '正在创建…': 'Creating…',
    '正在停止…': 'Stopping…',
    '正在删除…': 'Deleting…',
    '正在清理…': 'Cleaning…',
    '正在清场…': 'Terminating…',
    '取消': 'Cancel',
    '确认': 'Confirm',
    '知道了': 'Got It',
    '关闭': 'Close',
    '关闭 (Esc)': 'Close (Esc)',
    '关闭弹窗': 'Close dialog',
    '立即创建': 'Create Profile',
    '在新窗口打开': 'Open in New Tab',
    '稍后处理': 'Later',
    '复制': 'Copy',
    '已复制': 'Copied',
    '发送测试消息': 'Send Test',
    '测试 Webhook': 'Test Webhook',
    '将该客户端窗口置于前台': 'Bring window to front',
    '拉起该隔离客户端实例': 'Launch isolated profile',
    '安全关闭该客户端实例': 'Stop isolated profile',
    '检查并修复实例软链与钩子': 'Heal profile locks and symlinks',
    '移除该隔离实例': 'Delete isolated profile',

    // Settings groups & fields
    '界面与语言': 'Interface & Language',
    '界面语言': 'Interface Language',
    '切换控制台、原生插件与窗口浮窗的显示语言': 'Display language for Dashboard, MCP App, and Window HUD',
    '跟随系统（推荐）': 'Auto (System)',
    '简体中文': '简体中文',
    '窗口浮窗与注入': 'Window HUD & CDP Injection',
    '自动注入守护': 'CDP Watcher Daemon',
    '后台持续探测运行中的客户端窗口并自动保持连接': 'Continuously detect running windows and maintain HUD sync',
    '启用窗口监控浮窗': 'Enable Window HUD',
    '在客户端窗口内显示实时配额、上下文水位与今日消耗': 'Show live quota, context usage, and daily spend inside Antigravity windows',
    '浮窗默认位置': 'Default HUD Corner',
    '新窗口首次挂载或归位时的默认停靠角落': 'Default anchor corner for newly attached or reset HUD',
    '右上角（推荐）': 'Top Right (Recommended)',
    '右下角': 'Bottom Right',
    '左上角': 'Top Left',
    '左下角': 'Bottom Left',
    '浮窗实例白名单': 'HUD Instance Allowlist',
    '留空默认对全部实例生效，多个实例用英文逗号分隔': 'Leave empty for all instances, or comma-separate IDs',
    '全部实例': 'All instances',

    '消息通知（Telegram）': 'Notifications (Telegram)',
    '启用消息推送': 'Enable Telegram Alerts',
    '通过机器人实时接收任务完成、卡顿与低配额提醒': 'Receive completion, approval-wait, and low-quota alerts via Telegram Bot',
    '机器人令牌': 'Bot Token',
    '在 @BotFather 创建机器人后获取的访问凭据': 'Token obtained from @BotFather',
    '接收会话标识': 'Chat ID',
    '接收通知的个人或群组数字编号': 'Numeric user or group Chat ID',
    '完成通知耗时门槛（秒）': 'Min Duration for Stop Alert (s)',
    '仅当任务执行时长达到该秒数时才推送完成通知': 'Only notify task completion if duration reaches this threshold',
    '待确认超时告警（秒）': 'Approval Wait Timeout (s)',
    '会话停留在等待人工确认超过该秒数时推送提醒': 'Notify if a session stays waiting for confirmation longer than this',
    '任务完成通知': 'Notify on Task Stop',
    '运行异常中断告警': 'Notify on Task Error',
    '配额低水位预警': 'Notify on Low Quota',

    '通用 Webhook 通知（Slack / Discord / 飞书 / 钉钉 / Bark）': 'Universal Webhook (Slack / Discord / Feishu / DingTalk / Bark)',
    '启用 Webhook 推送': 'Enable Webhook Alerts',
    '与上方通知条件共享触发规则，可按 URL 自动适配主流平台格式': 'Shares alert triggers above and auto-formats payload by URL host',
    'Webhook 地址': 'Webhook URL',
    '支持 Slack、Discord、飞书、钉钉、企业微信、Bark 或自定义 HTTP(S) 接口': 'Supports Slack, Discord, Feishu, DingTalk, WeCom, Bark, or custom HTTP(S)',
    '负载格式': 'Payload Format',
    '默认自动根据域名识别目标平台 JSON 负载结构': 'Auto-detect JSON format from target hostname',
    '自动识别（推荐）': 'Auto-detect (Recommended)',
    '标准 JSON': 'Generic JSON',
    '飞书 / Lark': 'Feishu / Lark',
    '钉钉': 'DingTalk',
    '企业微信': 'WeCom',
    '签名密钥（可选）': 'Signing Secret (Optional)',
    '填写后将在请求头附带 X-AgyMate-Signature (HMAC-SHA256)': 'Adds X-AgyMate-Signature (HMAC-SHA256) header when set',
    '留空则不签名': 'Optional HMAC secret',

    '计价口径与预警阈值': 'Pricing & Alert Thresholds',
    '默认计费口径': 'Default Pricing Mode',
    '用于折算每次模型调用与缓存命中的等效账单金额': 'Rate card used to estimate API value and cache savings',
    '默认展示币种': 'Display Currency',
    '控制台与桌面浮窗默认使用的货币符号': 'Currency used across Dashboard and HUD',
    '美元兑人民币汇率': 'USD → CNY Exchange Rate',
    '切换为人民币计价时的折算汇率': 'Conversion rate when displaying CNY',
    '月度订阅费基准（美元）': 'Monthly Subscription Baseline (USD)',
    '填 0 则根据在线账号套餐自动估算本月回本倍数': '0 auto-infers Pro ($20) / Ultra ($200) for ROI calculation',
    '配额低水位预警（%）': 'Low Quota Warning (%)',
    '模型配额剩余百分比低于此阈值时高亮提醒': 'Highlight & alert when remaining quota drops below this %',
    '上下文压缩预警（%）': 'Context Compaction Warning (%)',
    '单次会话上下文占用超过此百分比时建议压缩': 'Warn to compact when context window exceeds this %',

    '云算力巡检（Colab）': 'Cloud Compute Pool (Google Colab)',
    '启用云算力监控': 'Enable Colab Monitoring',
    '在总览页实时展示算力点余额、活跃时长与孤儿实例预警': 'Track CCU balance, burn rate, and orphan VMs on Overview',
    '巡检轮询间隔（秒）': 'Poll Interval (s)',
    '后台刷新云端算力状态的周期': 'Background polling period for Colab status',
    '月度算力基准': 'Monthly CCU Allowance',
    '用于展示剩余算力进度条的月度总额度（如 2000）': 'Reference monthly CCU pool for progress display (e.g. 2000)',
    '长时挂机告警（分钟）': 'Long-Running VM Alert (min)',
    '云端虚拟机连续运行超过此时长时高亮提醒': 'Alert when a cloud VM runs continuously past this duration',
    '算力余额预警线': 'Low CCU Warning Threshold',
    '剩余算力点低于该数值时触发低余额提醒': 'Alert when CCU balance falls below this value',
    '本地巡检工具路径': 'Optional Local CLI Path',
    '可选本地命令行工具路径，未安装时仍可通过网页授权绑定': 'Optional local colab-safe path; Web OAuth works standalone',

    // Create Profile & Confirm Modals
    '新建多开隔离实例': 'New Isolated Profile',
    '分配独立配置目录与调试端口，支持多账号并行在线': 'Create a sandboxed data & config directory for parallel accounts',
    '实例标识': 'Profile ID',
    '字母或数字开头，可含点、连字符与下划线': 'Alphanumeric start; allows letters, digits, ., -, _',
    '显示备注': 'Display Label',
    '展示在卡片与筛选菜单中的易读名称': 'Friendly label shown on cards and filters',
    '主力工作账号': 'Work Account',
    '目录共享策略': 'Symlink Isolation Policy',
    '控制新实例与宿主机配置目录的隔离程度': 'Controls which home directories are symlinked into the sandbox',
    '精简隔离（推荐）': 'Minimal Isolation (Recommended)',
    '完整继承': 'Full Symlinks',
    '空白沙盒': 'Empty Sandbox',
    '初始配置来源': 'Initial Config Source',
    '脱敏继承可保留编辑器习惯并清除原账号登录态': 'Copies editor preferences while stripping credentials',
    '宿主机脱敏继承': 'Sanitized Host Inheritance',
    '空白初始化': 'Clean Defaults',
    '同步扩展服务（MCP）': 'Sync MCP Servers',
    '自动复制工具服务列表并剥离硬编码敏感凭据': 'Copy MCP server list with secret env/headers redacted',
    '创建完成后立即启动': 'Launch Immediately',
    '自动拉起新客户端窗口以便登录新账号': 'Automatically open the new sandbox window for sign-in',
    '请确认操作': 'Please Confirm',
    '详情信息': 'Details',
    '说明': 'Info',

    // Empty states & Details
    '暂未发现客户端账号': 'No Antigravity Accounts Detected',
    '请先启动 Antigravity 客户端，或点击下方按钮创建多开隔离实例': 'Start Antigravity, or click below to create an isolated multi-account profile',
    '当前没有活跃会话': 'No Active Sessions',
    '当客户端正在执行对话任务或等待人工确认时，会在此处实时显示进度': 'Live progress appears here when Antigravity runs tasks or waits for approval',
    '暂无活跃上下文窗口': 'No Active Context Windows',
    '客户端启动并加载会话后，将自动展示实时上下文水位与构成占比': 'Real-time context window usage and breakdown appear once a conversation loads',
    '暂无历史会话记录': 'No Conversations Found',
    '本地会话数据库产生记录后可在此全文检索': 'Full-text search becomes available once local conversation databases exist',
    '未找到匹配的会话记录': 'No Matching Conversations',
    '请尝试更换搜索关键词，或将右侧筛选切换为「全部账号」': 'Try another keyword or switch the account filter to All Accounts',
    '暂无调用明细': 'No Call Records',
    '暂无模型统计': 'No Model Usage',
    '暂无账号统计': 'No Account Usage',
    '暂无趋势数据': 'No Trend Data',
    '暂无体检项目': 'No Health Checks Yet',
    '暂无本地缓存条目': 'No Cached Sessions',
    '暂无多轮记录': 'No Turn History',
    '暂无运行中的 CDP 注入目标窗口（Antigravity 2.33+ 已关闭默认 CDP 端口，可直接使用插件 MCP App 或 Web 控制台）': 'No active CDP targets (Antigravity 2.33+ disables default CDP; use the native MCP App or Web Console)',
    '当前无活跃虚拟机': 'No active cloud VMs',
    '暂未绑定云算力账号': 'No Colab accounts linked yet',
    '绑定 Google 账号后可实时巡检算力点余额、燃烧速率与残留孤儿虚拟机，防止忘记关机白扣配额': 'Link a Google account to monitor CCU balance, burn rate, and orphan VMs',
    '上下文 /context 与遥测详情': 'Context & Telemetry Inspector',
    '历史会话详情': 'Session Details',
    '模型调用详情': 'Model Call Details',
    '窗口注入诊断详情': 'CDP Target Diagnostics',
    '会话标题': 'Session Title',
    '会话标识': 'Conversation ID',
    '所属账号': 'Account',
    '所属实例': 'Instance',
    '工作区目录': 'Workspace',
    '工作区路径': 'Workspace Path',
    '当前模型': 'Model',
    '调用模型': 'Model',
    '容量水位': 'Context Usage',
    '对话步数': 'Steps',
    '最后活跃': 'Last Active',
    '生成速度 · TTFT': 'Decode Speed · TTFT',
    '输入量': 'Input Tokens',
    '输出量': 'Output Tokens',
    '远程端口': 'CDP Port',
    '页面地址': 'Page URL',
    '系统设置已保存生效': 'Settings saved',
    '已重新读取当前配置': 'Configuration reloaded',
    '测试通知已发送，请检查接收会话': 'Test notification sent',
    'Webhook 测试推送已发送': 'Webhook test sent',
    '云算力状态已更新': 'Colab status refreshed',
    '缓存目录扫描完成': 'Cache scan complete',
    '环境检查无异常，无需变更': 'Environment is healthy; no fixes needed',
    '已在浏览器打开 Google 授权页，授权完成后将自动同步': 'Opened Google OAuth in your browser; syncing automatically upon completion',
    '无法连接本地后台服务，请确认 AgyMate 服务正在运行': 'Cannot connect to local AgyMate Hub; check `agymate service status`',

    // Context breakdown categories
    '系统与工具': 'System & Tools',
    '规则/技能/MCP': 'Rules / Skills / MCP',
    '对话消息': 'Conversation Messages',
    '对话消息历史': 'Conversation History',
    '历史上下文': 'History Context',
    '工作区上下文': 'Workspace Context',
    '工作区环境信息': 'Workspace Info',
    '工具定义': 'Tool Definitions',
    '内置工具定义': 'Built-in Tools',
    '工具输出': 'Tool Output',
    '工具返回结果': 'Tool Results',
    '模型与思考': 'Model & Thinking',
    '模型回复': 'Model Response',
    '模型生成': 'Model Generation',
    '用户与对话': 'User & Dialog',
    '用户输入': 'User Input',
    '系统指令': 'System Instructions',
    '系统提示词': 'System Prompt',
    '扩展工具 (MCP)': 'MCP Tools',
    '扩展工具服务': 'MCP Servers',
    '技能指令': 'Skills',
    '自定义规则': 'Custom Rules',
    '用户全局规则': 'Global Rules',
    '长期记忆': 'Memory',
    '代码上下文': 'Code Context',
    '文件上下文': 'File Context',
    '引用文件': 'Referenced Files',
    '未分类项': 'Other',
    '其他内容': 'Other',
    '其他开销': 'Overhead',
    '协议开销': 'Protocol Overhead',
    '未命名会话': 'Untitled Session',
    '未知模型': 'Unknown Model',
    '无工作区路径': 'No workspace',
    '未绑定工作区': 'No workspace',
    '账号串号': 'Account Leak',
    '共享钥匙串': 'Shared Keychain',
    '系统默认': 'System Default',
    '独立空间': 'Isolated',
    '外部实例': 'External',
    '开启浮窗': 'Enable HUD',
    '无浮窗': 'No HUD',
    '待同步': 'Update Pending',
    '待重启': 'Restart Required',
    '同步更新': 'Sync Update',
    '重启更新': 'Restart & Update',
    '一键同步': 'Sync All',
    '同步并重启': 'Sync & Restart',
    '恢复更新前窗口': 'Restore Windows',
    '重启并开启浮窗': 'Restart to Enable HUD',
    '重启开启浮窗': 'Restart & Enable HUD',
    '重启中…': 'Restarting…',
    '优雅重启该窗口以启用窗口悬浮窗': 'Gracefully restart this window to enable HUD',
    '该窗口未开启 CDP 调试口，点击「开启浮窗」即可优雅重启并启用窗口悬浮窗': 'CDP port disabled on this window. Click "Enable HUD" to gracefully restart with HUD enabled.',
    '未开 CDP（点击「开启浮窗」重启启用）': 'No CDP (click "Enable HUD" to restart)',
    '当前仍有活跃任务，优雅重启会先关闭该窗口再重新打开（不会影响其他实例窗口与登录态）。': 'Active task running. Graceful restart closes and reopens only this window (other profiles and sign-ins stay intact).',
    '将优雅退出并重新打开该窗口以启用窗口悬浮窗，不会影响其他实例窗口与登录态。': 'Gracefully closes and reopens only this window with HUD enabled; other profiles and sign-ins stay intact.',
    '沙盒仍软链宿主钥匙串，Antigravity >= 2.36 启动后会串号，请点击自愈或安全修复': 'Sandbox still symlinks host Keychains (leaks main account on Antigravity >= 2.36). Run Heal or Safe Fix.',
    '仍软链宿主钥匙串（请执行自愈或安全修复）': 'Still symlinks host Keychains (run Heal or Safe Fix)',

    // Colab Workbench (Phase 4 EN completeness)
    '总 CCU 余额': 'CCU Balance',
    '实时燃速': 'Burn Rate',
    '活跃云端 GPU': 'Active Cloud GPUs',
    '台': 'VMs',
    '本地挂载端点': 'Local Endpoints',
    '条': 'active',
    '复制安装命令': 'Copy Install Cmd',
    '重新检测': 'Recheck',
    '未装 google-colab-cli': 'google-colab-cli missing',
    '需安装 google-colab-cli (>=0.8.1) 与 SSH 客户端': 'google-colab-cli (>=0.8.1) & SSH required',
    '安装后执行 colab login 即可挂载云端模型。': 'Install and run `colab login` to mount cloud models.',
    '复制 Base URL': 'Copy Base URL',
    '复制配置': 'Copy Env',
    '复制 curl': 'Copy curl',
    '打开产物目录': 'Open Outputs',
    '打开 Web 对话': 'Open Web UI',
    '停止并释放 VM': 'Stop & Release',
    '+2h 续时': '+2h Extend',
    '填转发': 'Use in Tunnel',
    '停止计费': 'Stop VM',
    '受管会话': 'Managed session',
    '外部运行中': 'External Active',
    '孤儿 VM': 'Orphan VM',
    'SSH 回环转发': 'SSH loopback tunnel',
    '复制地址': 'Copy URL',
    '打开': 'Open',
    '关闭隧道': 'Close Tunnel',
    'Gemma 3 27B IT (多模态)': 'Gemma 3 27B IT (Multimodal)',
    'Qwen3 0.6B (极速连通测试)': 'Qwen3 0.6B (Smoke Test)',
    'MoE 3B 激活速度极快，L4 24GB 可跑 Q4_K_M / A100 40GB 可跑 Q8_0，适合代码与推理主力': 'Fast MoE (3B active); Q4_K_M on L4 24GB / Q8_0 on A100 40GB for coding & reasoning.',
    '全参数 32B 模型，A100 40GB 自动选 Q6_K/Q4_K_M，A100 80GB 满血 Q8_0': 'Dense 32B; auto Q6_K/Q4_K_M on A100 40GB, Q8_0 on A100 80GB.',
    '擅长复杂逻辑推理与数学推导，A100 40G/80G 流畅托管': 'Strong reasoning & math; runs smoothly on A100 40G/80G.',
    'Google 开源旗舰多模态模型，自动挂载 mmproj 视觉编码器': 'Google open multimodal flagship; auto-mounts mmproj vision encoder.',
    'L4 24GB 满载高量化，CCU 消耗仅为 A100 的约 1/3': 'High quant on L4 24GB at ~1/3 the CCU cost of A100.',
    '仅 ~600MB，30 秒内完成下载启动与本地 OpenAI API 端到端验证': '~600MB; fast 30s download & local OpenAI API smoke test.',

    // Perks (Phase 4 EN completeness)
    'Antigravity 主力等值': 'Antigravity API Equiv.',
    'Colab 云算力消耗': 'Colab Compute Used',
    'GCP/API 月度赠金': 'GCP/API Monthly Credit',
    'GeminiDock 后台分流': 'GeminiDock Offload',
    '各独立权益池贡献占比': 'Contribution by independent pool',
    '已激活': 'Active',
    '待操作': 'Action Needed',
    '待加护栏': 'Needs Guard',
    '可启用': 'Available',
    '✓ 已打卡': '✓ Claimed',
    '打卡本月已领': 'Mark Claimed',
    '标记已用': 'Mark Used',
    '✓ 已确认': '✓ Confirmed',
    '标记完成': 'Mark Done',
    '前往': 'Go',
    '查看配额总览': 'View Quotas',
    '打开派单工作台': 'Open Subagents',
    '打开 AI Studio 领券': 'Open AI Studio',
    '查看开发者计划': 'Developer Program',
    '打开 Jules 控制台': 'Open Jules',
    '打开 Flow 创意工坊': 'Open Flow',
    '前往 AI Studio': 'Open AI Studio',
    '确认已激活': 'Confirm Activated',
    '打开 GCP 预算页': 'Open GCP Budgets',
    '1. Antigravity 主力编程配额': '1. Antigravity Primary Quota',
    '2. Gemini.app 桌面 Task 后台代理': '2. Gemini.app Task Subagents',
    '3. Google Colab 免费云端 GPU 算力': '3. Google Colab Cloud GPUs',
    '4. GCP 与 API 月度赠金': '4. GCP & API Monthly Credits',
    '4. 每月 GCP & Gemini API 开发者赠金': '4. GCP & API Monthly Credits',
    '5. 第三方编程代理独立额度池': '5. Third-Party Agent Pilot Pool',
    '6. Google Jules 异步云端编程代理': '6. Google Jules Async Agent',
    '7. 生态权益': '7. Ecosystem Perks',
    '7. 全家桶生态权益（Gemini CLI / Flow / 30TB）': '7. Ecosystem Perks',
    '月末余量策略因订阅周期而异，建议保持高频使用': 'Monthly rollover depends on billing cycle; use regularly.',
    '单笔月度赠金有效期 12 个月，逾期清零': 'Each monthly credit expires after 12 months.',
    '未检测到试点代理 CLI': 'No pilot agent CLI detected',
    '需 Ultra 套餐解锁': 'Requires Ultra tier',
    '预算护栏已生效': 'Budget guard active',
    '暂未检测到低水位预算告警': 'No budget alert detected',
    '未安装': 'Not Installed',
    '未登录': 'Not Signed In',
    '未设置': 'Not Set',
    '未检测到': 'Not Detected',
    '已配置': 'Configured',
    '未配置': 'Not Configured',
    '已安装': 'Installed',
    'OpenAI 兼容端点': 'OpenAI-compatible endpoint',
    '.env 模板': '.env template',
    '本地 0600 密钥文件': 'Local 0600 key file',
    '绑定 Google Developer Program 并在 AI Studio 领券': 'Link Developer Program & claim credits in AI Studio',
    '理解 $5 预付激活机制（赠金优先扣款）': 'Understand $5 prepay check (credits burn first)',
    '录入 GEMINI_API_KEY 本地验活并分发给全工具': 'Save & verify GEMINI_API_KEY locally for all tools',
    '由 AgyMate 本地 SQLite 精确核算输入/缓存/输出等值 API 账单，监控 5h 与周配额重置。': 'Tracks exact API-equivalent spend (in/cache/out) from local SQLite and 5h/weekly resets.',
    '通过 AgyMate 内置 Pure Go GeminiDock 后台派单，把文档/调研/独立脚本交给 Gemini 桌面端 Task 模式。': 'Routes docs, research, and scripts to Gemini.app Task mode via built-in GeminiDock.',
    '内置 VM 端看门狗与防误开护栏，空闲或超时自动释放，防止 CCU 偷跑。': 'On-VM watchdog auto-stops idle or overdue runtimes to protect CCU balance.',
    'Google AI Ultra 专属第三方代理月度独立额度池（试点期至 2027-01-09），与 Antigravity / Gemini CLI 额度互不挤占。': 'Separate Ultra monthly pool for third-party coding agents (pilot until 2027-01-09).',
    '在 Google 云端沙盒里直接克隆仓库、跑测试并提交 PR，把补单测/依赖升级/重构批量丢给云端异步消化。': 'Cloud sandbox that clones repos, runs tests, and opens PRs asynchronously.',
    '包含终端 Gemini CLI 独立日额、Flow 视频/创意月度积分、Whisk、Google One 大容量云存储与 YouTube Premium。': 'Includes Gemini CLI daily quota, Flow credits, Whisk, Google One storage, and YouTube Premium.',

    // Subagents / GeminiDock (Phase 4 EN completeness)
    '不支持本地 Gemini.app 驱动': 'Gemini.app driver unsupported',
    '需 Apple Silicon macOS 15+': 'Requires Apple Silicon macOS 15+',
    '未安装 Gemini.app': 'Gemini.app not installed',
    '请先安装并登录 /Applications/Gemini.app。': 'Install and sign in to /Applications/Gemini.app first.',
    '排查权限或挂载后恢复派发。': 'Check permissions or mounts, then resume.',
    '辅助助手未编译': 'Helper not built',
    '点击右侧即可编译。': 'Click Build Helper to compile.',
    '请先运行 xcode-select --install。': 'Run xcode-select --install first.',
    '编译助手': 'Build Helper',
    '缺少辅助功能权限': 'Accessibility permission missing',
    '在「系统设置 → 隐私与安全性 → 辅助功能」勾选 AgyMate 与助手。': 'Enable AgyMate and helper under System Settings → Privacy & Security → Accessibility.',
    '不支持': 'Unsupported',
    '待唤醒': 'Standby',
    '派活时纯后台拉起': 'Launches in background on dispatch',
    '活跃任务': 'Active Tasks',
    'AX 健康度': 'AX Health',
    '状态正常': 'Healthy',
    '响应偏慢': 'Slow',
    '当前激活账号': 'Active account',
    '默认': 'Default',
    '已授权': 'authorized',
    '预建 2 槽': 'Prepare 2',
    '派活': 'Dispatch',
    '挂载': 'Mount',
    '任务': 'Task',
    '等待确认': 'Needs Attention',
    '超时': 'Timeout',
    '已取消': 'Cancelled',
    '未知': 'Unknown',
    '已打开 · 健康': 'Open · Healthy',
    '启动中 · 健康': 'Starting · Healthy',
    '已失败 · 健康': 'Failed · Healthy',
    '运行中 · 健康': 'Running · Healthy',
    '已就绪 · 健康': 'Ready · Healthy',
    '刷新遥测': 'Refresh',
    '舰队负载': 'Active Load',
    '当前并行': 'Live workers',
    '24h 运行': '24h Runs',
    '成功率': 'Success Rate',
    '平均耗时': 'Avg Latency',
    '无降级回退': 'No fallbacks',
    '模型分布 (24h)': 'Model Split (24h)',
    '模型分布 (7d)': 'Model Split (7d)',
    '暂无 GeminiDock CLI 遥测记录': 'No GeminiDock CLI telemetry yet',

    // AGY Updater Assistant
    'AGY 更新助手': 'AGY Updater Assistant',
    '暂不可用': 'Unavailable',
    '当前环境不支持': 'Unsupported environment',
    '已是最新': 'Up to date',
    '目录属主异常': 'Ownership Mismatch',
    '发现新版本': 'Update Available',
    '校验失败': 'Checksum Failed',
    'SHA-512 已校验': 'SHA-512 Verified',
    '修复目录权限': 'Fix Directory Permissions',
    '一键安全更新': 'One-Click Safe Update',
    '修复 Antigravity 目录权限': 'Fix Antigravity Directory Permissions',
    '确认修复': 'Fix Now',
    '修复中…': 'Fixing…',
    '目录权限已修复，正在重新检测状态': 'Directory permissions fixed; re-checking status',
    '一键安全更新 Antigravity': 'Safe Update Antigravity',
    '请先保存工作。将校验安装包和 Google 签名，正常退出应用后更新并重新打开。退出失败时会停止更新。': 'Save your work first. The updater verifies the package and Google signature, quits the app, installs and reopens it. If the app cannot quit, the update stops.',
    '请先退出 Antigravity。将验证应用副本的签名并替换原应用，保留原版备份。': 'Quit Antigravity first. A verified copy will replace the application and the original will be kept as a backup.',
    '尚未确认安装结果，请重新检测版本和属主': 'Installation unconfirmed. Check the version and owner again.',
    '更新请求中断，结果尚未确认，请重新检测版本': 'Update request interrupted. Check the installed version before retrying.',
    '未收到更新任务编号，请重新检测版本并检查 Hub 版本': 'No update job ID received. Check the installed version and Hub version.',
    '已有更新或修复任务正在运行，请稍后重新检测': 'An update or repair is already running. Check again later.',
    '更新任务已结束或服务已重启，请重新检测版本': 'The job has expired or the Hub restarted. Check the installed version again.',
    '已验证并修复 Antigravity 目录属主': 'Antigravity ownership repaired and verified.',
    '立即更新': 'Update Now',
    '更新中…': 'Updating…',
    'AGY 安全更新已应用并重新拉起': 'AGY update applied and relaunched',
    '已完成 AGY 更新状态检测': 'AGY updater check complete',
    '权限修复命令': 'Permission fix command',

    // Dock Deep Control Plane
    'Dock 控制平面': 'Dock Control Plane',
    'Dock 控制平面分页': 'Dock control plane tabs',
    'Dock Fleet 遥测': 'Dock Fleet Telemetry',
    '刷新控制面': 'Refresh Control Plane',
    'Guardian & 运维总控': 'Guardian & Ops Control',
    'Gemini.app 对话台账 & 归档': 'Gemini.app Conversations & Archive',
    '本机 Skills 可视化清单': 'Local Skills Inventory',
    '工具链就绪度': 'Toolchain Readiness',
    '暂无已注册 CLI 命令': 'No registered CLI commands',
    'Guardian 接口暂不可用': 'Guardian API unavailable',
    'Guardian 守护进程': 'Guardian Daemon',
    'Guardian 审批模式': 'Guardian approval mode',
    '严格 (strict)': 'Strict',
    '均衡 (balanced)': 'Balanced',
    '自动 (auto)': 'Auto',
    '安装 Guardian': 'Install Guardian',
    '卸载 Guardian': 'Uninstall Guardian',
    '安装中…': 'Installing…',
    '卸载中…': 'Uninstalling…',
    'Guardian 已安装并启动': 'Guardian installed and started',
    '卸载 Guardian 守护进程': 'Uninstall Guardian Daemon',
    '将停止并移除 Guardian 后台审批守护进程，之后所有卡片需手动审批。': 'Stops and removes the Guardian background approval daemon. Future cards will require manual approval.',
    '确认卸载': 'Uninstall',
    'Guardian 已卸载': 'Guardian uninstalled',
    '守护状态': 'Daemon Status',
    '24h 自动审批': '24h Auto-Approved',
    '放行安全操作': 'Safe actions allowed',
    '24h 拦截次数': '24h Blocked',
    '高危卡片阻断': 'High-risk cards blocked',
    '审计记录': 'Audit Log',
    '最近审批流水': 'Recent approval events',
    '审批当前卡片': 'Approve Current Cards',
    '审批中…': 'Approving…',
    '已执行当前卡片审批': 'Approved current cards',
    '预览 GC': 'Preview GC',
    '预览中…': 'Previewing…',
    '执行 GC': 'Run GC',
    '清理中…': 'Cleaning…',
    '默认策略：保留最近 15 条，清理超过 6 小时的旧归档': 'Default policy: keep latest 15, purge archives older than 6h',
    'GC 预览结果（未删除）': 'GC Dry-Run Preview (No Files Deleted)',
    'GC 执行完成': 'GC Completed',
    '已生成 GC 清理预览': 'GC preview generated',
    '执行 GeminiDock 归档 GC': 'Run GeminiDock Archive GC',
    '将按默认策略（保留最近 15 条，清理超过 6 小时的旧归档）执行真实清理。': 'Purges old archives older than 6h while keeping the latest 15 entries.',
    '执行清理': 'Run Cleanup',
    'GC 清理已完成': 'GC cleanup completed',
    '近期自动审批审计': 'Recent Auto-Approval Audit',
    '暂无近期自动审批审计记录': 'No recent auto-approval audit records',
    '已审批': 'Approved',
    '已拦截': 'Blocked',
    '审批事件': 'Approval Event',
    '对话台账暂不可用': 'Conversations ledger unavailable',
    '对话筛选': 'Conversation filter',
    '刷新台账': 'Refresh Ledger',
    '暂无符合条件的对话记录': 'No matching conversations',
    'AI 工单': 'AI Ticket',
    '普通对话': 'Regular Chat',
    '展开': 'Expand',
    '收起结果预览': 'Collapse Preview',
    '纠偏': 'Steer',
    '取消活跃任务': 'Cancel Active Task',
    '将向 GeminiDock 发送取消指令以中止该活跃任务。': 'Sends a cancellation request to GeminiDock to abort this active task.',
    '确认取消': 'Cancel Task',
    '运行中纠偏指令': 'Steer Active Task',
    '输入新的纠偏或补充指令': 'Enter steering or course-correction instructions',
    '例如：聚焦修复测试失败，忽略无关文件。': 'e.g. Focus on fixing test failures and ignore unrelated files.',
    '发送纠偏': 'Send Steer',
    '纠偏内容不能为空': 'Steer message cannot be empty',
    '已发送纠偏指令': 'Steer instruction sent',
    '本机 Skills 清单暂不可用': 'Local Skills inventory unavailable',
    '本机 Skills 总数': 'Total Local Skills',
    '已扫描技能目录': 'Scanned skill directories',
    'Gemini.app 可见': 'Visible in Gemini.app',
    '可直接调用': 'Directly callable',
    '未暴露': 'Hidden',
    '防递归隔离': 'Anti-Recursion Isolated',
    '子代理安全隔离': 'Isolated for subagents',
    '按名称或路径筛选 Skills…': 'Filter skills by name or path…',
    'Skills 筛选': 'Skills filter',
    '刷新清单': 'Refresh Inventory',
    '未找到匹配的本机 Skill': 'No matching local skills',
    '复制路径': 'Copy Path',
    'Skill 路径': 'Skill path',
    '恢复窗口': 'Restore Windows',
    '确认停止': 'Confirm Stop',
    '确认清场': 'Confirm Nuke',
    '确认清除': 'Confirm Clear',
    '立即释放': 'Release Now',
    '复制结果': 'Copy Result',
    '复制链接': 'Copy Link',
    '授权链接': 'Authorization Link',
    '任务 ID': 'Task ID',
    '当前用户': 'Current User',
    '当前区间': 'Current Range',
    '当前会话': 'Current Session',
    '当前活跃会话': 'Active Sessions',
    '旧版': 'Legacy',
    '未记录': 'Not recorded',
    '未知错误': 'Unknown error',
    '确认执行': 'Confirm',
    '结果路径': 'Result Path',
    '结果状态': 'Result Status',
    '默认模型': 'Default Model',
    '主力模型': 'Primary Model',
    '活跃项目': 'Active Projects',
    '插件目录': 'Plugin Directory',
    '精选插件目录': 'Featured Plugins',
    '快捷命令': 'Quick Commands',
    '节点': 'Node',
    '导出内容为空': 'Nothing to export',
    '更新失败': 'Update failed',
    '已到期': 'Expired',
    '已解绑': 'Unlinked',
    '已隐藏': 'Hidden',
    '暂无 Dock 任务记录': 'No Dock tasks yet',
    '100% 本地只读遥测': '100% local read-only telemetry',
    '产物规范': 'Output Spec',
    '回复风格': 'Reply Style',
    '安全准则': 'Safety Guidelines',
    '身份设定': 'Identity',
    '转录规范': 'Transcription Spec',
    '异步消息机制': 'Async Messaging',
    '多代理协作规范': 'Multi-Agent Protocol',
    '子代理配置': 'Subagent Config',
    '已脱敏': 'Redacted',
    '匹配内容摘要': 'Matching Excerpt',
    '最近异常信息': 'Latest Error',
    '源路径': 'Source Path',
    '目标路径': 'Destination Path',
    '宿主页面地址': 'Host Page URL',
    '全选本页': 'Select page',
    '加载更多': 'Load more',
    '导出 Markdown': 'Export Markdown',
    '导出交接简报': 'Export Handoff',
    '选择会话': 'Select session',
    '交接': 'Handoff',
    '请先选择要导出的会话': 'Select sessions to export first',
  };

  // Dynamic regex patterns (zh-CN -> en)
  const PATTERNS = [
    [/^一键同步 \((\d+)\)$/, 'Sync All ($1)'],
    [/^同步并重启 \((\d+)\)$/, 'Sync & Restart ($1)'],
    [/^恢复更新前窗口 \((\d+)\)$/, 'Restore Windows ($1)'],
    [/^正在重启并开启浮窗：(.+)$/, 'Restarting with HUD: $1'],
    [/^账号串号：当前读到 (.+)（期望 (.+)），请勿在该窗口内退出登录，先执行安全修复并重启实例$/, 'Account leak: reading $1 (expected $2). Do not sign out here; run Safe Fix and restart this profile.'],
    [/^串号：当前读到 (.+)（请勿在该窗口内登出，先执行安全修复并重启）$/, 'Account leak: reading $1 (do not sign out here; run Safe Fix and restart)'],
    [/^展开其余 (\d+) 条$/, 'Show $1 more'],
    [/^基准 (.+)$/, 'Sub $1'],
    [/^省 (.+)$/, 'Saved $1'],
    [/^(\d+) 待确认$/, '$1 waiting'],
    [/^在线 (\d+\/\d+)(.*)$/, 'Online $1$2'],
    [/^(\d+) 个实例 · (\d+) 在线$/, '$1 profiles · $2 online'],
    [/^(\d+) 个实例 \((\d+) 在线\)$/, '$1 profiles ($2 online)'],
    [/^·\s*(\d+) 个实例 \((\d+) 在线\)$/, '· $1 profiles ($2 online)'],
    [/^ · (\d+) 个实例 \((\d+) 在线\)$/, ' · $1 profiles ($2 online)'],
    [/^运行 (\d+)$/, 'Running $1'],
    [/^7d 累计 (\d+)$/, '7d total $1'],
    [/^完成 (\d+) \/ 失败 (\d+)$/, 'Done $1 / Failed $2'],
    [/^模型回退 (\d+) 次$/, '$1 fallbacks'],
    [/^回退 (\d+)$/, 'Fallback $1'],
    [/^活跃批次 (\d+)$/, '$1 active batches'],
    [/^([\d,]+) 次调用$/, '$1 calls'],
    [/^入 (.+) · 出 (.+)$/, 'In $1 · Out $2'],
    [/^实时数据流已连接 · 在线 (.+)$/, 'Live stream connected · Online $1'],
    [/^(\d+) 个账号 · 在线 (\d+\/\d+)$/, '$1 accounts · Online $2'],
    [/^今日共 (\d+) 次模型调用$/, '$1 model calls today'],
    [/^共 (\d+) 次调用 · (\d+) 次生图$/, '$1 calls · $2 images'],
    [/^共 (\d+) 次调用$/, '$1 calls'],
    [/^命中率 ([\d.]+%) · 已省 (.+)$/, 'Hit $1 · Saved $2'],
    [/^缓存已节省 (.+)$/, 'Cache saved $1'],
    [/^输入 (.+) · 输出 (.+)$/, 'In $1 · Out $2'],
    [/^吞吐 (.+) · 缓存命中 (.+)$/, 'Tokens $1 · Cache $2'],
    [/^订阅基准 (.+) · (\d+) 个账号$/, 'Baseline $1 · $2 accounts'],
    [/^最近 (\d+) 条会话$/, 'Latest $1 sessions'],
    [/^端口 (\d+)$/, 'Port $1'],
    [/^实时消耗 ([\d.]+) 点\/小时$/, 'Burning $1 CCU/h'],
    [/^([\d.]+)\/小时$/, '$1/h'],
    [/^预计 ([\d.]+)h 耗尽$/, 'Est. empty in $1h'],
    [/^预计 ([\d.]+) 小时耗尽$/, 'Est. empty in $1h'],
    [/^约 ([\d.]+) 小时耗尽$/, 'Empty in ~$1h'],
    [/^(\d+)天(\d+)小时$/, '$1d $2h'],
    [/^(\d+)小时(\d+)分$/, '$1h $2m'],
    [/^(\d+)分钟$/, '$1m'],
    [/^(\d+)秒$/, '$1s'],
    [/^约 (\d+) 分钟$/, '~$1m'],
    [/^约 ([\d.]+) 小时$/, '~$1h'],
    [/^约 (\d+)天(\d+)小时$/, '~$1d $2h'],
    [/^按当前消耗（([\d.]+)%\/小时）预计 (.+)耗尽$/, 'At $1%/h, est. empty in $2'],
    [/^当前窗口额度已耗尽，(.+)后自动恢复$/, 'Quota exhausted; resets in $1'],
    [/^当前窗口额度已耗尽，等待重置$/, 'Quota exhausted; awaiting reset'],
    [/^受上级窗口限制，暂不适用$/, 'Limited by parent quota window'],
    [/^上下文 (.+) \/ (.+)$/, 'Context $1 / $2'],
    [/^扫描耗时 ([\d.]+ms)$/, 'Scanned in $1'],
    [/^客户端版本 (.+)$/, 'Client $1'],
    [/^巡检于 (.+) · 运行中 (\d+) 台$/, 'Checked $1 · $2 active'],
    [/^浮窗已同步（(\d+) 个窗口，另有 (\d+) 个运行中实例未开 CDP）$/, 'HUD synced ($1 window(s); $2 running without CDP)'],
    [/^浮窗已同步（(\d+) 个窗口）$/, 'HUD synced ($1 window(s))'],
    [/^窗口浮窗已同步（共 (\d+) 个窗口）$/, 'HUD synced ($1 window(s))'],
    [/^窗口浮窗重注完成（共 (\d+) 个窗口）$/, 'HUD re-injected ($1 window(s))'],
    [/^已将窗口置于前台：(.+)$/, 'Focused window: $1'],
    [/^正在启动实例：(.+)$/, 'Launching profile: $1'],
    [/^已停止实例 (.+)$/, 'Stopped profile $1'],
    [/^已删除隔离实例 (.+)$/, 'Deleted profile $1'],
    [/^实例 (.+) 自愈修复完成$/, 'Healed profile $1'],
    [/^账单已导出至 (.+)$/, 'CSV saved to $1'],
    [/^目标账号：(.+)$/, 'Target account: $1'],
    [/^绑定 (.+)$/, 'Link $1'],
    [/^保存设置失败：(.+)$/, 'Failed to save settings: $1'],
    [/^读取配置失败：(.+)$/, 'Failed to load config: $1'],
    [/^刷新数据失败：(.+)$/, 'Refresh failed: $1'],
    [/^同步浮窗失败：(.+)$/, 'HUD sync failed: $1'],
    [/^发送测试通知失败：(.+)$/, 'Test alert failed: $1'],
    [/^Webhook 测试失败：(.+)$/, 'Webhook test failed: $1'],
    [/^操作失败：(.+)$/, 'Action failed: $1'],
    [/^执行体检失败：(.+)$/, 'Doctor check failed: $1'],
    [/^扫描缓存失败：(.+)$/, 'Cache scan failed: $1'],
    [/^加载账单失败：(.+)$/, 'Failed to load billing: $1'],
    [/^加载会话失败：(.+)$/, 'Failed to load sessions: $1'],
    [/^试点至 (.+)$/, 'Pilot until $1'],
    [/^(.+) 已用价值 · 余 (\d+) 天$/, '$1 Extracted · $2d left'],
    [/^([\d.]+)x 回本$/, '$1x ROI'],
    [/^就绪部署 (\d+) 个 · 127\.0\.0\.1$/, '$1 ready · 127.0.0.1'],
    [/^创建 \$(\d+) 预算护栏$/, 'Create $$$1 Budget Guard'],
    [/^全文索引还原 · (\d+) 个分块$/, 'Restored from FTS · $1 chunks'],
    // Overview (Phase 4 EN completeness)
    [/^今日 (.+)$/, 'Today $1'],
    // Colab (Phase 4 EN completeness)
    [/^colab (.+) 待升级$/, 'colab $1 outdated'],
    [/^colab (.+) · SSH 就绪$/, 'colab $1 · SSH ready'],
    [/^google-colab-cli 版本过旧 \(([^)]+)\)，需升级至 >= ([\d.]+) 以修复 SSH WebSocket 403 问题(?:[（(]运行\s*`[^`]+`[）)])?$/, 'google-colab-cli $1 is outdated; upgrade to >= $2 to fix SSH WebSocket 403'],
    [/^约 (.+) · 月基 (\d+) CCU$/, '~$1 · $2 CCU/mo'],
    [/^预计续航 ([\d.]+h)$/, 'Est. $1 left'],
    [/^受管 (\d+) 台 · 孤儿 (\d+) 台$/, 'Managed $1 · Orphan $2'],
    [/^([A-Z0-9-]+) · 主力性价比$/, '$1 · Best Value'],
    [/^([A-Z0-9-]+) · 强推理$/, '$1 · Strong Reasoning'],
    [/^([A-Z0-9-]+) · 深度思考$/, '$1 · Deep Thinking'],
    [/^([A-Z0-9-]+) · Google 系$/, '$1 · Google'],
    [/^([A-Z0-9-]+) · 低燃速$/, '$1 · Low Burn'],
    [/^([A-Z0-9-]+) · 冒烟验证$/, '$1 · Smoke Test'],
    [/^看门狗余 (.+)$/, 'Watchdog $1 left'],
    [/^空闲 (\d+m) 释放$/, 'Idle $1 stop'],
    [/^上限 ([\d.]+) CCU$/, 'Cap $1 CCU'],
    [/^底线 ([\d.]+) CCU$/, 'Floor $1 CCU'],
    [/^重连 (\d+) 次$/, '$1 reconnect(s)'],
    // Perks (Phase 4 EN completeness)
    [/^余 (\d+) CCU$/, '$1 CCU left'],
    [/^(\d+) 次任务$/, '$1 tasks'],
    [/^净赚 (.+) 超额回报$/, '$1 net surplus'],
    [/^距回本还差 (.+)$/, '$1 short of break-even'],
    [/^本月等效 API \$([\d,]+(?:\.\d+)?)$/, '$$$1 API-equiv this month'],
    [/^已完成 (\d+) 次分流 · 运行中 (\d+)$/, '$1 completed · $2 running'],
    [/^月基准 (\d+) CCU \(\$(\d+)\)$/, '$1 CCU/mo ($$$2)'],
    [/^余 (\d+) \/ (\d+) CCU · 建议日耗 (\d+) CCU$/, '$1 / $2 CCU left · ~$3/day'],
    [/^每月 (\d+) CCU（按 PayG 零售价约值 \$(\d+)），一键部署开源 GGUF 大模型挂载为本地 127\.0\.0\.1 OpenAI API。$/, '$1 CCU/mo (~$$$2 PayG). One-click GGUF deploy as local 127.0.0.1 OpenAI API.'],
    [/^本月 \$(\d+) 待领取$/, '$$$1 ready to claim'],
    [/^本月 \$(\d+) 已入账 · 预算护栏就绪$/, '$$$1 claimed · guard active'],
    [/^本月 \$(\d+) 已打卡 · 建议补预算护栏$/, '$$$1 claimed · add budget guard'],
    [/^每月领 \$(\d+) 云赠金（单月赠金 12 个月内有效），开启自动续领后可直接覆盖 Gemini API \/ Vertex AI \/ Cloud Run 费用。$/, '$$$1/mo cloud credit (12-mo expiry) covering Gemini API, Vertex AI, and Cloud Run.'],
    [/^配置 \$(\d+) 预算告警护栏（防反薅核心）$/, 'Set $$$1 budget alert guard'],
    [/^已装 (\d+) 个：(.+)$/, '$1 installed: $2'],
    [/^官方试点周期截至 (.+)$/, 'Official pilot ends $1'],
    [/^(\d+) 任务\/日 · (\d+) 并发沙盒$/, '$1 tasks/day · $2 concurrent'],
    [/^Flow (\d+) 积分 · (\d+)TB 云盘$/, '$1 Flow credits · $2TB Drive'],
    [/^Gemini CLI 就绪 · Flow (\d+) 积分 · (\d+)TB 云盘$/, 'Gemini CLI ready · $1 Flow credits · $2TB Drive'],
    [/^·\s*账号:$/, '· Account:'],
    [/^·\s*项目:$/, '· Project:'],
    [/^·\s*结算:$/, '· Billing:'],
    [/^当前密钥:$/, 'Key:'],
    [/^·\s*来源:\s*本地 0600 密钥文件$/, '· Source: Local 0600 key file'],
    [/^·\s*来源:\s*未配置$/, '· Source: Not configured'],
    [/^·\s*来源:\s*环境变量 (.+)$/, '· Source: Env $1'],
    [/^已绑定 \((.+)\)$/, 'Linked ($1)'],
    [/^开放号 (.+)$/, 'Open billing $1'],
    [/^(.+) · 待验活$/, '$1 · Unverified'],
    // Subagents / GeminiDock (Phase 4 EN completeness)
    [/^已触发停工熔断（(.+)）$/, 'Dispatch paused ($1)'],
    [/^运行 (\d+) · 保留 (\d+) · 异常 (\d+)$/, 'Busy $1 · Reserved $2 · Unhealthy $3'],
    [/^等待确认 (\d+) 件$/, '$1 waiting approval'],
    [/^最近记录 (\d+) 件$/, '$1 recent'],
    [/^状态正常 · 自动重启 (\d+) 次$/, 'Healthy · $1 auto-restarts'],
    [/^响应偏慢 · 自动重启 (\d+) 次$/, 'Slow · $1 auto-restarts'],
    [/^运行中 · PID (\d+)$/, 'Busy · PID $1'],
    [/^保留 (.+)$/, 'Reserved $1'],
    [/^异常 \((.+)\)$/, 'Unhealthy ($1)'],
    [/^累计 (\d+) 轮$/, '$1 turns'],
    [/^失败 \((\d+)\)$/, 'Failed ($1)'],
    [/^耗时 (.+)$/, 'Elapsed $1'],
    [/^续跑 (\d+)$/, 'Resumed $1'],
    [/^插话 (\d+)$/, 'Steered $1'],
    [/^延时 (\d+)$/, 'Extended $1'],
    [/^同一对话追问 \((.+)\)$/, 'Follow up ($1)'],
    [/^# 或 (.+)$/, '# or $1'],
    // v0.9.0 Flight-Computer ETA, Recommendation, Workspace Forensics & Quick Find
    [/^余 ~(\d+m)$/, '~$1 left'],
    [/^余 ~([\d.]+h)$/, '~$1 left'],
    [/^预计 (\d+m|[\d.]+h) 后耗尽 \(([^)]+)\) · 速率 ([\d.]+×)$/, 'Empty in ~$1 ($2) · $3 pace'],
    [/^预计 (\d+m|[\d.]+h) 后耗尽 \(([^)]+)\)$/, 'Empty in ~$1 ($2)'],
    [/^预计 (\d+m|[\d.]+h) 后耗尽 · 速率 ([\d.]+×)$/, 'Empty in ~$1 · $2 pace'],
    [/^预计 (\d+m|[\d.]+h) 后耗尽$/, 'Empty in ~$1'],
    [/^([\d,]+) 次调用 · (.+\/h)$/, '$1 calls · $2'],
    [/^(\d+)分$/, '$1 pts'],
    [/^缓存与上下文效率评分 \((\d+)\/100\)$/, 'Cache & context efficiency ($1/100)'],
    [/^已绑定实例 (.+)$/, 'Bound to profile $1'],
    [/^断崖多花 (.+)$/, 'Bust waste $1'],
    [/^断崖 (\d+) 次$/, '$1 busts'],
    [/^聚焦 (.+)$/, 'Focus $1'],
    [/^启动 (.+)$/, 'Launch $1'],
    [/^已聚焦 (.+)$/, 'Focused $1'],
    [/^已启动 (.+)$/, 'Launched $1'],
    [/^在线 · (\d+%)$/, 'Online · $1'],
    [/^离线 · (\d+%)$/, 'Offline · $1'],
    [/^([\d.]+) CCU · (\d+) 账号$/, '$1 CCU · $2 accounts'],
    // AGY Updater & GeminiDock Control Plane
    [/^待处理 \((\d+)\)$/, '$1 issue(s)'],
    [/^已更新 Antigravity 至 ([0-9.]+)，请手动打开应用$/, 'Updated Antigravity to $1. Open the app manually.'],
    [/^已更新 Antigravity 至 (.+)$/, 'Updated Antigravity to $1'],
    [/^目标版本 (.+)$/,  'Target version $1'],
    [/^应用归属 (.+)，可能影响自动更新$/, 'Ownership by $1 may affect automatic updates'],
    [/^可直接更新或单独修复属主为 (.+)，原应用将保留备份。$/, 'Update directly or repair ownership for $1. The original will be backed up.'],
    [/^检测 AGY 更新状态失败：(.+)$/, 'Failed to check AGY updater status: $1'],
    [/^加载 Guardian 状态失败：(.+)$/, 'Failed to load Guardian status: $1'],
    [/^加载对话台账失败：(.+)$/, 'Failed to load conversations: $1'],
    [/^加载本机 Skills 清单失败：(.+)$/, 'Failed to load local skills: $1'],
    [/^安装 Guardian 失败：(.+)$/, 'Failed to install Guardian: $1'],
    [/^切换 Guardian 模式失败：(.+)$/, 'Failed to switch Guardian mode: $1'],
    [/^Guardian 模式已切换为 (.+)$/, 'Guardian mode switched to $1'],
    [/^已审批当前 (\d+) 张卡片$/, 'Approved $1 active card(s)'],
    [/^审批当前卡片失败：(.+)$/, 'Failed to approve active cards: $1'],
    [/^GC 预览失败：(.+)$/, 'GC preview failed: $1'],
    [/^模式 (.+)$/, 'Mode $1'],
    [/^全部 \((\d+)\)$/, 'All ($1)'],
    [/^AI 工单 \((\d+)\)$/, 'AI Tickets ($1)'],
    [/^活跃中 \((\d+)\)$/, 'Active ($1)'],
    [/^可见 \((\d+)\)$/, 'Visible ($1)'],
    [/^已隔离 \((\d+)\)$/, 'Isolated ($1)'],
    [/^创建 (.+)$/, 'Created $1'],
    [/^结束 (.+)$/, 'Finished $1'],
    [/^已取消任务 \((.+)\)$/, 'Cancelled task ($1)'],
    [/^加载 Dock 舰队遥测失败：(.+)$/, 'Failed to load Dock fleet telemetry: $1'],
    [/^加载子代理状态失败：(.+)$/, 'Failed to load subagent status: $1'],
    [/^切换套餐失败：(.+)$/, 'Failed to switch plan: $1'],
    [/^发起授权失败：(.+)$/, 'Failed to start authorization: $1'],
    [/^生成交接简报失败：(.+)$/, 'Failed to generate handoff: $1'],
    [/^读取任务结果失败：(.+)$/, 'Failed to read task result: $1'],
    [/^任务 (.+)$/, 'Task $1'],
    [/^已选 (\d+) 条$/, '$1 selected'],
    [/^已加载 (\d+) 条$/, '$1 loaded'],
    [/^已导出 (\d+) 条会话$/, 'Exported $1 sessions'],
    [/^批量导出失败：(.+)$/, 'Batch export failed: $1'],
  ];

  // Reverse cache for exact source recovery
  const origTextMap = new WeakMap();
  const appliedTextMap = new WeakMap();
  const origAttrMap = new WeakMap();
  const appliedAttrMap = new WeakMap();
  const ATTRS = ['placeholder', 'data-tip', 'data-tip-title', 'aria-label', 'title'];

  let currentPref = 'auto'; // auto | zh | en
  let activeLang = 'zh';    // zh | en
  let observer = null;
  let flushScheduled = false;

  function detectSystemLang() {
    const nav = (navigator.language || navigator.userLanguage || 'en').toLowerCase();
    return nav.startsWith('zh') ? 'zh' : 'en';
  }

  function resolveLang(pref) {
    const p = String(pref || 'auto').toLowerCase().trim();
    if (p === 'zh' || p.startsWith('zh-')) return 'zh';
    if (p === 'en' || p.startsWith('en-')) return 'en';
    return detectSystemLang();
  }

  function translateText(raw) {
    if (activeLang !== 'en' || !raw || typeof raw !== 'string') return raw;
    if (!/[\u4e00-\u9fff]/.test(raw)) return raw;
    const trimmed = raw.trim();
    if (!trimmed) return raw;

    let translated = EXACT[trimmed];
    if (!translated) {
      for (let i = 0; i < PATTERNS.length; i++) {
        const [re, rep] = PATTERNS[i];
        if (re.test(trimmed)) {
          translated = trimmed.replace(re, rep);
          break;
        }
      }
    }
    if (!translated) {
      // Only anchored compound UI status phrases — NEVER blind substring replacements on arbitrary text
      translated = trimmed
        .replace(/^缓存健康 · 命中率 ([\d.]+%)$/, 'Cache healthy · $1 hit rate')
        .replace(/^检测到 (\d+) 次缓存断崖 · 估算多花 (.+)$/, '$1 cache busts detected · est. $2 wasted')
        .replace(/^检测到 (\d+) 次缓存断崖$/, '$1 cache busts detected')
        .replace(/^当前缓存命中率偏低（([\d.]+%)）$/, 'Low cache hit rate ($1)')
        .replace(/^全部 \((\d+)\)$/, 'All ($1)')
        .replace(/^膨胀拐点 \((\d+)\)$/, 'Spikes ($1)')
        .replace(/^缓存断崖 \((\d+)\)$/, 'Cache Busts ($1)')
        .replace(/^压缩点 \((\d+)\)$/, 'Compacts ($1)')
        .replace(/^断崖 · (.+)$/, 'Bust · $1')
        .replace(/^(\d+) 次$/, '$1')
        .replace(/^上下文压缩 (\d+) 次$/, '$1 compactions')
        .replace(/^缓存累计省下 (.+)$/, 'Cache saved $1')
        .replace(/^含子代理 (\d+) 次$/, '$1 subagent calls')
        .replace(/^(\d+) 会话$/, '$1 sessions')
        .replace(/^缓存 (\d+%)$/, 'Cache $1')
        .replace(/^(\d+) 个窗口$/, '$1 windows')
        .replace(/^共 (\d+) 条$/, '$1 total')
        .replace(/^(\d+) 条记录$/, '$1 items')
        .replace(/^受管 (\d+) · 外部\/孤儿 (\d+)$/, 'Managed $1 · External/Orphan $2')
        .replace(/^验活通过 · (\d+) 模型 · (\d+)ms$/, 'Verified · $1 models · $2ms')
        .replace(/^建议设 \$(\d+) 预算护栏$/, 'Suggested $$$1 budget guard')
        .replace(/^预算护栏已生效$/, 'Budget guard active')
        .replace(/^孤儿 (\d+)$/, 'Orphan $1')
        .replace(/^运行 (\d+) · (\d+)m$/, 'Running $1 · $2m')
        .replace(/^([\d.]+h) 后重置$/, 'Resets in $1')
        .replace(/^(.+)后重置$/, 'Resets in $1')
        .replace(/^内核 (.+)$/, 'LS $1')
        .replace(/^已运行 (.+)$/, 'Up $1');
      if (translated === trimmed) return raw;
    }

    const lead = raw.match(/^\s*/)[0];
    const trail = raw.match(/\s*$/)[0];
    return lead + translated + trail;
  }

  function syncTextNode(node) {
    const parent = node.parentElement;
    if (!parent) return;
    const tag = parent.tagName;
    if (tag === 'SCRIPT' || tag === 'STYLE' || tag === 'CODE' || tag === 'PRE') return;
    if (parent.closest('[data-no-i18n]')) return;

    const cur = node.nodeValue || '';
    let orig = origTextMap.get(node);
    if (orig === undefined) {
      orig = cur;
      origTextMap.set(node, orig);
    } else if (activeLang === 'en') {
      // Detect when app.js wrote fresh Chinese source text into an existing node
      if (/[\u4e00-\u9fff]/.test(cur) && cur !== translateText(orig)) {
        orig = cur;
        origTextMap.set(node, orig);
        appliedTextMap.delete(node);
      }
    } else {
      // In zh mode, preserve original Chinese text when restoring our own EN write;
      // only track fresh text mutations written by app.js.
      const prevApplied = appliedTextMap.get(node);
      if (prevApplied !== undefined && cur === prevApplied) {
        appliedTextMap.delete(node);
      } else {
        if (cur !== orig) {
          orig = cur;
          origTextMap.set(node, orig);
        }
        appliedTextMap.delete(node);
      }
    }

    const target = activeLang === 'en' ? translateText(orig) : orig;
    if (activeLang === 'en' && target !== orig) {
      appliedTextMap.set(node, target);
    }
    if (node.nodeValue !== target) {
      node.nodeValue = target;
    }
  }

  function syncElementAttrs(el) {
    if (!el || el.nodeType !== 1) return;
    let map = origAttrMap.get(el);
    if (!map) {
      map = {};
      origAttrMap.set(el, map);
    }
    let applied = appliedAttrMap.get(el);
    for (let i = 0; i < ATTRS.length; i++) {
      const attr = ATTRS[i];
      if (!el.hasAttribute(attr)) continue;
      const cur = el.getAttribute(attr) || '';
      if (map[attr] === undefined) {
        map[attr] = cur;
      } else if (activeLang === 'en') {
        if (/[\u4e00-\u9fff]/.test(cur) && cur !== translateText(map[attr])) {
          map[attr] = cur;
          if (applied) delete applied[attr];
        }
      } else {
        const prevApplied = applied ? applied[attr] : undefined;
        if (prevApplied !== undefined && cur === prevApplied) {
          delete applied[attr];
        } else {
          if (cur !== map[attr]) {
            map[attr] = cur;
          }
          if (applied) delete applied[attr];
        }
      }
      const target = activeLang === 'en' ? translateText(map[attr]) : map[attr];
      if (activeLang === 'en' && target !== map[attr]) {
        if (!applied) {
          applied = {};
          appliedAttrMap.set(el, applied);
        }
        applied[attr] = target;
      }
      if (cur !== target) {
        el.setAttribute(attr, target);
      }
    }
  }

  function applyTree(root) {
    if (!root) return;
    if (root.nodeType === 3) {
      syncTextNode(root);
      return;
    }
    if (root.nodeType !== 1) return;
    if (root.closest?.('[data-no-i18n]')) return;
    syncElementAttrs(root);
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
    let n;
    while ((n = walker.nextNode())) {
      if (n.nodeType === 3) syncTextNode(n);
      else if (n.nodeType === 1 && !n.hasAttribute('data-no-i18n')) syncElementAttrs(n);
    }
  }

  function updateChrome() {
    document.documentElement.lang = activeLang === 'en' ? 'en' : 'zh-CN';
    document.title = 'AgyMate';
    const btn = document.getElementById('btn-lang');
    if (btn) {
      btn.textContent = activeLang === 'en' ? '中' : 'EN';
    }
  }

  function applyAll() {
    updateChrome();
    if (document.body) {
      applyTree(document.body);
    }
  }

  const dirtyNodes = new Set();

  function scheduleFlush() {
    if (flushScheduled) return;
    flushScheduled = true;
    queueMicrotask(() => {
      flushScheduled = false;
      if (activeLang !== 'en' || !document.body) {
        dirtyNodes.clear();
        return;
      }
      const batch = Array.from(dirtyNodes);
      dirtyNodes.clear();
      for (let i = 0; i < batch.length; i++) {
        const node = batch[i];
        if (node && node.isConnected) applyTree(node);
      }
    });
  }

  function ensureObserver() {
    if (observer || !document.body) return;
    observer = new MutationObserver((records) => {
      if (activeLang !== 'en') return;
      for (let i = 0; i < records.length; i++) {
        const rec = records[i];
        if (rec.type === 'childList') {
          for (let j = 0; j < rec.addedNodes.length; j++) {
            dirtyNodes.add(rec.addedNodes[j]);
          }
        } else if (rec.type === 'characterData' || rec.type === 'attributes') {
          dirtyNodes.add(rec.target);
        }
      }
      if (dirtyNodes.size > 0) scheduleFlush();
    });
    observer.observe(document.body, {
      childList: true,
      subtree: true,
      characterData: true,
      attributes: true,
      attributeFilter: ATTRS,
    });
  }

  function setPreference(pref, opts) {
    currentPref = String(pref || 'auto').toLowerCase().trim();
    if (currentPref !== 'zh' && currentPref !== 'en') currentPref = 'auto';
    activeLang = resolveLang(currentPref);
    if (!opts || opts.persist !== false) {
      try {
        localStorage.setItem(STORAGE_KEY, currentPref);
      } catch (e) {}
    }
    applyAll();
    ensureObserver();
    window.dispatchEvent(new CustomEvent('agymate:langchange', { detail: { pref: currentPref, lang: activeLang } }));
  }

  function init() {
    const qs = new URLSearchParams(location.search);
    const urlLang = qs.get('lang');
    let saved = null;
    try {
      saved = localStorage.getItem(STORAGE_KEY);
    } catch (e) {}
    currentPref = urlLang || saved || 'auto';
    if (currentPref !== 'zh' && currentPref !== 'en') currentPref = 'auto';
    activeLang = resolveLang(currentPref);

    const boot = () => {
      applyAll();
      ensureObserver();
    };
    if (document.readyState === 'loading') {
      document.addEventListener('DOMContentLoaded', boot, { once: true });
    } else {
      boot();
    }
  }

  window.AgyI18n = {
    getPref: () => currentPref,
    getLang: () => activeLang,
    setPreference,
    toggle: () => {
      const next = activeLang === 'en' ? 'zh' : 'en';
      setPreference(next, { persist: true });
      return next;
    },
    t: translateText,
    refresh: applyAll,
  };

  init();
})();
