# Git conventions

**English** | [简体中文](../zh-CN/development/git-conventions.md) | [Project standards](README.md) | [Documentation](../README.md)

## Branches and worktrees

1. Before switching branches or creating a worktree, run `git status --short --branch`
   and `git worktree list`. Preserve unrelated changes, including untracked files.
2. Create or reuse a short-lived task branch for one verifiable change. Use
   `<type>/<topic>` with a short lowercase English topic, digits and hyphens.
   Types are `feat`, `fix`, `chore`, `refactor`, `docs`, `test`, `perf`, `build` and `ci`.
   Examples include `fix/http-shutdown` and `docs/development-guide`.
3. If isolation is useful, map the branch to `.worktrees/<type>/<topic>/`. Verify the
   branch and worktree status before reuse. Keep a branch checked out in one worktree.
   Keep the task small enough to integrate promptly.

## Commits and pull requests

Follow [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/).
Write `<type>(<scope>): <description>` with a concise Chinese description. The scope
is optional. Use `!` before the colon or a `BREAKING CHANGE:` footer for an incompatible
change. Explain the impact and migration.

```text
docs: 整理开发约束和模块检查入口
fix(net): 关闭监听器时保留活动连接
refactor(http)!: 移除 RequestOf.Data 的 context 参数
```

Review the staged diff with `git diff --cached` before committing. Keep unrelated
formatting, generated files and other work out of the commit.

- Explain the problem, chosen approach and tradeoffs in the PR. Link related issues.
- List affected packages and modules, commands run, results and any failures or skips.
- For public behavior, API or flag changes, include tests and update both READMEs
  and affected guides. For breaking changes, include the old and new usage in the
  [migration guide](../migration.md) and record the change in the [changelog](../../CHANGELOG.md).

## Authorization

AI agents need explicit instructions to commit, push or merge. Permission to commit
locally does not include a push. Pushing, tagging, publishing a release and deploying
each require maintainer authorization. See the [release process](../release.md).
