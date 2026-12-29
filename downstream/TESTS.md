# 回归验证记录

生产代码快照 09a183e588034a8ca3af521617a8e850f158d2e7。后续 1900ad5ed 仅隔离测试的进程名额。Go 1.26.12，macOS arm64 与本地 Docker Linux arm64。未提供真实 Claude 凭据或启用真实 CLI 集成测试。

## 可重复的验证

```sh
go test -tags nogui -race -c -o /tmp/gateway.test ./internal/gateway
# 编译和运行架构须相同，以下在 Linux 编译后执行
docker run --rm --cpus 2 --memory 2g -e GOMAXPROCS=2 -e GOMEMLIMIT=1300MiB \
  -v "$PWD:/src:ro" -v /tmp/gateway.test:/gateway.test:ro -w /src/internal/gateway \
  golang:1.26.12 /gateway.test -test.v -test.timeout=15m \
  -test.run 'TestClaude|TestCompactedConversation|TestAnotherConversation|TestTurnSentAgain|TestHungRSS'
go test -tags nogui -race ./internal/claudetui ./internal/tuidrive \
  -run 'TestShimSingleEnter|TestRejectedImageBatch|TestShimPastesImages|TestWholeIn|TestShimFirstMessage'
go test -tags nogui -timeout 15m ./internal/claudetui ./internal/tuidrive ./internal/settings ./internal/settingsapi
```

网关 race 测试二进制用 4 CPU、7 GiB 上限构建，执行用 2 CPU、2 GiB。测试不要求在 VPS 编译。Go race 测试程序本身的内存和 shell 替身均不能推算真实 Claude 的 RSS、吞吐或额度。

| 场景 | 主要用例与结果 |
|---|---|
| 1–2 文本、连续工具 | TestClaudeLetGoConversationResumesItsSession、TestClaudeToolResultsKeepTheSelectedAccount、TestClaudeTUIMessageWrittenWhileItsCallWaits 通过 |
| 3–6 单图、多图、混合、工具图 | TestShimPastesImages、TestClaudeTUIImageByURL、TestClaudeImagePNGAndToolResults、TestClaudeUsersImageAfterAResultIsTheirs、TestClaudePiToolImagesStayTheResults、TestRejectedImageBatchIsRemoved 通过 |
| 7–10 大输入 | TestShimSingleEnterSizes 对 11、256、377、1024 KiB 长词逐字比较回显，仅去除模拟 CLI 的包装标签。全部通过 |
| 11 初始化 | TestClaudeTUISlowStartAnswered 实际延迟 12 秒，仅启动一次；TestClaudeSeparateInitBudgets 核对 30 秒 Print、75+20 秒 TUI、10 秒普通控制的配置值。未用真实慢盘做 Print 超时测量 |
| 12、23 恢复失败 | 原版用 newScriptHarness 让 --resume 提前退出，返回 200 且新增两个进程。TestClaudeRecoveryDoesNotReissue 保护开启后 400、只新增一个，单测另验证冷历史阈值与正常新历史 |
| 13–14 延迟、busy | TestShimSingleEnter 用吞掉所有 Enter 的替身检查实际次数，并在 busy 重绘后等 950ms，基础窗口缩短为 750ms，延迟确认成功。无真实终端录屏 |
| 15–16 并发与辅助请求 | TestClaudeForksAnsweringTheLeadsCallsEachGetAnAnswer、TestClaudeForkWhileItsLeadIsBusyBranchesAfterTheReply、TestClaudeHelperRequestsAreLabelled 通过。分类正确不等于所有时序下都能归属 |
| 17–18 Compact、工具交错 | TestClaudeCompactionAnswersInWords、TestCompactedConversationEndsTheRunThatWaitedOnItsCalls、TestCompactedConversationWithoutTheResultsEndsTheRun 通过。未驱动真实手动及自动压缩 |
| 19、24 中断与重复 | TestClaudeRunEndsWhenTheClientLeaves、TestClaudeReplacementAfterCancel、TestClaudeStrictActiveRetry、TestClaudeStrictLostAnswer 通过。活跃多轮的已知重复被拒，不能保证无身份的新 HTTP 请求去重 |
| 20 内存与回收 | TestClaudeIdleLimits、TestClaudeRunsHeldToTheRoom、TestClaudeRoomLetsALeadWaitingOnSubagentsGo、TestClaudeMemRunsFromTheCgroup、TestClaudeOversizedParkedRunIsLetGo 通过。等待队列测试的独立名额问题见下 |
| 21–22 模式边界 | TestClaudeStrictStopsAtFirstAttempt 流式与非流式，图片失败与服务拒绝，均只启动一个 helper 和一个假 CLI；TestClaudeStrictNoPrint 覆盖所有原因码、未知原因、探测与 /usage；原有 TestClaudeTUIThirdPartyRefusalRedoneAsPrint、TestClaudeTUIUnpastedImageRedoneAsPrint 在未开启时通过 |

