# Agent 执行

[English](../agent-runtime.md) | **简体中文** | [文档目录](README.md)

[源码](../../agent/agent.go) · `github.com/sofiworker/keel/agent`

根 `Agent` 负责模型调用、工具、输入调度、Context 更新和 Store 提交。通过
`New` 或 `NewAgent` 创建，并显式提供 `WithPrompt`。

公开生命周期如下。

- `NewSession` 创建并选中持久 Session，支持 `WithSessionModel` 和
  `WithSessionWorkspace`。
- `Run` 第一次使用时创建 Session，之后继续当前 Session。
- `RunWithSession` 按 ID 加载 Session 并执行。
- `Chat` 执行一次临时请求，不访问 Store。

同一 Agent 同时只能运行一个入口。取消 Run 后会提交中断 Turn，并将尚未取出的
输入保留在该 Session 的队列中。每个 Session 拥有独立队列，切换 Session ID
不会把旧 Session 的待处理消息交给新 Session 执行。
待处理队列只保存在进程内，不属于 Store Checkpoint。进程重启后，Source 需要重新
投递尚未确认的消息。`InputWriter` 只在对应 `Source.Run` 调用期间有效。

模型和工具失败会记录到 Checkpoint。Store 提交失败返回 `ErrCheckpoint`，并停止
后续外部操作。运行期间可以通过 Agent 的控制方法处理审批、延迟工具结果、输入
修改和 Turn 取消。
