# git-ferry 多副本 K8s 部署

双副本（或更多）部署所需的全部清单。`mode: distributed` 的硬约束
（MySQL + durable_queue + Redis + mirror_lock_fail_closed）由 core
`ValidateDeploymentMode` 在启动期 fail-fast 把关，缺一项拒绝启动。

## 文件

| 文件 | 内容 |
|---|---|
| `namespace.yaml` | gitferry 命名空间 |
| `mysql.yaml` | 演练凭据 Secret |
| `mysql-sts.yaml` | MySQL 8 StatefulSet + Service |
| `redis.yaml` | Redis 7（无持久化，演练）+ Service |
| `gitferry.yaml` | ConfigMap + Secret + Deployment(2 副本) + Service |

## 部署

```bash
kubectl apply -f namespace.yaml
kubectl apply -f mysql.yaml -f mysql-sts.yaml
kubectl apply -f redis.yaml
kubectl apply -f gitferry.yaml
```

密钥经环境变量注入（`GIT_SYNC_DB_DSN` / `GIT_SYNC_REDIS_ADDR` /
`GIT_SYNC_API_KEY` / `GIT_SYNC_BOOTSTRAP_ADMIN_PASSWORD` /
`ENCRYPTION_KEY` 等见 gitferry.yaml 的 Secret 段）。

## 分布式演练（部署后可重复跑）

前提：`kubectl -n gitferry port-forward svc/gitferry 8890:8890`（或两个
终端分别 `port-forward pod/<A>` 与 `pod/<B>` 以命中不同副本）。

1. **登录限流跨副本**：A 副本连错密码 5 次（`POST /api/v1/auth/login`，
   触发 `auth.login.max_failures`）→ 换 B 副本继续错 ⇒ 仍被限（共享
   `login_throttles` 表），非「每副本各自 5 次」。
2. **webhook 触发窗跨副本**：建 repo+rule（MinInterval=300）→ 事件 1 打
   A 副本（占窗）、事件 2 打 B 副本 ⇒ 日志出现 `skipping due to min
   interval`（共享 SET NX EX 窗口），旧行为会放行（频率 ×副本数）。
3. **杀副本接管**：制造一个队列作业（无平台凭据会在执行期失败，不影响
   接管链路验证）→ `kubectl -n gitferry delete pod <A>` → 5 分钟内
   （`jobLeaseTTL`）reaper 放回 pending（attempt+1）→ B 认领执行。
   断言：无双重执行、attempt +1、最终 failed（无平台属预期）。
4. **健康与指标**：两副本 `/health` 全绿；`/metrics` 里队列等待直方图/
   接管/毒丸计数有数（TD-8 公平性决策的生产数据入口）。
