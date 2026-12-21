# 设计文档

> 存放**现行**设计文档：描述当前架构与需求的落地形态。
> 历史设计过程、实施记录、一次性计划文档不在此维护 —— 那些是一次性的过程材料，
> 不是现行架构（现行架构见 [`../../ARCHITECTURE.md`](../../ARCHITECTURE.md)）。

## 目录

| 文档 | 状态 | 说明 |
|------|------|------|
| [identity-and-access-design.md](identity-and-access-design.md) | E1 已发布 | 企业化 E1：用户目录 + 会话/Cookie + API Key 生命周期 + OIDC JIT + 审计真实身份；E2 项目作用域、E3 审批合规只给边界 |
| [project-scope-design.md](project-scope-design.md) | E2-P1 已实现 | 项目/用户组/项目授权、`authz.Decide` 单点决策、任务/仓库写项目隔离；镜像/历史/Webhook/MCP/AI 留待 E2-P2 |
| [acp-external-agent-design.md](acp-external-agent-design.md) | 实施中 | 外部 AI coding 工具接入（ACP）：执行后端可插拔、内置 eino / acpx / 原生 stdio 三种后端、领域工具经本服务 `/mcp` 复用、权限与治理边界 |
| [history-sync-design.md](history-sync-design.md) | 现行 | 历史同步（双仓内容差异发布）：计划 → 冲突裁决 → 移植 → 推送 + 审计链 |
| [history-sync-baseline.md](history-sync-baseline.md) | 实测基线 | 历史同步的实测数据来源（可复现 + 回归门禁） |
| [migration-dual-write-design.md](migration-dual-write-design.md) | M2/M3 已实现（待发版） | 仓库搬迁双写（跨实例 GitLab）：搬迁活动状态机 + 旧仓唯一写/新仓只读跟随 + Git/元数据双写 + 校验豁免切换回滚 + 前端/CLI/MCP/Skill |

## 约定

- **一份事实源**：架构与接口面的真源是 `ARCHITECTURE.md` 与代码，本目录只写「为什么这么做」与「怎么落地」。
- **文档要能被检索**：标题里带上领域词（历史同步 / ACP / 镜像…），别用「方案二」这种代号。
- **实测优先**：能测的数字不要靠估；基线单独成文并标明复现方式。
- **改一侧同步另一侧**：服务端行为变了（工具语义、接口、权限），对应的 `skills/` 与 README 同步更新。