## 原版复现与未验证项

使用 Go overlay 从 v0.1.7983 恢复相关源文件并运行独立测试。377 KiB 的 65525 / 124020 / 196503 字节分段使 sameRow=false；损坏的第二张图片留下一个文件；恢复失败时日志为 status=200 additional processes=2。三者只说明本地代码路径，不能证明实际事故请求的精确归因。

首次 Linux 网关指定集合按顶层用例计为 585 通过、2 跳过、1 失败，未见 DATA RACE。跳过 TestClaudeTUIRealClaudeCode 与 TestClaudeTUIRealSafeguardResults。失败的 TestClaudeParkedRunsAreBounded 期望保留 16 个等待者，2 GiB 下 claudeRoom 先按 14 的上限淘汰。相同二进制 4 GiB 原样通过。测试修复仅调用既有 freshRoom 为该夹具的 19 个替身预留名额，不改生产阈值或任何断言。2 GiB 下的真实总量限制仍由单独测试验证。

macOS 较宽的 gateway 测试曾在 TestClaudeSearchFetch 的 public.example 假站点出现 502，三个用例失败，后续预算用例等待，已终止该次运行。Linux 容器同组用例包括预算测试通过。未把该次 macOS 运行计为成功。初次 Linux 编译还因 GUI fontconfig 缺失改用与容器一致的 nogui。未验证 Windows、WSL、非 ARM 本地执行或生产 swap 压力。

本地 Dockerfile 构建 magpie-personal:09a183e58803，linux/arm64。独立临时空卷、--network none、2 CPU / 2 GiB，--version 输出 magpie personal-09a183e58803，healthcheck 成功。未连接生产卷，未替换运行中服务。此结果不验证账号、真实图片识别、服务端缓存或限额。

macOS 本地四包完整测试通过，按顶层计 claudetui 114、tuidrive 18、settings 141、settingsapi 24，共 297 个通过。另跳过一个无关的 TestDrivesAgy。Linux 2 CPU / 2 GiB 下的 claudetui 定向 race 用例也通过。tuidrive 在该次定向过滤中没有匹配项，仅计入本地四包结果。

**最终复验**。1900ad5ed 在 2 CPU / 2 GiB Linux 中重编后运行 15 个定向网关 race 测试全部通过。随后重新运行上面的网关完整筛选集，586 个顶层测试通过，2 个真实 CLI 集成测试跳过，0 失败，退出码 0，未报告数据竞争。上述 15 项是子集，不重复累计。用本次测试的模拟事件运行 claude-stats.awk 得到 4 个 turn、2 个 resume、2 次 history 拒绝，与开启统计的测试夹具吻合。

### 并发与故障结果

[逐请求观测记录](stress/results.jsonl) 按行保存首轮及两个额外探针。A–D 每组各运行六次，独立容器，不共享 Claude HOME。下表列出首轮。等候列为成功拿到名额的等待次数与最长时长，不含另列的超时和 TUI 串行初始化。树 / 进程均为峰值，后者扣除 init、监测器和网关测试进程。内存单位 MiB。

| 场景 / 名额 | 请求 / 200 | 其他 | main / auxiliary | CLI 启动 | 等候次数 / 最长 | 树 / 进程 | current / peak |
|---|---:|---|---:|---:|---|---:|---:|
| A / 2 | 12 / 12 | 0 | 12 / 0 | 7 | 5 / 418ms | 2 / 2 | 96.7 / 97.0 |
| A / 3 | 12 / 12 | 0 | 12 / 0 | 8 | 4 / 256ms | 3 / 3 | 102.5 / 102.8 |
| B / 2 | 11 / 11 | 0 | 11 / 0 | 7 | 4 / 637ms | 2 / 2 | 86.0 / 86.5 |
| B / 3 | 11 / 11 | 0 | 11 / 0 | 7 | 3 / 278ms | 3 / 3 | 96.3 / 96.5 |
| C / 2 | 14 / 10 | 400 × 2，499 × 1，503 × 1 | 12 / 0 | 11 | 5 / 273ms | 2 / 2 | 100.7 / 100.8 |
| C / 3 | 14 / 11 | 400 × 2，499 × 1 | 13 / 0 | 12 | 4 / 179ms | 3 / 3 | 112.6 / 112.9 |
| D / 2 | 6 / 6 | 0 | 6 / 3 | 3 | 1 / 812ms | 2 / 8 | 666.3 / 666.3 |
| D / 3 | 6 / 6 | 0 | 6 / 3 | 3 | 0 | 3 / 14 | 711.7 / 712.0 |
| Park / 2 | 5 / 5 | 0 | 5 / 0 | 4 | 2 / 60.068s | 2 / 2 | 85.0 / 85.2 |
| Slow / 2 | 2 / 1 | 502 × 1 | 1 / 0 | 2 | 0 | 1 / 1 | 71.1 / 71.1 |

