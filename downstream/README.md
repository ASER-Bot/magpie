# Magpie 个人分支运维手册

[调用路径、上游问题与验证边界](AUDIT.md) · [回归记录](TESTS.md) · [每日候选](../.github/workflows/personal.yml)

基线为 [v0.1.7983](https://github.com/yetone/magpie/releases/tag/v0.1.7983) / `033d72c31a9812fd084d2d6b77fc4dfc973495f3`。对比基线为 v0.1.7913 / `4d26720d37bc130bf00b946388b5a53507d5e4f6`。继续让官方 CLI 管理订阅、凭据及上游通信。没有新增网络服务、数据库或 Go 依赖。

## 2 vCPU、2 GiB 建议起点

把下列键合并到现有卷的 `/config/magpie/settings.json`，不要替换整个文件。上游会在配置同步时保留本机的 claudeRunsMost，settingsapi 也保留它。勿启用官方镜像更新 webhook、Watchtower 自动换标或 GUI 一键更新。

```json
{
  "claudePrintMode": false,
  "claudeRunsMost": 3,
  "noAutoUpdate": true,
  "noAutoDownload": true
}
```

> 说明：`claudeRunsMost: 3` 适用于**已释放宿主机大内存占用进程**（可用物理内存 ≥ 1.4 GiB）的 2 vCPU / 2 GiB VPS；生产环境实测 3 棵 Opus 5.6 并发满载时容器总内存仅 ~662 MiB（因共享只读页），宿主机仍余 ~850 MiB 物理内存且 Swap 零新增。若单窗口常开 3+ 子代理并伴随压缩，可进一步调到 `"claudeRunsMost": 4`（保持 `IDLE_COUNT: "2"`）。若宿主机还有其他常驻进程导致可用内存不足 1.2 GiB，请退回 `"claudeRunsMost": 2` 并把 `IDLE_COUNT` 降为 `"1"`。

下列为供 Compose 服务使用的片段。环境变量仅由本机进程读取，修改后重新创建该服务，GUI 中不会出现新开关。原生 CLI 下载与 Magpie 自更新是两件事，先在隔离环境确认所需 CLI 已就绪。

```yaml
environment:
  MAGPIE_CLAUDE_STRICT_INTERACTIVE: "1"
  MAGPIE_CLAUDE_ALLOW_USAGE_READ: "1"
  MAGPIE_CLAUDE_BLOCK_RECOVERY_REPLAY: "1"
  MAGPIE_CLAUDE_AGENT_SUMMARY: "block_all"
  MAGPIE_CLAUDE_TUI_READY: "75s"
  MAGPIE_CLAUDE_PRINT_INIT: "30s"
  MAGPIE_CLAUDE_IDLE_COUNT: "2"
  MAGPIE_CLAUDE_IDLE_MIB: "640"
  MAGPIE_CLAUDE_IDLE_TIMEOUT: "300s"
  MAGPIE_CLAUDE_PARK_WAIT: "20s"
  MAGPIE_CLAUDE_STATS: "1"
```

| MAGPIE_CLAUDE_ 后缀 | 缺省行为 | 启用影响 |
|---|---|---|
| STRICT_INTERACTIVE | 关 | 1 开。空、0、false 关闭，其他非空值从严处理。要求上游交互模式可用。拒绝所有订阅 Print 命令（默认含后台 /usage，若需远程或面板主动刷新额度可配合 `ALLOW_USAGE_READ=1` 仅放行只读 `/usage`）。禁用依赖 Print 的手动缓存标记优化，普通交互用 CLI 自己的缓存。需要 Print 才能返回的安全检查报错。每批输入仅一次 Enter，吞键会明确失败。 |
| ALLOW_USAGE_READ | 关 | 仅 `1`/`true`/`yes`/`on` 开启（其余值从严关闭）。在 `STRICT_INTERACTIVE=1` 下单独放行只读 `claude -p /usage` 额度查询（不发模型请求、0 token、不写缓存、不开启 5h 窗口）；所有对话、预热、探测与降级仍 100% 严禁 Print。 |
| BLOCK_RECOVERY_REPLAY | 关 | 1 开，严格模式隐含开启。已匹配的运行、保存记录或恢复初始化失败时停止，不自动回填。可单独启用，单独使用仍允许上游模式切换。 |
| AGENT_SUMMARY | 沿用上游 | 控制子代理进度摘要请求（包括 full 模式 `"Describe your … in 3-5 words"` 与 short 单消息 `"Describe the agent's most recent action in 3-5 words"`）。`block_all`（别名 `block`/`off`/`deny`/`all`）在匹配活会话、分支或占用 `claudeRoom` 之前直接拦截全部进度摘要（返回 400 + `X-Should-Retry: false`，实测官方 Claude Code 2.1.337 TUI 静默吞掉、不报错不中断，仅保持子代理原始描述），彻底消除摘要抢槽、分支新起进程与 1h 缓存写入；`branch_only`（及无法识别的非空值从严）放行活会话/存档/分支复用，仅拦截多轮冷启动；`5m` 允许冷启但强制使用 5m 缓存 TTL；空/`0`/`false`/`default`/`allow` 关闭。 |
| MAX_HISTORY_BYTES | 未设，无上限 | 可选十进制整数。对带 assistant 历史、需要冷启动的请求，按桥接收到的整个请求体字节数限制，超过才拒绝。0 拒绝所有此类历史，非法值从严拒绝。含工具定义、base64，URL 仅计 URL，无法代表 token 数。不会截断。 |
| TUI_READY | 45s | 只允许延长到 5m，提示符及 MCP listed 共用该窗口，外层 initialize 再加 20s。父请求自己的截止时间仍有效。 |
| PRINT_INIT | 10s | 只延长 Print 的 initialize，最大 5m，含 --resume，严格模式不启动 Print。其他控制请求仍为 10s。 |
| IDLE_COUNT | 6 | 每个桥保留 1 至 5 个普通空闲运行，其余值采用上游。总并发仍用 claudeRunsMost。 |
| IDLE_MIB | 上游自适应 | 每棵普通空闲进程树的 RSS 上限，正整数，只能调低。不是整个容器的硬上限。 |
| IDLE_TIMEOUT | 沿用上游 idleLongest | 正 Go duration，短于原时限才生效。到时核对同一闲置记录，再保存会话、释放进程，不缩短磁盘会话原有期限。 |
| PARK_WAIT | 沿用上游 `1m` | 正 Go duration，仅在短于上游 `roomParkLongest`（1m）时生效。当所有名额被等待工具结果的父会话占满且有新请求排队时，提前释放已等待超过该时长的父进程（其截点保存在 `ended`，后续可分支恢复）；同时限制最小唤醒间隔避免空转。建议多开 3+ 窗口并伴随子代理时设为 `20s`，平时也可留空沿用 `1m`。 |
| STATS | 关 | 1 开，按事件写入 claude_policy 日志。 |

上表中 `STRICT_INTERACTIVE` 与 `AGENT_SUMMARY` 会将无法识别的非空值从严处理（前者按开、后者按 `branch_only`）。新增超时不影响普通控制、MCP 调用、模型探测自身 1 分钟限制或客户端超时。调大等待可能延长排队；`claudeRunsMost: 3` 需保证宿主机可用内存充足（注意上游 `claude_room.go` 自动估算基于 `MemTotal` 而非 `MemAvailable`，因此务必在 `settings.json` 中显式设置 `claudeRunsMost`）。观察控制组 `memory.current`、`memory.events`、`memory.swap.current`、PSI 和延迟后再按需微调。

先以 640 MiB 观测。官方 Claude Code 2.1.337 在离线四次工具调用测试中测得 344–365 MiB，在 2 vCPU / 2 GiB 生产环境 815 次样本中测得 `p50=351 / p90=402 / p99=436 / max=445 MiB`（18% 超 384 MiB，0% 超 512 MiB）。384 MiB 容易频繁触发保存与重启，640 MiB 留有安全余量。结合 STATS、日志中的 `holds X MiB`、`--resume` 频率和容器内存余量判断。等待工具的进程和忙碌进程另有管理逻辑，不能用 `IDLE_MIB × 并发数` 直接估算峰值。

**首次启动排障**。严格模式启用单次 Enter，`LastScreen()` 只返回 `screen withheld`，`diagnosticStatus()` 返回空字符串。先核对运行用户、工作目录、配置卷权限、CLI 版本及启动阶段日志。若怀疑登录、工作区信任或弹窗，在隔离终端以相同 UID、目录结构和版本、独立配置启动官方交互 CLI，只观察启动提示，不提交对话。按官方流程确认登录和目录信任，勿在生产关闭严格模式采集屏幕，勿上传凭据、原始屏幕或会话文件。

**保护范围**。严格模式保护同一 HTTP 请求的 Claude 调度、已匹配的在途多轮重试及已知恢复失败。无名额、找不到 CLI、令牌或图片预检失败不会占用本次启动机会。启动或提交后禁止同一 HTTP 请求盲重发。严格模式不沿用或写入第三方拒绝与粘贴失败的 Print 决策。已知缓存策略或目录变化且存档存在时可冷启动，仍受历史字节限制。存档丢失、写入不完整、裁剪失败和恢复初始化失败会给出具体阻断原因。新 HTTP 请求若已无任何匹配记录，网关无法可靠区分合法历史与上次失败后的重发。若宁愿拒绝大分支、带图历史和部分 Compact，可另设 `MAGPIE_CLAUDE_MAX_HISTORY_BYTES=262144`。它也会阻挡合法新历史，故未放入通用配置。若需恢复上游行为，删除所有新增变量并重建服务。关闭严格模式即恢复上游第三方拒绝后切换 Print 的行为。不要为绕开服务拒绝做此切换。

## 构建、候选、升级和回退

```sh
git switch personal
git status --short
sha=$(git rev-parse --short=12 HEAD)
git archive HEAD | docker build --build-arg VERSION=personal-$sha -t magpie-personal:$sha -
docker run --rm --network none magpie-personal:$sha --version
```

使用干净的提交归档，避免把本机文件打包。Dockerfile 采用 Go 1.26 Alpine、CGO_ENABLED=0、nogui,grpcnotrace，main.version 由 VERSION 注入，Debian 13 非 root 运行，带 Node/npm/uv。用非 semver 的 personal- 或 candidate- 前缀，internal/update 的 Released 不会识别为官方发行版。上游 internal/update/image.go 指向官方镜像，容器路径通常不可写，但 serve_update.go 可以触发外部更新 hook。因此不要给它 Docker socket、官方更新 hook 或浮动 official 标签。

**GHCR 仅发布 linux/amd64**。发布任务按 digest 检查平台、来源标签和额外 attestation 清单。每天 UTC 05:21 及手工运行 Personal Claude candidate。定时任务在一次性 checkout 合入 upstream/main，手工默认只构建 personal，勾选 merge_main 才试合并。测试后从 git write-tree 归档构建 linux/amd64，独立发布任务只加载镜像并推送 `ghcr.io/aser-bot/magpie-personal:candidate-<tree>-<run>-<attempt>`。无 latest、无服务器部署、无强推。工作流 Summary 给出上游、个人 SHA、树和失败步骤，冲突列路径。失败不更新分支。拉取私有包时需要具备 read:packages 的身份。ARM64 请在目标架构本地构建或在独立原生 runner 复验。不要将试合并候选当作已审查版本。

1. 先在隔离主机、独立空卷和本地回环地址验证 --version、healthcheck、CLI 可用性、假账号或模拟流量。禁止两个网关同时写生产卷。记录原镜像 digest、配置、卷位置和 CLI 版本。
2. 在维护窗口等工具回调和请求排空，停止目标服务后为 /config 做一致快照并加密保管。保留原 Compose 和旧镜像。核对候选架构，按 digest 固定 image，合并配置，单独重建该服务。避免顺带升级其他服务。检查 healthcheck、进程数、模式、初始化和 cache 指标后小流量试用。
3. 回滚时排空并停止新服务，另存其数据，恢复原镜像 digest、原环境及原设置。格式不兼容时还原升级前卷快照，保留新数据供核对，避免直接覆盖新会话。重启并复查健康和会话。这里没有执行生产操作。

## 维护选择与同步

截至基线，30 天内以 git rev-list --since 统计 main 为 5301 个提交，约 177/日。按 git log --name-only 非合并记录，gateway-routing.md 736 次、app.js 550、i18n.js 491、gateway.go 416、claude-subscription-bridge.md 76、claude_subscription.go 73、claudetui/tui.go 16。Claude 网关文件及 claudetui、tuidrive 合计约 140 次提交。v0.1.7913 到 v0.1.7983 相差 135 个可达提交，尾号差不能当提交数。上游以 main 和 v* 标签为主，也有功能分支。Makefile VERSION 默认 git describe，release.yml 用已有 v 标签触发 yetone/magpie-releases 签名发布并镜像回来，docker.yml 为 main/v* 构建双架构，另有 daily、stable 和渠道任务。没有发现从提交数推出下一发行号的可靠规则。

| 选项 | 判断 |
|---|---|
| A 定期 merge | 主策略，已测试 SHA 和回退点稳定。每日试合并，人工按版本采纳，避免每天制造合并提交。 |
| B rebase | 仅适合未发布的整理分支，公开分支改写历史会破坏已验证的引用。 |
| C format-patch/am | 适合离线迁移，长期维护重复记录且接入点仍会冲突。 |
| D 独立文件 | 搭配 A。策略、回收、诊断和测试独立，保留核心的必要分支。 |
| E 插件/Hook | provider 已有 probe、usage、warm-up 回调，插件不控制内建桥的 tell、resume、PTY 与回收。绕过去需要复制桥。 |
| F 通用修复上游化 | 图片清理、分段修复可单独讨论。保留个人模式策略。未提交上游 Issue 或 PR。 |

本地 main 跟踪 upstream/main，origin/main 留作干净基线，默认分支 personal 承载工作流。不要向 Fork 推 v* 标签或直接推 main 触发上游发布工作流。首次克隆应配置 upstream 及本机独立 Git 身份，以下沿用已配置仓库。

```sh
git fetch upstream main --no-tags
git switch main
git merge --ff-only upstream/main
git switch personal
git switch -c review/$(git rev-parse --short upstream/main)
git merge --no-ff --no-commit upstream/main
# 冲突时查看 git diff --name-only --diff-filter=U，手工审查或 git merge --abort，勿继续发布
go test -tags nogui -race -timeout 25m ./internal/gateway -run 'TestClaude|TestCompactedConversation|TestTurnSentAgain|TestHungRSS'
go test -tags nogui -timeout 15m ./internal/claudetui ./internal/tuidrive ./internal/settings ./internal/settingsapi
CGO_ENABLED=0 go build -tags nogui,grpcnotrace -o /tmp/magpie-review .
# 有待提交的合并并且以上均成功才继续
git commit -m 'Merge reviewed upstream main' -m 'Keep the tested Claude bridge policies and record the reviewed merge.'
review=$(git branch --show-current)
git switch personal
git merge --ff-only "$review"
test "$(gh-agent api user --jq .login)" = ASER-Bot && git push origin personal
```

每次升级重新搜 claudeCLIArgs、printCommand、tuiCommand、--print、redoAsPrint、startTrusted、replaySession、continueWith 和所有新进程创建点，检查上游是否新增独立 Print 启动器。独立文件降低冲突概率，但无法自动证明新路径受策略保护。若上游已修某问题，优先删除对应下游补丁并保留回归用例。

## 观察与诊断

```sh
docker logs --since 1h "$container" 2>&1 | awk -f downstream/claude-stats.awk
```

统计脚本不输出原始日志。launch 表示选择入口，尚未证明进程启动或计费。turn 是到达 relay 的一次尝试，redo_signals 只是内部请求重试的信号，可能已被严格模式阻止。reused 为活会话与工具继续，resumed 为恢复运行，除以 turns 得到相应比例。cold_launches 包括合成 transcript 和整段输入。initialize、history 分别记录等待及决策。cache 数只累计进入该路径的用量；流已开启后 HTTP 200 仍可能带错误，image_turns_200 只能做初筛。进程和排队数字是回合结束时的抽样，不能代替进程树 RSS 或容器监控。

使用上游 Routing 中每个请求的 Try.Entry / EntryWhy、时间、CLI 启动和用量交叉核对；没有按内容做跨请求去重，没有记录原文、凭据、原始图像或项目内容的新统计字段。严格模式屏蔽了 helper 画面诊断。上游其他日志仍可能包含 URL、路径、模型名或错误片段，勿直接公开日志。工具回合 usage 为零或缺失也不能推断没有开销。没有可跨重启验证的官方提交回执，不能仅用本统计证明一次扣费或端到端 exactly-once。

## 补丁索引

| 提交 | 变更位置及撤销注意事项 |
|---|---|
| 131111a4f | gateway 的 claude_policy.go 和测试、claude_subscription.go、claude_warmup.go、gateway.go、ir.go。统一启动与请求尝试控制，后续策略依赖该基础。 |
| 0af9f2666 | claude_recovery.go 和测试、claude_subscription.go、ir.go。恢复重放控制。 |
| dc04fd720 | claudetui/tui.go、image_cleanup_test.go。可单独移植的临时文件清理。 |
| 60d3c9191 | claudetui 的 diagnostics.go、tui.go、tui_test.go、single_enter_test.go 和 gateway/claude_subscription.go。单次提交、分段及屏幕诊断。 |
| 144c35a20 | claudetui/ready_extension.go 和 tui.go，gateway 的 claude_host.go 和测试、claude_rss.go、claude_subscription.go、ir.go。等待、资源和日志。 |
| 355c1e356 | .github/workflows/personal.yml，独立于运行代码。 |
| 09a183e58 | claude_policy.go 和测试、claude_subscription.go。匹配的忙碌重试、返回错误边界。 |
| 1900ad5ed | claude_subscription_park_test.go。仅测试隔离，生产代码不变。 |
| d72a63788 | claude_subscription.go、claude_policy_test.go。strict 模式下隔离 `refusedTUI` / `noteUnpasted` 记忆。 |
| fffdc372a | claude_policy.go、claude_subscription.go、ir.go、测试。延后 strict 尝试锁定点并保留启动失败/503/529 语义。 |
| f3b830d5e | claude_recovery.go、claude_subscription.go、测试。区分合法上下文变更与真正会话丢失。 |
| 190e45892 | .github/workflows/personal.yml。禁用 provenance/sbom、加来源标签并校验单 amd64 manifest。 |
| aef59116b / 92228f091 / 8f4010c66 | claude_recovery_test.go、claude_policy_test.go。补齐切片失败、目录变更及缺 CLI/二号候选预检测试。 |
| bdbe6b1bf | claude_recovery.go、claude_recovery_test.go、claude_subscription.go。新增 `MAGPIE_CLAUDE_AGENT_SUMMARY`（`branch_only`/`5m`）。 |
| 9c71719cf | claude_host.go、claude_host_test.go、claude_room.go。新增 `MAGPIE_CLAUDE_PARK_WAIT`。 |

本目录为独立的审计、维护和测试文档与日志统计脚本。以上补丁按依赖顺序应用，删除多项时建议逆序撤销。后续复查发现 main 新增了 331a80c6a、d2b953026，涉及 Windows 测试及 Codex 版本来源，未改变 Claude 桥。保留发行版基线，已用 git merge-tree 验证可合并，未将未发布变更带入个人构建。
