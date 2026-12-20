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
