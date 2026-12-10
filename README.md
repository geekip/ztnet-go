# ZTNET Go

复用 [ZTNET](https://github.com/sinamics/ztnet) 原版前端与管理功能，将服务端迁移为 **Go + SQLite**。构建后的页面、样式、图标和翻译嵌入一个 Go 可执行文件，服务器原生运行，无需 Node.js、PostgreSQL 或 Docker。

当前版本：**`v0.2.0-alpha.2`**。上游基线为 [`ecca2cabed92aa6ef964561c03df7808ab4ec82a`](https://github.com/sinamics/ztnet/tree/ecca2cabed92aa6ef964561c03df7808ab4ec82a)。保留原版 35 个页面、117 个组件、11 种语言和页面使用的 135 个 tRPC procedure；Next.js 的路由、认证、服务端数据加载和 Socket.IO 连接改为集中适配层，由 Go 提供接口与 SSE。

项目按 GPL-3.0 发布，保留上游许可和版权声明，详见 [来源与第三方许可](THIRD_PARTY_NOTICES.md)。这是独立移植项目，不是 ZeroTier 或上游 ZTNET 的官方发行版。

## 已接入的功能

| 原版功能 | Go 服务端实现 |
| --- | --- |
| 网络与成员管理 | 网络创建/编辑/删除，授权、IP 地址池、IPv4/IPv6、DNS、管理路由、MTU、多播、桥接 |
| 成员表格与元数据 | 分页、排序、筛选、名称、描述、私人/组织备注、标签标记、暂存、永久删除、恢复 |
| Flow Rules | 使用原规则编译器生成控制器规则、tags 与 capabilities；编译器嵌入 Go 进程 |
| 用户与组织 | 多用户、角色、用户组、到期和网络配额、组织成员权限、转移网络、邀请与组织聊天 |
| 认证 | 用户名/邮箱密码、会话与设备管理、TOTP、一次性恢复码、密码重置、邮件验证、OAuth/OIDC |
| 管理设置 | 控制器地址和密钥热更新、网络归属分配、平台设置、审计与状态日志、保留期清理 |
| 邮件与 Webhook | SMTP、原邮件模板编辑器、组织通知、事件订阅、HTTPS Webhook 与可选 HMAC 签名 |
| ZeroTier Central | 用户独立的 Central 凭据及网络、成员管理接口 |
| Planet | 原生生成签名 World、根节点与端点配置、下载 Planet、导入/导出配置和签名密钥、恢复原文件 |
| 备份恢复 | SQLite 一致性快照、加密配置密钥、可选 ZeroTier 数据、上传/下载、版本确认和恢复前快照 |
| 自动化 API | 原版 `/api/v1` 路由和个人/组织 API token；早期 Alpha API 保留为仅管理员使用 |

这些是已实现的代码路径。外部身份提供商、邮件服务器、Central 和第三方 Webhook 仍需要部署者自己的配置；功能覆盖不等于所有供应商及所有浏览器组合已完成生产验收。当前版本继续标记为 Alpha。

## 下载与快速运行

从 [Releases](https://github.com/geekip/ztnet-go/releases) 下载压缩包与 `checksums.txt`。Linux x86_64 使用 `amd64`，aarch64 使用 `arm64`。两个架构均以 `CGO_ENABLED=0` 编译，不依赖 glibc，可用于 Alpine。

```sh
grep 'linux_amd64.tar.gz$' checksums.txt | sha256sum -c -
tar -xzf ztnet-go_0.2.0-alpha.2_linux_amd64.tar.gz
cd ztnet-go_0.2.0-alpha.2_linux_amd64
cp config.example.json config.json
chmod 600 config.json
```

配置已有 ZeroTier 服务。例如数据目录为 `/data/app/zerotier/server`：

```json
{
  "http": {
    "listen": "127.0.0.1:3000",
    "secure_cookie": false,
    "public_url": "http://127.0.0.1:3000"
  },
  "database": {"path": "./data/ztnet.db"},
  "zerotier": {
    "url": "http://127.0.0.1:9993",
    "token_file": "/data/app/zerotier/server/authtoken.secret",
    "home": "/data/app/zerotier/server",
    "timeout_seconds": 10
  }
}
```

`zerotier.home` 可省略，默认取 token 文件所在目录。相对路径以配置文件所在目录为基准。普通网络管理只需读取 token；使用 Planet 或 ZeroTier 文件备份恢复时还需相应目录的读写权限。

```sh
./ztnet-go admin create --config config.json --username admin
./ztnet-go serve --config config.json
```

管理员密码要求 12–128 字节，交互输入，不存在默认密码。自动化可用 `--password-stdin`。空数据库也支持原版注册流程创建首个管理员；上线前应先完成管理员初始化。

在桌面访问服务器的本地监听端口：

```sh
ssh -L 3000:127.0.0.1:3000 root@服务器地址
```

打开 `http://127.0.0.1:3000`。若使用公开 HTTPS 域名，将 `http.public_url` 改为实际来源地址并启用 `secure_cookie`；邮件中的邀请、验证、密码重置链接和 OAuth 回调使用该地址。反向代理与 OpenRC 配置见 [部署说明](docs/deployment.md)。

## 从 v0.1 升级

停止 ZTNET Go，备份原数据库及配置，替换可执行文件后启动。程序自动将 SQLite schema 1 升级到 2，已有账号保留并设为管理员。原网络仍由 ZeroTier 控制器保存；尚未绑定平台归属的网络会出现在管理员的未分配网络列表，分配后即可使用原版个人或组织页面管理。成员旧名称和备注在读取时导入新元数据。

首次启动新版本会在数据库目录生成 `master.key`，用于加密 SMTP、Central、控制器和 MFA 等敏感字段。后续备份应覆盖整个数据目录。恢复功能会重新加密导入数据并注销现有会话。需要回退旧版本时，应恢复升级前的数据库；旧版本不能读取新的 schema。

ZeroTier 核心、已有身份和 Planet 不会因升级自动重新生成。只有在相应管理页面执行操作时才修改这些文件。恢复 ZeroTier 文件前需先停止 ZeroTier，保持 ZTNET Go 运行，恢复完成后再启动核心；Planet 文件变更后也需重启 ZeroTier 生效。

## 开发、测试与发布

构建环境使用 Go **1.27.5**、Node.js **24**、npm、Python 3、Git、make 和 tar。Python 仅用于打包和发布元数据，不是服务器运行依赖。

```sh
make build
make check
./dist/ztnet-go version
make package
```

开发时分别运行 Go 后端和 Vite：

```sh
go run ./cmd/ztnet serve --config config.json
npm --prefix web run dev
```

`/api` 由开发服务器代理到本地 Go 服务。开发配置的 `http.public_url` 应与 Vite 浏览器入口一致，也可在开发环境省略该项。生产静态资源通过 `go:embed` 嵌入二进制。前端详细适配说明见 [web/README.md](web/README.md)。

检查覆盖 SQLite、认证和会话、权限隔离、邀请、MFA、模拟 OIDC、REST token 范围、成员删除恢复、网络输入校验、Flow Rules、状态采样、控制器热更新、审计、邮件模板、Webhook 及备份恢复。Planet 编码和签名逐字节对照官方 ZeroTier One 1.16.2 生成的参考向量。原版前端 DOM 测试使用实际 tRPC batch/SuperJSON 客户端，验证登录、网络创建、成员授权、组织聊天、中文路由、主题和会话失效。

可使用现有 ZeroTier 二进制复现原版协议联测（脚本只使用临时数据目录，不修改正在使用的服务）：

```sh
python3 scripts/integration-controller.py --zerotier /path/to/zerotier-one
```

本次本地联测已使用真实 ZeroTier One **1.16.2** 验证 tRPC 登录、网络创建/修改/删除、IP 地址池/路由、Flow Rules、成员授权/暂存/永久删除/恢复、备注、组织和聊天、API token、Planet 生成/下载/配置导出/重置，以及 SQLite 备份恢复和会话失效。

CI 执行前端构建、Go 格式/静态检查/测试、双架构打包，并在 Alpine 3.24 中实际运行 amd64 二进制。arm64 为交叉编译产物，目前没有 arm64 实机验收。DOM 测试不替代完整浏览器视觉测试，控制器 API 联测也不代表远端设备之间的 P2P 或转发已验收。

`main` 的 `VERSION` 变更、匹配的版本标签或显式发布工作流，在 CI 成功后生成 Release。带 `alpha` 的版本标记为预发布，已有版本不会覆盖。普通提交和 PR 不自动发版。

## 数据和运行边界

“单文件”指 WebUI 应用只有一个可执行文件；SQLite、密钥、配置、备份和 ZeroTier 数据保存在程序之外。ZeroTier One 仍是独立服务，处理组网、P2P、中转和网络控制器协议。此项目不重写或捆绑 ZeroTier 核心。

本版备份格式为 ZTNET Go SQLite 格式，不直接导入上游 PostgreSQL dump。Webhook 使用有限内存队列，未实现跨进程持久重试。成员状态表示该控制器观察到的连接情况，不能据此断言任意两个远端成员已建立直连。

- [部署、升级与故障排查](docs/deployment.md)
- [架构与数据归属](docs/architecture.md)
- [HTTP API](docs/api.md)
- [版本记录](CHANGELOG.md)
- [项目来源与第三方许可](THIRD_PARTY_NOTICES.md)
