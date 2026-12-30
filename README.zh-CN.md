<p align="center">
  <img src="docs/assets/banner.svg" alt="GitOL — 你的 Git，你的云。" width="100%">
</p>

<h1 align="center">GitOL</h1>

<p align="center"><strong>你的 Git，你的云。</strong> 把 Git 仓库放在自己的 WebDAV 或 S3 存储里的自托管服务。</p>

<p align="center">
  <a href="https://gitol.chono.vip/"><img src="https://img.shields.io/badge/website-gitol.chono.vip-111111" alt="官网"></a>
  <a href="https://github.com/HinaChono/GitOL/actions/workflows/release.yml"><img src="https://github.com/HinaChono/GitOL/actions/workflows/release.yml/badge.svg" alt="Build and Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-111111.svg" alt="License: MIT"></a>
  <img src="https://img.shields.io/badge/release-v0.0.1-111111" alt="Release v0.0.1">
  <img src="https://img.shields.io/badge/Go-1.27%2B-111111?logo=go&logoColor=white" alt="Go 1.27+">
  <img src="https://img.shields.io/badge/Git-2.40%2B-111111?logo=git&logoColor=white" alt="Git 2.40+">
</p>

<p align="center">
  <a href="README.md">English</a> · <a href="https://gitol.chono.vip/">官网</a> · <a href="docs/architecture.md">架构</a> · <a href="docs/storage-format.md">存储格式</a> · <a href="docs/api/openapi.yaml">API</a>
</p>

