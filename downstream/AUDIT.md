# Claude 订阅桥审计

基线与配置见 [运维手册](README.md)。证据分为源码可达、模拟复现和用户现场线索。没有现场请求体、完整的每次路由尝试、CLI 上游响应序列或 Anthropic 计费流水，不能证明某一笔请求耗尽剩余额度。

## 调用路径

下表中 G 指 [internal/gateway/claude_subscription.go](../internal/gateway/claude_subscription.go)，T 指 [internal/claudetui/tui.go](../internal/claudetui/tui.go)。TUI 和 P 分别指交互 CLI 与 Print。缓存描述为前缀复用机会，只有实际响应的 cache_read_input_tokens 等字段能反映命中情况。Issue 编号表示相关上游记录，不代表维护者已认可全部归因。

| 文件与函数、条件 | 模式及新进程 | 会话、重放、缓存 | 重复风险与失败行为 | 证据 |
|---|---|---|---|---|
| gateway.go serve → G serveClaudeSubscription，账号匹配、前任交接 | 尚未启动 | owner 包含提供方及账号，交接可能加载旧会话 | 上游交接失败可继续，保护模式拒绝。严格模式每次 serve 仅进入一次 Claude 订阅处理 | #6292，源码 |
| G serveSubscriptionAs → bridgeRequest、fetchURLImages | 尚未启动 | 构造 Request，保留原始 media mark，处理 schema、tools、marks | URL 获取失败 400，无提交。标记请求与普通会话缓存策略不同 | #3835 |
| G match、claimResume、follows、continueWith，工具结果匹配 | 同一运行，无新进程 | 按调用 ID、owner、前缀和工具检查，回送 MCP 结果及额外文本、图片 | 匹配失败再寻分支。已认领续写出错，上游可新建或改 P，保护模式停止 | #872、#2933、#7852 |
| G resume、nextTurn、turnKey、waitingPrefix、rewritten | 沿用空闲运行 | 仅 tell 新后缀，缓存机会高。key 含账号、模型、系统提示、工具、部分思考设置、格式、历史等 | 侧问可回退或切副本。活进程写失败上游可再启动，保护模式停止 | #912、#1638 |
| G unshelve、cutBehind、startRun | 新 TUI 或 P | 保存的 session 加 --resume，只传 since，可继续相同前缀 | 目录、文件或副本不可用时可能回填。已知丢失被保护策略拦下 | #4914 |
| G branch、cutSession、turnBranch | 新进程 | 按工具行或旧回复复制到截点，父会话不交给分支写。副本也不保证命中 | 不存在可用行或 owner、tools 不同可冷启动。严格模式允许合法新分支 | #6128、#6528 |
| G retryBranch，客户端重复提交 | 上游可另起进程 | 截到原问题前，减少重建，但同一问题可能仍在执行 | 严格模式遇到同 owner、backKey、历史且仍 busy 的候选拒绝再次启动。已结束、无 checkpoint 或首轮无法以此判重 | #5405 |
| G start → startTrusted → startRun，选工作目录、账户配置、工具文件 | claudeRoom.take 先占名额，按模式启动 | 新用户首轮只提交一次；工作目录不被信任可在网关目录重启一次 | 未发用户输入时才有信任目录重启。占满按 2 分钟或 context 有界等待，503 有专门调度规则 | #2956 |
| claude_replay.go replaySession | 新 TUI | 冷历史可生成 JSONL，合成之前的 user/assistant，--resume 后输入剩余内容。此举只减少粘贴，历史仍要送上游 | 没有可用末次回复或无法生成则可能整段输入。显式字节上限在两者之前检查 | #4778 |
| G start，已选 session 或合成 transcript，初始化或其他错误 | 上游可再启动一个 | req.told 禁止再次合成，传整段历史，可能丢缓存 | 排除无名额、缺 CLI、schema、tuiRefusal、取消、tuiNoStart 等。保护模式在第二次启动前停止。错误写入不代表对方未收到 | 模拟验证 |
| G claudeCLIArgs、tuiCommand → T Run、interactiveArgs | helper 加交互 Claude 进程树 | helper 接收 SDK 风格参数，剥离 -p、流格式等。单看 helper argv 会误计 Print | 无 shim 的测试环境默认 P。真实 helper 启动失败不在 helper 内改 P | #4504、#4778 |
| T ready、mcpListed、take、typeText、send、sawRow、whole.go checkWhole | 原进程 | PTY 提示符及工具可用后确认 initialize，粘贴、Enter、校验 transcript | 屏幕忙碌不是全文送达证据。上游超时可报 Unpastable，严格模式仅一次 Enter，延迟仍失败就报告不确定 | #6126、#4762 |
| T tail、tap.go → G emit、relayFailing，思考、文本、用量、工具 | 原进程 | tap 可早于 transcript，缺少 tap 时依赖 transcript。工具调用可早于行号落盘，park 记录映射 | 无可见输出不等于没有提交。严格模式截断 redo，开始 SSE 后可能只能给 error 事件，不能撤回 HTTP 200 | #6887、#9445 |
| G ended、keepIdle、shelve、letGo、abort、finish、removeRun | 复用或回收 | 空闲可搁置，取消时尝试回退或保存截点，磁盘 session 有时效 | 结束或重启后不保证去重。进程树停止、退出后释放名额，缺失截点仍可冷启动 | #780、#5853 |

