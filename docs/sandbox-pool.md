# 两台机器的沙箱池

沙箱池是可选部署：复用现有 PostgreSQL，不需要 Kubernetes、额外数据库或预热容器。默认 Compose 仍从本机 Unix socket 访问 Broker。池模式下，每台 Go 后端默认连接本机网关；两个网关都能访问两台机器上的 Broker。每台机器保留自己的 Docker 容器、会话目录和磁盘配额。

```text
chat-lite A ──mTLS── 网关 A ──┬── PostgreSQL（唯一的归属记录）
chat-lite B ──mTLS── 网关 B ──┤
                            ├──mTLS── 节点 A 的 sandbox-broker
                            └──mTLS── 节点 B 的 sandbox-broker
```

## 会话归属和故障行为

- 同一账号在不同设备打开同一会话时，`conversationID` 不变；入口用同一个 ID 路由启动、续期、执行、文件读写和删除。Go 后端不挂载远端工作目录。
- 首次调用 `ensure` 时，若数据库还没有该 ID 的归属，网关检查两台节点的已有工作目录和会话容量。发现已有工作目录就沿用它；两台都有同 ID 的目录则拒绝路由，需人工核对。两个网关即使同时选中不同节点，数据库主键也只允许一条记录；两个网关都按最终写入的节点转发。实际容器准入仍由 Broker 决定。
- 容器空闲 30 分钟后回收，节点归属和本机工作目录仍保留。同一节点可以重新创建容器并使用原目录。显式删除会话才删除该目录。
- 已分配的会话不会自动换节点；节点掉线时报告不可用，不会重放结果未知的 Bash 命令。还没登记归属的 ID 必须能检查两台节点，否则不能确定其中一台是否有旧目录，会明确拒绝分配。已登记且在健康节点上的会话不依赖另一台。
- 网关之间不通信、不同步归属文件。两者使用同一个可写 PostgreSQL 数据库，不要把查询指向只读副本。数据库不可达时网关返回不可用，不猜测归属。备份数据库，并保持两个网关的节点 ID 与物理机对应一致。没有跨节点磁盘复制或透明故障切换。后端原有 Nginx 会话路由继续保留，正在生成的聊天任务及停止操作仍归原 Go 进程管理。

## 配置

两台工作节点都需要表格沙箱镜像 `chat-lite-table-sandbox`、Docker，以及符合[原沙箱部署要求](sandbox-execution.md)的工作区磁盘。Broker 和网关使用独立的 `chat-lite-sandbox-control` 镜像，Go 后端使用 `chat-lite-backend`。下例地址仅是占位，需替换为能经私网访问的地址；网关和节点只绑定私网 IP，用防火墙限制对端来源。不要把沙箱 API 或 Docker socket 暴露给浏览器或公网。

每跳均验证服务端和客户端证书。服务端证书的 SAN 必须与调用 URL 的主机名或 IP 一致；客户端证书须包含 `clientAuth`。建议用四套独立信任：后端只信网关服务端 CA，网关只接受后端客户端 CA；网关访问节点只信节点服务端 CA，节点只接受网关客户端 CA。证书路径为**容器内**绝对路径，私钥不入库，宿主机文件权限仅允许部署服务读取。

**工作节点**：两台各放一份 `/etc/chat-lite/sandbox-worker/config.json`，`listen` 改成各自私网地址：

```json
{
  "listen": "10.20.0.11:9444",
  "tls": {
    "ca": "/etc/chat-lite/sandbox-worker/gateway-client-ca.pem",
    "cert": "/etc/chat-lite/sandbox-worker/worker.pem",
    "key": "/etc/chat-lite/sandbox-worker/worker.key"
  }
}
```

**调度入口**：两台各放一份 `/etc/chat-lite/sandbox-gateway/config.json`。`listen` 改成各自私网地址，节点列表保持一致，两份 `databaseURL` 指向同一个可写 PostgreSQL 数据库。配置包含数据库凭据，禁止入库。建议为网关单独创建账号，只授予连接数据库、使用 `public` schema 和对 `public.sandbox_ownership` 的 `SELECT`、`INSERT` 权限；不要授予 `UPDATE`、`DELETE` 或建表权限。跨主机访问 PostgreSQL 时应验证服务端证书，例如配置下方的 `sslmode=verify-full` 和受信 CA：