GitOL 是一个小型 Go 服务，用你自己的 WebDAV 或 S3 文件夹提供 GitHub 风格网页和标准 Git Smart HTTP。它不需要数据库，也不需要额外的集群：仓库、快照和元数据直接保存在你的存储里，网页界面和 API 都内嵌在程序里。官网地址是 [gitol.chono.vip](https://gitol.chono.vip/)。

<p align="center">
  <img src="docs/assets/screenshots/repo-code-zh-CN.png" alt="GitOL 仓库页面" width="100%">
</p>

<p align="center">
  <img src="docs/assets/screenshots/dashboard-mobile.png" width="18%" alt="移动端工作台">
  &nbsp;
  <img src="docs/assets/screenshots/repo-code-mobile.png" width="18%" alt="移动端仓库页面">
  &nbsp;
  <img src="docs/assets/screenshots/dashboard-zh-CN.png" width="26%" alt="中文工作台">
  &nbsp;
  <img src="docs/assets/screenshots/dashboard-dark.png" width="26%" alt="深色工作台">
</p>

## 当前版本：0.0.1

这是第一个公开版本，包含：

- 基于系统 `git` 的 Smart HTTP：支持 `clone`、`fetch`、`pull`、`push`、分支、标签、强推和删除引用；SHA-1 与 SHA-256 仓库都可以使用。
- 云端存储格式 `format_version = 2`：仓库以普通文件保存在云盘里——原始 `blobs/<oid>`、松散对象 `objects/<oid>`、递归目录索引 `trees/<oid>.json`、JSON 快照 `snapshots/*.json`，以及每个仓库唯一的可变文件 `state.json`。
- 网页端直接读取云端平铺索引。列目录时读取 state、快照、目录索引和提交对象；打开单个文件时只读取该文件的 blob。
- 本地持久化工作仓库和按云端分开的文件上传队列。Git 推送先在本地落盘，再逐个文件上传，读回校验大小和 SHA-256 后删除暂存文件；失败会后台重试，进程重启后也能继续未完成的上传。
- 一个仓库可以连接多个云端。创建时可多选，之后可随时增加或移除连接；每个连接都有独立的同步状态和错误提示，移除连接会删除对应云端上的仓库副本。
- 所有者属于每个仓库，不再绑定存储连接。在仓库设置里修改所有者后会同步到全部云端副本。
- 快照历史、快照恢复、垃圾回收、访问令牌、存储能力探测、后台任务、系统状态和 SSE 更新。
- 黑白 shadcn 风格界面，新的 GitOL 标志，居中顶部导航，GitHub 风格仓库页面，目录优先、名称 A–Z 的排序，以及 README/Markdown 的预览与代码切换。支持中英文、深浅色和 320px 起的响应式布局。
- 内置 TLS 1.3 默认仅启用混合后量子密钥交换，支持自签 ML-DSA-65 证书，管理员口令使用 Argon2id，个人访问令牌只保存 SHA-512 哈希。

## 项目说明与维护方式

- **不接受贡献与合作。** 本项目不接受 Pull Request、代码补丁、合作开发或其他形式的协作，只接受 Issue 反馈。
- **项目完全使用 AI 开发。** 开发者精力有限，项目按随缘方式维护，Issue 不保证及时回复或修复。
- 问题反馈和功能建议请提交到 [GitHub Issues](https://github.com/HinaChono/GitOL/issues)；安全问题请使用 [私密安全报告](https://github.com/HinaChono/GitOL/security/advisories/new)。

## 快速开始

环境要求：Git ≥ 2.40；从源码构建还需要 Go ≥ 1.27。

```bash
git clone https://github.com/HinaChono/GitOL.git
cd GitOL
make build

./bin/gitol init --config gitol.toml --public-url http://127.0.0.1:7280
./bin/gitol serve --config gitol.toml
```

打开 <http://127.0.0.1:7280/ui/> 登录。

1. 在**存储**页面添加 WebDAV 或 S3 兼容的存储连接。全新的文件夹选 `initialize`，已有 GitOL 根目录选 `attach`。
2. 在**新建仓库**页面创建仓库，勾选要连接的云端，并填写所有者与仓库名。
3. 在**访问令牌**页面创建个人访问令牌。
4. 使用 Git 推送：

```bash
git remote add origin http://127.0.0.1:7280/<owner>/<repo>.git
git push -u origin main
# 用户名：任意非空值
# 密码：个人访问令牌
```

Git 推送在文件已经写入本地并进入队列后就会返回。之后各云端在后台上传，进度、错误和重试按钮都在仓库设置的云端连接卡片里。

忘记管理员密码时，停止服务并执行 `./bin/gitol passwd --config gitol.toml`（同时会吊销全部令牌）。执行 `./bin/gitol doctor --config gitol.toml` 可以检查 Git、存储目录、manifest、配置和 TLS。

### Docker

```bash
docker build -t gitol:0.0.1 .
docker run --rm -it -v gitol-data:/data gitol:0.0.1 \
  init --config /data/gitol.toml --data-dir /data --public-url http://127.0.0.1:7280
docker run -d --name gitol -p 127.0.0.1:7280:7280 \
  -v gitol-data:/data -e GITOL_DATA_DIR=/data gitol:0.0.1 \
  serve --config /data/gitol.toml
```

`linux/amd64` 与 `linux/arm64` 的多架构镜像发布在 `ghcr.io/hinachono/gitol`。Docker Compose、systemd、Windows 服务、反向代理和 TLS 配置见 [docs/deployment.md](docs/deployment.md)。

## 工作原理

```text
浏览器 / Git 客户端
        │ HTTPS（TLS 1.3，后量子混合密钥交换）
        ▼
┌─────────────────────────── gitol（单一程序）──────────────────────────────┐
│  网页界面 (/ui)       REST API (/api/v1)       Git Smart HTTP              │
│  认证 · CSRF · 会话 · 令牌 · SSE · 存储探测 · 后台任务                     │
│                                                                           │
│  逻辑仓库注册表（repo_id、所有者、云端连接列表）                           │
│  本地持久化裸仓库 + 逐文件后台上传队列                                     │
│  云端浏览：state → 快照 → 目录索引 → 单个 blob                             │
│  事务处理：租约、快照、恢复、垃圾回收                                      │
└───────────────┬─────────────────────────────────────────────┬─────────────┘
                │ S3 API                                      │ WebDAV
                ▼                                             ▼
┌───────────────────────── 云盘目录 · format_version = 2 ──────────────────────┐
│  .gitol/manifest.json                                                        │
│  repos/<name>/state.json          仓库元数据、所有者、快照指针               │
│  repos/<name>/snapshots/*.json    已提交快照                                 │
│  repos/<name>/trees/<oid>.json    平铺的递归目录索引                         │
│  repos/<name>/blobs/<oid>         原始文件内容                               │
│  repos/<name>/objects/<oid>       松散的 commit / tree / tag 对象            │
└──────────────────────────────────────────────────────────────────────────────┘
```

### 读取

网页端直接使用云端平铺索引：列目录只读取 `state.json`、当前快照、对应的目录索引和提交对象；打开文件时只读取该文件的 blob。Git 的 `clone` / `fetch` 会根据平铺文件在本地拼出裸仓库，再交给真实的 `git upload-pack`。如果另一个 GitOL 实例已经提交了新的快照，而本实例没有待上传的变更，在提供 Git 服务前会先刷新本地镜像。

### 推送与上传队列

1. `git receive-pack` 把接受的 Git 对象写入本地工作仓库 `data/repos/<repo_id>/repo.git`。
2. 计算快照清单，把每个新增文件分别暂存到 `data/queue/<repo_id>/staging/<storage-id>/`，并在 `queue.json` 中记录 SHA-256。
3. 暂存完成后向 Git 客户端返回成功。
4. 对每个已连接的云端，后台工作线程逐个上传暂存文件，读回校验大小和 SHA-256，然后删除暂存文件；全部完成后获取云端写租约，写入快照并提交 `state.json`。
5. 启动时会对比本地 Git 状态和持久化队列，恢复被中断的推送。

### 多云连接

- 创建仓库时会在选中的每个云端写入 `repo_id` 相同的空 `state.json`。
- 新增连接时初始化目标云端（或复用已有同 `repo_id` 副本），把当前仓库文件全部加入队列复制并校验。
- 移除连接时会取消该云端的上传任务，删除云端副本，并清理对应的队列和暂存文件。至少要保留一个连接。
- 修改所有者、描述或默认分支时立即更新本地元数据，并向所有云端排队提交元数据更新。
- 删除仓库会删除全部云端副本、本地元数据、工作仓库和队列文件。

## 存储支持

每个存储连接在写入前都会做真实的能力探测。

| 后端 | 验证情况 | 写入协调 |
| :--- | :--- | :--- |
| 支持条件写的 S3 兼容存储 | VersityGW POSIX（单元测试、实时 S3 测试、双实例 Git 流程） | `cas`，在 `state.json` 中写入内联租约 |
| 支持条件写的 WebDAV | 内置测试服务器 | `cas` |
| 支持独占 `LOCK`/`UNLOCK` 和 `MKCOL` 的 WebDAV | 内置测试服务器 | `server-lock` |
| 不支持条件写或锁、或语义不稳定的 WebDAV | 内置测试服务器 | 显式 `single-writer`（上传仍会在后台重试） |

## 配置

```toml
[server]
bind = "127.0.0.1:7280"
public_url = "http://127.0.0.1:7280"
default_owner = "gitol"
data_dir = "./data"
tls_enabled = false
tls_require_pq = true

[cache]
max_bytes = 1073741824
```

存储连接可以在网页上添加，也可以写进 `[[storages]]` 配置。完整说明见 [`configs/gitol.example.toml`](configs/gitol.example.toml) 与 [docs/deployment.md](docs/deployment.md)。敏感字段支持 `${ENV_VAR}` 占位符，不会以明文写回配置文件。

## 安全说明

- 内置 TLS 仅支持 TLS 1.3，`tls_require_pq = true` 时只允许混合后量子密钥交换；自动生成的证书是 ML-DSA-65。
- 管理员口令使用 Argon2id（`m = 64 MiB, t = 2, p = 1`）；个人访问令牌只保存 SHA-512 哈希；会话和 CSRF 令牌随机生成并做恒定时间比较。
- GitOL 不对云端静态数据加密。blob、对象、快照和 JSON 都是普通文件，方便直接迁移和读取；能访问存储桶或目录的人就能读取仓库内容。需要时请使用存储服务商提供的静态加密并限制凭据。
- 原始 HTML/JS/CSS 以附件形式下载；内联 SVG 带沙箱 CSP；README 里的原始 HTML 会被过滤。
- 个人访问令牌无法调用管理接口；Git 推拉使用 HTTP Basic + 令牌；使用 Cookie 的修改请求必须带 CSRF 令牌和允许的 `Origin`。

更多内容见 [SECURITY.md](SECURITY.md) 与 [docs/security.md](docs/security.md)。

## 构建与发布

仓库只有一个 GitHub Actions 工作流：[`.github/workflows/release.yml`](.github/workflows/release.yml)。每次推送到 `main` 会构建网页资源，并交叉编译以下单文件程序：

- Windows x64（`windows/amd64`）与 Windows arm64（`windows/arm64`）
- Linux x64（`linux/amd64`）与 Linux arm64（`linux/arm64`）
- macOS Intel（`darwin/amd64`）与 Apple Silicon（`darwin/arm64`）

同时会构建并推送 `linux/amd64`、`linux/arm64` 多架构 Docker 镜像到 `ghcr.io/hinachono/gitol`，然后把单文件程序和 `SHA256SUMS` 发布到 `internal/version/version.go` 中版本对应的 GitHub Release（当前为 `v0.0.1`）。整个构建放在一个 job 中完成，不使用 QEMU 和平台矩阵。

## 文档

| 文档 | 内容 |
| :--- | :--- |
| [架构](docs/architecture.md) | 组件、读写流程、上传队列、多云连接、API 与界面 |
| [存储格式](docs/storage-format.md) | 云盘目录布局、快照、目录索引、队列暂存、租约、GC 与故障情况 |
| [部署](docs/deployment.md) | 配置、TLS、反向代理、Docker、systemd、Windows 服务、备份与诊断 |
| [存储提供商](docs/providers.md) | 能力探测、协调模式与各服务说明 |
| [安全](docs/security.md) | 威胁模型、后量子 TLS、认证、静态数据边界与加固清单 |
| [API 参考](docs/api/openapi.yaml) | `/api/v1` 的 OpenAPI 3.1 契约 |
| [开发](docs/development.md) | 本地环境、测试、实时 S3 与发布流程 |
| [测试说明](tests/README.md) | 单元测试、集成测试与 Playwright 测试说明 |
| [更新日志](CHANGELOG.md) | 版本记录 |

## 开发与测试

```bash
make bootstrap     # 安装 Go 模块与 pnpm 依赖
make web-test      # Vitest（19 项）
make test          # Go 单元测试
make test-race     # Go 竞态检测
make lint          # go vet + ESLint + TypeScript
make integration   # 双实例 WebDAV、SHA-256、TLS，可选实时 S3
make e2e           # Playwright（24 项、响应式矩阵、截图）
make build         # 构建 web/dist 并生成 bin/gitol
```

目录结构：`cmd/gitol`（命令行）、`internal/core`（格式、存储适配器、Git 工具、仓库读取、缓存、事务）、`internal/server`（HTTP、API、Git、网页界面、上传队列）、`internal/config`、`internal/instance`、`web/`（React 19、Vite、Tailwind、shadcn/ui）、`tests/`。

## 范围

GitOL 0.0.1 是单管理员的个人 Git 托管服务。不提供仓库内置 Issue、Pull Request、Actions、多用户角色、Git LFS 或联邦功能，也不对仓库静态数据做应用层加密。

## 许可证

MIT License © 2026 HinaChono。详见 [LICENSE](LICENSE)。
