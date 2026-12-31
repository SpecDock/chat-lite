# 分项构建与发布

| 脚本 | 构建 | 只更新的服务 |
| --- | --- | --- |
| `bash deploy/build-web.sh` | `web`，导出到 `deploy/www/chat` | `nginx` |
| `bash deploy/rebuild-backend.sh --pool` | `runner`（Go API）；复用预制后端运行环境 | `chat-lite` |
| `bash deploy/rebuild-sandbox-pool.sh` | `sandbox-control`（Broker 和网关）；默认复用 worker 镜像 | `sandbox-broker`、`sandbox-gateway` |

单机 Unix socket 模式，用 `bash deploy/rebuild-sandbox-pool.sh --standalone` 构建并更新 Broker，再用 `bash deploy/rebuild-backend.sh` 更新 Go 后端。池模式的首次安装、数据库与私网配置见[双机沙箱池](sandbox-pool.md)。放在同一物理机上的三个脚本共用 `/var/lock/chat-lite-backend-deploy.lock`，不会并发构建。手工 Docker 命令不受这个锁保护。

## 依赖镜像

- **Go 调整运行依赖**：用 `bash deploy/rebuild-backend.sh --pool --build-runtime --runtime-image localhost/chat-lite/backend-runtime:新版本` 显式制作后端运行环境并发布 Go 后端。首次缺少默认环境时，也可直接加 `--build-runtime`。普通发布只编译 Go API，不重建 PDF 工具或沙箱组件。
- **沙箱调整 Python、Go、JDK 或启动脚本**：用 `bash deploy/rebuild-sandbox-pool.sh --build-worker --sandbox-image localhost/chat-lite/table-sandbox:新版本` 显式制作 worker 并发布沙箱池。首次缺少 worker 时，也可直接加 `--build-worker`。平时只编译 Broker 和网关，并复用现有 worker。
- **跨机器复用**：可用 `docker save` / `docker load` 分发依赖镜像，也可把镜像推到自己的仓库；脚本不会推送。`--runtime-image` 和 `--sandbox-image` 接受固定版本或 digest，只有明确的远程仓库引用才会在缺失时拉取。制作新环境必须选固定标签，不能用 digest 作为输出标签。`localhost/` 默认标签只表示本机镜像，不代表存在仓库。已存在的预制环境不做远端最新版本检查。

默认预制环境版本为 `localhost/chat-lite/backend-runtime:2026-11-17-v1` 和 `localhost/chat-lite/table-sandbox:2026-11-17-v1`。旧的 `reuse-47-20261117` 或 `reuse-182-20261117` 可作为本机复用来源；有歧义时请显式指定版本。跨机镜像必须与目标 CPU 架构匹配。Go 模块和 Docker 基础镜像未缓存时，即使复用运行环境，构建也可能需要联网。

## 维护与回退

- Web 先构建并暂存新文件，再切换目录和重建 Nginx。不会为了释放内存而停 Go 后端或沙箱池。
- Go 与沙箱控制面在维护窗口内各自停止负责的服务，以低并发编译，构建或健康检查失败时尝试恢复旧版。Go 在 `MemAvailable` 低于 756 MiB 时不开始编译；`GOMEMLIMIT` 是软目标，不是 Docker 内存硬限额或 OOM 保证。在 2 GB 节点上，如果还没有足够内存，可以在另一台同架构机器制作依赖镜像再导入。
- 重启 Broker 会清理它管理的旧容器，不会删除持久工作区，但运行中的沙箱命令可能中断；选无任务执行的维护窗口。沙箱网关健康检查只核对本机监听，不代替双机实际执行或数据库断线验证。
- 脚本不会修改宿主配额、服务器 `.env`、数据库服务或证书。镜像回退不回滚应用已执行的数据库 DDL，也不能恢复被中断的进程。

只更新后端 `.env` 不需要重编镜像。单机模式：

```bash
docker compose -f docker-compose.backend.yml up -d --no-build --pull never --no-deps --force-recreate chat-lite
```

池模式在同一命令的 `up` 之前再加 `-f docker-compose.sandbox-client.yml`，避免丢失沙箱客户端配置。普通 `restart` 不会重新注入 `.env`。
