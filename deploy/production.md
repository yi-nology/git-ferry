# 生产部署 runbook（单机 Docker，sync.git.me 拓扑）

> 2026-12-21 实战验证：v1.17.0 → v3.35.0 复活+升级全流程按本 runbook 执行。
> 多副本 K8s 部署见 [k8s/README.md](k8s/README.md)。

## 拓扑

```
浏览器 → sync.git.me (hosts → 192.168.108.235)
       → 235 openresty 反代 /opt/1panel/www/sites/sync.git.me/proxy/root.conf
       → http://10.44.55.72:8890 (Docker Compose)
```

- **72**:ARM64 麒麟 V10,`/opt/git-sync-compose/`(compose + data 卷),内网可达 om-gitlab / gitcode,无公网出口
- **235**:openresty 承载前端静态资源与反代(前端不在后端二进制里)

## 升级流程(本地构建直传,不依赖 GitHub Release)

```bash
# 1) 本地构建带版本戳的 arm64 二进制
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  go build -ldflags "-X github.com/yi-nology/git-ferry/internal/version.Version=vX.Y.Z" \
  -o /tmp/git-ferry-vX.Y.Z-linux-arm64 .

# 2) 传到 72(72 可直连;走 235 跳板亦可)
scp /tmp/git-ferry-vX.Y.Z-linux-arm64 root@10.44.55.72:/opt/git-sync-compose/git-ferry-vX.Y.Z

# 3) 72 上构建本地镜像(不动 cr 仓库)
cd /opt/git-sync-compose
cat > /tmp/Dockerfile.up <<EOF
FROM cr.kylinos.cn/kylin-insight/git-ferry:<当前版本tag>
COPY git-ferry-vX.Y.Z /usr/local/bin/git-ferry
EOF
docker build -f /tmp/Dockerfile.up -t cr.kylinos.cn/kylin-insight/git-ferry:vX.Y.Z-local .

# 4) 备份(必做)
cp data/git_sync.db data/git_sync.db.bak-<旧版本>-$(date +%Y%m%d)
cp docker-compose.yml docker-compose.yml.bak-<旧版本>

# 5) 切镜像 + 拉起
sed -i "s|git-ferry:<旧tag>|git-ferry:vX.Y.Z-local|" docker-compose.yml
docker-compose up -d

# 6) 验证
docker-compose ps                            # healthy
curl -s http://127.0.0.1:8890/health         # database/redis/service ok
curl -s -H "X-API-Key: <key>" http://127.0.0.1:8890/api/v1/platforms   # token 解密正常
curl -s -H "X-API-Key: <key>" http://127.0.0.1:8890/api/v1/repos?limit=5
```

## 回滚

```bash
cd /opt/git-sync-compose
cp docker-compose.yml.bak-<旧版本> docker-compose.yml
docker-compose up -d        # 数据库迁移不可自动回退,需一并恢复 git_sync.db.bak
cp data/git_sync.db.bak-<旧版本>-<日期> data/git_sync.db
docker-compose restart git-sync-service
```

## 大版本升级注意(v1.x → v3.x)

- 首启自动跑 sqlite 迁移(schema 一路到当前版),期间服务不可用,大库(400MB 级)耗时分钟级
- **E1 鉴权底座**:已配共享 API Key 的存量部署自动生成 admin 账号(不拒启);
  初始密码落 `data/bootstrap-admin-password.txt`(0600),首次登录后改密并删除该文件
- **凭据加密**:平台 token 用 `ENCRYPTION_KEY`(env)经 argon2id 派生——**密钥不变则旧 token 可解**;
  丢钥 = 所有平台凭据重录
- 首启后 cron 会追赶积压的到期任务,`sync.max_concurrent` 是保护上限,
  "too many concurrent sync tasks" 属预期,随队列排空消失

## 配置要点(v3.32+)

- `mode: distributed` 多副本模式由 core 启动期 fail-fast 把关(需 MySQL+durable_queue+Redis
  +mirror_lock_fail_closed),单机 Docker 部署保持 standalone 即可
- `server.trusted_proxies`(CIDR):反代部署必须配置,否则限流与审计看到的全是代理 IP
- `sync.history_retention_days` > 0 才启用执行历史/审计日志的保留期清理
