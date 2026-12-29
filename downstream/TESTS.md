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
