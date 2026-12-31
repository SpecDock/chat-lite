# chat-lite

个人 AI 对话应用，支持流式聊天、联网搜索、文件分析、图片生成和会话检索。

## 功能

- 账号与会话管理
- SSE 流式对话、联网搜索和网页抓取
- 文件上传、云文件及受限 Bash 沙箱（Python / Go / Java）
- 图片生成、PDF 文本提取与 OCR
- 基于 PostgreSQL 的会话检索

## 技术栈

React 19、TypeScript、Vite、Go 1.26、PostgreSQL、Redis、MinIO、Docker。

## 本地开发

需要 Node.js `24.18.x`、Go `1.26` 和 Docker Compose。后端还需配置 PostgreSQL、模型 API；Redis、MinIO 用于相应功能。

启动本地数据服务：

```bash
cd go
docker compose up -d
```

在仓库根目录配置 `.env` 后，启动后端：

```bash
cd go
go run ./cmd/server
```

另开终端，在仓库根目录启动前端：

```bash
npm ci
npm run dev
```

前端默认运行于 `5179`，API 请求代理到本机 `3000` 端口。配置模板见 `go/config/config.yaml`；密钥请只放在 `.env`，不要提交到版本库。

## 构建

```bash
npm run typecheck
npm run build
```

## 部署

```bash
bash deploy/build-web.sh                       # Web 构建 + 更新 Nginx
bash deploy/rebuild-backend.sh --pool          # Go 构建 + 只更新 chat-lite（池模式）
bash deploy/rebuild-sandbox-pool.sh            # 沙箱控制镜像 + 只更新 Broker、网关
```

三个脚本分别构建并更新各自的服务，同一主机串行运行，不联动重启其他服务。上面的命令不是首次部署顺序；如果启用池模式，先按[双机沙箱池文档](docs/sandbox-pool.md)完成 PostgreSQL、私网和证书配置。单机模式下，沙箱脚本使用 `--standalone`，后端脚本不加 `--pool`。首次构建依赖镜像、版本切换和回退边界见[分项构建与发布](docs/runtime-images.md)。

通用命令沙箱还要求宿主预先启用 ext4 或 XFS project quota；未满足硬配额前置条件时会拒绝执行，不降级为无配额目录。新版执行卡片来自服务端独立记录，旧正文卡片仅作为未验证历史内容兼容。工作区归属、网络与部署边界见 [会话沙箱执行方案](docs/sandbox-execution.md)。

## 目录结构

```text
src/web/   前端
 go/       Go 后端与数据库配置
sandbox/   文件分析沙箱
 deploy/   部署脚本与 Nginx 配置
docs/      项目文档
```