```json
{
  "listen": "10.20.0.11:9443",
  "databaseURL": "postgresql://sandbox_gateway:REPLACE_ME@db.internal:5432/chat_lite?sslmode=verify-full&sslrootcert=/etc/chat-lite/sandbox-gateway/db-ca.pem",
  "tls": {
    "ca": "/etc/chat-lite/sandbox-gateway/app-client-ca.pem",
    "cert": "/etc/chat-lite/sandbox-gateway/gateway-server.pem",
    "key": "/etc/chat-lite/sandbox-gateway/gateway-server.key"
  },
  "workerTLS": {
    "ca": "/etc/chat-lite/sandbox-gateway/worker-server-ca.pem",
    "cert": "/etc/chat-lite/sandbox-gateway/gateway-client.pem",
    "key": "/etc/chat-lite/sandbox-gateway/gateway-client.key"
  },
  "workers": [
    {"id": "node-a", "url": "https://10.20.0.11:9444"},
    {"id": "node-b", "url": "https://10.20.0.12:9444"}
  ]
}
```

**Go 后端**：每台后端机器放 `/etc/chat-lite/sandbox-client/config.json`，Compose 将它挂载成 `/etc/chat-lite/sandbox-client.json`。`url` 填本机网关的私网地址（B 机示例改为 `https://10.20.0.12:9443`）：

```json
{
  "url": "https://10.20.0.11:9443",
  "tls": {
    "ca": "/etc/chat-lite/sandbox-client/gateway-server-ca.pem",
    "cert": "/etc/chat-lite/sandbox-client/app-client.pem",
    "key": "/etc/chat-lite/sandbox-client/app-client.key"
  }
}
```

## 切换顺序

1. 停止接入新聊天并等在跑的任务完成，再切换。**同一 Docker daemon 不可同时运行两个 Broker**：Broker 启动时会清理旧沙箱容器，原工作目录保留。保留两台机器的 `/var/lib/chat-lite/table-sandbox`，不要交换目录。
2. 先在同一个 PostgreSQL 数据库准备好 `public.sandbox_ownership`（DDL 见 [`go/schema.sql`](../go/schema.sql)）。新版 Go 后端正常启动时也会应用这个 schema；如果先启动网关，由数据库管理员提前执行建表语句并授权。若曾运行本地 `.owner` 文件版网关，先停掉旧网关，按下节迁移归属。
3. 准备好私网、防火墙和证书。切到池模式前，确认旧单机 Broker 已停止；每台节点运行 `bash deploy/rebuild-sandbox-pool.sh`，只构建、更新 Broker 和网关。已有 worker 镜像可复用；需要显式制作 worker 时参考[分项构建与发布](runtime-images.md)。
4. 在后端机器用 Docker Compose **v2.24.4+** 运行 `bash deploy/rebuild-backend.sh --pool`，只构建、更新 `chat-lite`。
5. 切换前后核对：已存在会话仍能读原工作区。让同一会话先走网关 A、再走网关 B，确认两次都命中同一节点和工作目录。计划内停一台节点时，确认已归属另一台的会话仍能继续，掉线节点上的会话不会被重新创建到健康节点。测量两台机器的空闲和执行峰值内存，不用容器内存上限代替实测。

### 从本地 `.owner` 文件迁移（仅旧版网关用户）

旧版在 `/var/lib/chat-lite/sandbox-routing` 里每个会话存一个 `<会话 ID 的十六进制编码>.owner` 文件，内容是节点 ID。停掉旧网关以后，先备份该目录，把文件名去掉 `.owner` 后按十六进制解码，和文件内容一起导入 `public.sandbox_ownership`。只导入旧网关已发布的 `.owner` 文件，不导入 `.bind-*` 临时文件；校验每行的节点 ID 与现用配置一致，包括**已经绑定但尚未创建工作目录**的记录。如数据库已有同一会话的相同归属可跳过；如归属不同，停止切换、核对工作目录和备份，不覆盖任何一边。没使用过旧版网关可以跳过这一步；本机 Broker 之前留下的工作目录仍可在两台节点都可达时被发现。

池模式产生新归属后，不要直接恢复到旧的按后端本机访问方式：新会话的沙箱未必落在旧 Nginx 为它选的后端所在机器上。回退前先保留归属清单，确认各会话工作区位置。