## Print 调用清单

本次以参数构造、调用方、子进程构造和递归重试交叉检索。实际订阅直启只剩三个调用方，统一通过 claudeCLI.printCommand 判断，再到本机 proc.CommandContext 或 WSL.Command。严格模式从环境读取，默认关闭。策略不覆盖用户自行运行的 CLI、可替换的外部二进制或任意插件。

| 入口 | 上游行为 | 严格策略 |
|---|---|---|
| G claudeMachineWhy / claudePrint | 显式 claudePrintMode、无 shim 测试 → P。平台、路径及剩余 URL 不支持通常由 startRun 拒绝，不能把每个非 TUI 原因都算成已启动 | 无交互能力直接拒绝，工厂兜底拒绝未知原因 |
| G relayFailing、redoable、serveSubscriptionAs | 未交付内容的第三方拒绝、Unpastable、流开始后仅保活等条件可递归改 P。工具结果附言失败另有递归。第三方记忆、近期图片失败、消息标记、已用 P 的会话及分支可预选 P | 停止递归，先前明确拒绝不改模式再试，不沿用 P 进程。粘贴失败标记不会迫使后续新图片改 P |
| claude_newer.go、G guardPrint | 版本过旧可重试新版。新版缺少返回 safeguards 的能力时可选 P | 不自动用新版本重问；无法交付检查则报错，保留安全检查 |
| claude_cache.go keptByPrint、claude_own_marks.go、marksPrintAt | 分类器带长标记历史或重复的长单次请求，可因 64 KiB 文本阈值选择 P。该阈值不等于 token 上限 | 放弃选择 P 的优化，CLI 自行缓存。可能使分类器更贵 |
| claude_warmup.go warmClaude / askClaude / askClaudeOn | 模型探测和预热问 hi，交互关闭时 claudeWarmArgs 直接 P。askClaudeTUI 的 claudeTUIWarmArgs 含 -p，但实际给 helper 剥离 | 仅可交互，不因版本拒绝自动改问。provider/claude_probe.go 固定日志名也不能证明真实模式 |
| claude_warmup.go claudeUsage → claudeUsageArgs | /usage 固定 P，避免原生交互启动自身可能发送探测请求，见 #5582 | 明确不可用，不代以交互预热。按实际 CLI 回传的额度事件判断 |
| artifacts_send.go 和 artifacts_visitors.go | 独立本地 Agent 处理评论、访客，前者可带 --resume，后者 --bare。pi 的 -p 属另一命令 | 不经订阅桥，未改。严格模式不构成全主机 Print 禁令 |
| 单元测试及真实集成测试 | 假脚本以 -p SDK 形状模拟，helper stand-in 还会透传参数。显式真实 CLI 用例另有 opt-in | 断言 helper 启动次数、模拟 CLI 总启动次数、HTTP 错误和构造器拒绝，区分透传参数与直启 |

## 现场线索与边界

