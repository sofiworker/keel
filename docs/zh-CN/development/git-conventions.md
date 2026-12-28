# Git 约定

[English](../../development/git-conventions.md) | **简体中文** | [项目开发约束](README.md) | [文档目录](../README.md)

## 分支与工作树

1. 切换分支或创建工作树前，执行 `git status --short --branch` 和 `git worktree list`。
   保留已有改动和未跟踪文件，避免把无关内容带入当前任务。
2. 一个短期任务分支只承载一项可验证的变更。新建或复用 `<type>/<topic>` 分支，
   主题用简短的小写英文、数字和连字符。类型选用 `feat`、`fix`、`chore`、`refactor`、`docs`、
   `test`、`perf`、`build` 或 `ci`，例如 `fix/http-shutdown`、`docs/development-guide`。
3. 需要隔离时，工作树目录使用 `.worktrees/<type>/<topic>/`。复用前确认分支与工作树状态，
   同一分支只在一个工作树中检出。控制变更规模，便于尽快集成。

## 提交与拉取请求

提交遵循 [Conventional Commits](https://www.conventionalcommits.org/zh-hans/v1.0.0/)，
格式为 `<type>(<scope>): <中文描述>`。作用域可省略，描述应简短明确。
破坏性变更在冒号前加 `!` 或使用 `BREAKING CHANGE:` 页脚，说明影响和迁移方式。

```text
docs: 整理开发约束和模块检查入口
fix(net): 关闭监听器时保留活动连接
refactor(http)!: 移除 RequestOf.Data 的 context 参数
```

提交前用 `git diff --cached` 逐项确认暂存内容，排除无关格式化、生成物和其他任务的改动。

- PR 说明解决的问题、方案及取舍，附上相关 issue 链接。
- 列明受影响的包和模块、验证命令、结果、失败或跳过原因。
- 公开行为、API 或命令行参数变更要附测试，同步两份根 README 和相关指南。
  破坏性变更还要在[迁移指南](../migration.md)中给出新旧用法，并写入[变更记录](../../../CHANGELOG.md)。

## 授权范围

AI 代理执行提交、推送或合并前须获得对应操作的明确授权。允许本地提交不包含推送权限。
远程推送、打 tag、发布和部署分别需要维护者授权，详见[发布流程](../release.md)。