- A 有 4 个不同 system、工具集和会话，各发一轮双工具、合并两个结果，再发图文。每请求 1 / 0。
- B 父会话发两个 Agent 调用并等待，Early、Late、Third 各发双工具和结果。Summary 命中 `agent_summary_inferred` 形状，这是客户端辅助任务，在模拟 CLI 发出的上游调用仍为 main。父会话忙时 Fork 继承工具截点，校验包含原始任务且不含父会话后续结果。Early 先于父会话结束，Late 后于父会话结束。最后改变 system 继续。每请求 1 / 0，未执行真实模型 Compact。
- C 强制保存后让一次 `--resume` 在初始化前退出，Lost 为 400 resume_failed、0 / 0。Cancel 到达上游后取消，检查原 PID 已退出。Big 带完整 377 KiB 长文本，与多个短请求竞争。Refuse 为模拟服务真实返回的拒绝，400、1 / 0，同 system 的新请求 Retry 换进程成功。再让两个父会话同时等工具，Probe 的名额超时特意缩到 1.2s，两名额下 503、0 / 0，三名额下成功。其余均 1 / 0。
- D 两个主会话都返回两个工具后再发子代理请求，延迟 450ms 交回第一个父会话的结果，子代理也调用两个工具，最后交回第二个父会话的结果。核对工具归属、各自内外两轮 PID 和历史。每会话首轮 1 / 1，工具结果 1 / 0。首轮各树 RSS 峰值依启动顺序为 355.9、369.3、372.5 和 359.5、354.1、370.5。串行启动另外等了 2.752s 和 2.493s，增加名额不能消除该等待。
- Park 保留生产默认的 2 分钟名额等待和 1 分钟工具等待回收策略。首个父进程按策略释放，随后从工具截点恢复，另一个保持原 PID。Probe 总耗时 60.226s，所有请求均 1 / 0。预试曾因 fake MCP 的 35s 超时提前退出，已改为 150s，预试不纳入统计。
- Slow 使恢复进程不回 initialize，使用默认 45s + 20s 窗口，65.048s 后停止，明确返回启动错误 502。Lost 0 / 0，无第二次启动。建议值 75s 会另加 20s，本组没有测试 95s 慢盘。

### 边界保护追加复验（`9c71719cf`）

在补齐 `MAGPIE_CLAUDE_AGENT_SUMMARY`（`bdbe6b1bf`）与 `MAGPIE_CLAUDE_PARK_WAIT`（`9c71719cf`）后，验证结果如下：

- **macOS arm64 沙盒 `-race` 定向集 + 跨平台 `go vet`**（darwin / linux / windows，`nogui`）：`TestClaudeAgentSummaryPolicy`、`TestClaudeParkRoomWait`、`TestClaudeRoomLetsALeadWaitingOnSubagentsGo`、`TestClaudeStrict*`、`TestClaudeRecovery*`、`TestClaudeProtected*`、`TestClaudeIdleLimits`、`TestClaudeSeparateInitBudgets` 全部通过（9.28s），`gofmt` 与三平台 `go vet` 均无报错。
- **Linux 2 CPU / 2 GiB `--network none` 全量 `-race` 回归**（5 个包，另校验 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags nogui,grpcnotrace`）：
  - `internal/claudetui`：111 通过、3 跳过、0 失败、无 DATA RACE；
  - `internal/tuidrive`：15 通过、3 跳过、0 失败、无 DATA RACE；
  - `internal/settings`：139 通过、2 跳过、0 失败、无 DATA RACE；
  - `internal/settingsapi`：24 通过、0 失败、无 DATA RACE；
  - `internal/gateway`（Claude 筛选集）：592 通过、3 跳过（`TestClaudeToolCallbackOnANonLoopbackAddress`、`TestClaudeTUIRealClaudeCode`、`TestClaudeTUIRealSafeguardResults`）、0 失败、无 DATA RACE；其中 `TestClaudeAgentSummaryPolicy`（0.03s）验证 `branch_only` 在 `claudeRoom` 满载时不抢槽直接 400 + `X-Should-Retry: false`、活会话照常 200 复用、`5m` 强制 5m TTL，`TestClaudeParkRoomWait`（0.16s）验证 `MAGPIE_CLAUDE_PARK_WAIT=120ms` 提前释放挂起父进程且无进程残留。