- 交互输入的上游判断是 rows 增长后再核对内容。sentWait 为 3 秒，sentTries 为 15 + floor(字节数 / 24576)，故 11 KiB 为 15 次，377 KiB 为 30 次。等待与日志吻合，但 spinner 可能来自其他任务或重绘，历史日志不足以确认已经扣费。严格模式保持相同基础等待，仅在末次检查发现底部 interrupt 提示时扩展一轮。没有提示也不再重复 Enter。既不猜 spinner 名称，也不跳过图片数、全文检查或进程退出。
- ready 默认 45 秒，外层 helper 65 秒。Print 在 from、clientMarks、safeguards、初始化 schema 等情况下才做 initialize，默认 10 秒。rewindLongest 10 秒、pasteWait 10 秒、tuiQueuedFor 按每张图加 10 秒、普通 cliControl 10 秒均是其他用途。MCP listed 在 ready 窗口内，不等同 Print 初始化。tuiNoStart 与普通恢复失败处理不同。
- 初始工具结果找不到等待者只表明 match 未命中，随后仍有 branch、resume、unshelve、retryBranch、turnBranch。没有 Compact 强制 Print 的通用判断。compactsInWords 请求文本摘要，前缀改写后 supersede 在有调用归属证据时可能终止旧等待者。自动、手动压缩何时触发由客户端决定。纯文本 /compact 与 API 发来的摘要请求不可等同。observe.go 推断 agent_summary_inferred，conversation_kind.go 用于会话分类。不能单凭这个标签丢弃请求或强绑主会话。上游已对缺少未完成调用的摘要及行号迟到做分支处理。未对父子代理加全局锁，未改路由规则。
- 可能的事故链为工具匹配落空、其他策略选 P、Print 恢复慢、start 再建进程、整段历史重写。具体是哪条选择 P、是否是兄弟代理、同一请求是否两次到达上游、缓存失效由模型/工具/system 变化还是过期造成，都需同一请求的路由及 CLI 证据。cache_read 为零和大额 creation 只反映该次报告。1h 表示缓存生命周期，不能反推固定订阅倍率。
- 图片走 userPieces → writeImage，支持的 base64 解码为私有目录下的 0600 文件，按顺序单独粘贴路径、检查占位符及 transcript。多图保留顺序，不把文本路径当附件。unnamed、parts 防止把远端文字解释成服务器文件，Linux 无头主要依靠 PTY、文件可读性和 CLI 行为，无需桌面剪贴板。URL 走 publicClient、FetchImage、MIME 检查、容量限制与下载复用；同 URL 下载复用不删除语义上重复的图片。工具图随 MCP 结果，用户附图与结果图分别处理，历史图可进合成 transcript。claude_images.go 对过大的块尝试适配尺寸。客户端压缩后含哪些图由新历史决定。恢复失败会再携带历史图，未发现应统一跨轮删图的依据。成功、退出、残留扫描和本次新增的解析失败清理分开处理。未验证真实版本在无头终端接受每种图片。
- claude_room.go 采用 Linux MemTotal 与 cgroup v1/v2 可见层级限制中的较小值，含 memory.high。自动数约为 max(1, floor((限制 MiB − 256)/128))，约 1899 MiB 得 12。空闲优先、工具等待超过 1 分钟可为新请求让位，正常忙碌者不作为此回收目标。claude_rss.go 的预算为 min(max(limit/8,1 GiB),limit/2)，工具等待乘 3/2，整数 MiB 截断解释 949 和 1424。RSS 按树含 helper、CLI、后代，可能重复计共享页，未按 PSS、MemAvailable、swap 动态调度。总进程槽并非系统 PID 数。上游 stop/Wait、leaving、context 取消仍适用，无现场证据证明存在孤儿或僵尸，未做生产长时间压力观测。

## 上游跟踪

基线与生产间 [比较](https://github.com/yetone/magpie/compare/v0.1.7913...v0.1.7983) 包含 3ebae19d3 URL 下载上限、fa0364d51 并发图片解码预算以及若干文本和工具性能改进。该区间没有重写 claudetui/tui.go 的发送循环。更早已有 502ddf94c 图片失败后跳过等待运行、5a39e9def 分支继承 Print、4b41cb83f 长重复文本缓存选择。这些改动可以增加使用 Print 的机会。

- [#4503](https://github.com/yetone/magpie/issues/4503) 开放，第三方限制。[#4504](https://github.com/yetone/magpie/issues/4504) 已关闭，维护者指向 v0.1.2285 / 06c2c35d1，解决 TUI 外层等待。[#4778](https://github.com/yetone/magpie/issues/4778) 开放，维护者回复 v0.1.2625 有 949000a36、37d7913c2，现有合成历史和确定性拒绝逻辑不消除所有冷重建。
- [#7456](https://github.com/yetone/magpie/issues/7456) 已请求禁用隐式 Print，不再另开同题。[#6814](https://github.com/yetone/magpie/issues/6814)、[#7556](https://github.com/yetone/magpie/issues/7556)、[#7616](https://github.com/yetone/magpie/issues/7616) 涉及图片、侧问和 Print 分支，存在相关改动但策略不同。[#4780](https://github.com/yetone/magpie/issues/4780)、[#5061](https://github.com/yetone/magpie/issues/5061) 是图片交互失败，不等同临时文件保留。
- [#6126](https://github.com/yetone/magpie/issues/6126) 大粘贴等待已有按体积扩展。[#9629](https://github.com/yetone/magpie/issues/9629) 字符清理已有 85b94ec0a。[#4762](https://github.com/yetone/magpie/issues/4762) 工具就绪已有 listed 等待。[#7712](https://github.com/yetone/magpie/issues/7712) 已关闭，涉及恢复弹窗及额度误分类。[#10088](https://github.com/yetone/magpie/issues/10088) 是负载下模拟程序 65 秒问题。
- [#4863](https://github.com/yetone/magpie/issues/4863)、[#8568](https://github.com/yetone/magpie/issues/8568)、[#10046](https://github.com/yetone/magpie/issues/10046) 均有压缩或缓存相关报告。[#5853](https://github.com/yetone/magpie/issues/5853) 涉及取消，[#5579](https://github.com/yetone/magpie/issues/5579) 涉及并行启动。资源管理见 [#2956](https://github.com/yetone/magpie/issues/2956)、[#3256](https://github.com/yetone/magpie/issues/3256) 对应源码。早期 [PR #707](https://github.com/yetone/magpie/pull/707) 和 [PR #872](https://github.com/yetone/magpie/pull/872) 已关闭。搜索覆盖公开 open、closed 与 PR，但不保证排除所有重复报告。无上游写入。
