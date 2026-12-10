# ZTNET Go

使用 **Go + React + SQLite** 的 ZeroTier 管理后台。前端静态资源嵌入 Go 可执行文件，运行机无需 Node.js、PostgreSQL 或 Docker。

项目参考 [ZTNET](https://github.com/sinamics/ztnet) 的管理场景，首版采用原创界面和后端实现，按 GPL-3.0 发布。它通过本地 HTTP API 管理已有 ZeroTier 控制器，不包含 ZeroTier 网络核心，也不重新生成现有 Planet。

**当前阶段：`v0.1.0-alpha.1`。** 适用于单管理员、单控制器场景；尚未实现 ZTNET 的完整多组织、OAuth、Webhook、Flow Rules 文本编译或 Planet 生成功能。

## 功能

- 管理员登录、会话、修改密码和 CLI 密码重置。
- 查看控制器状态、网络列表与成员。
- 创建、编辑、删除网络；配置地址池和管理路由。
- 授权或取消授权成员，编辑静态 IP、桥接与自动分配选项。
- 在 SQLite 保存成员名称、备注及管理操作审计。
- 同源 React 页面、HttpOnly 会话 Cookie、修改操作 CSRF 校验。
- Linux amd64 / arm64 无 CGO 构建；提供 Alpine OpenRC 服务示例。

## 下载与快速运行

从 [Releases](https://github.com/geekip/ztnet-go/releases) 下载对应架构的压缩包和 `checksums.txt`。Linux x86_64 对应 `amd64`，aarch64 对应 `arm64`。

```sh
grep 'linux_amd64.tar.gz$' checksums.txt | sha256sum -c -
tar -xzf ztnet-go_0.1.0-alpha.1_linux_amd64.tar.gz
cd ztnet-go_0.1.0-alpha.1_linux_amd64
cp config.example.json config.json
chmod 600 config.json
```

编辑 `config.json`，指定已有控制器的地址及 token 文件。例如当前 ZeroTier 数据在 `/data/app/zerotier/server`：

```json
{
  "http": {"listen": "127.0.0.1:3000", "secure_cookie": false},
  "database": {"path": "./data/ztnet.db"},
  "zerotier": {
    "url": "http://127.0.0.1:9993",
    "token_file": "/data/app/zerotier/server/authtoken.secret",
    "timeout_seconds": 10
  }
}
```

相对文件路径以配置文件所在目录为基准。运行账号需要读 token 文件，并能写入数据库所在目录。

创建管理员时交互输入密码，随后启动：

```sh
./ztnet-go admin create --config config.json --username admin
./ztnet-go serve --config config.json
```

密码要求 12–128 字节；没有预设管理员或默认密码。自动化场景可以使用 `--password-stdin`，从标准输入传入密码。

本机访问 `http://127.0.0.1:3000`。从桌面访问服务器可使用 SSH 转发：

```sh
ssh -L 3000:127.0.0.1:3000 root@服务器地址
```

然后在桌面浏览器打开 `http://127.0.0.1:3000`。公开 HTTPS 入口、专用服务账号和开机启动见 [部署说明](docs/deployment.md)。

## 开发与构建

CI 使用 Go **1.27.5** 和 Node.js **24**。本地还需要 npm、Python 3、Git、make、tar 及 SHA-256 工具；Python 用于打包许可证与发布元数据，不是运行依赖。

```sh
make build
make check
./dist/ztnet-go version
```

`make build` 安装锁定的前端依赖、构建静态资源、嵌入并编译 Linux amd64 程序。`make check` 检查 Go 格式、静态检查、Go 测试和前端 DOM 交互测试。需要其他本地目标时可使用：

```sh
GOOS=darwin GOARCH=arm64 make build
```

开发时，可在两个终端分别运行后端与 Vite（`/api` 代理到后端）：

```sh
go run ./cmd/ztnet serve --config config.json
```

```sh
npm --prefix web run dev
```

开发前同样需要通过 `go run ./cmd/ztnet admin create ...` 创建管理员；前端开发服务器与生产同源部署的行为差异应在合入前通过实际二进制复核。

生成两个 Linux 架构的发布包：

```sh
make package
```

产物位于 `dist/release/`，每个包包含可执行文件、示例配置、OpenRC 服务、文档和适用许可证。发布包不包含数据库、管理员密码或 ZeroTier 身份。

## CI 与发布

每次 push / PR 执行前端构建与 DOM 交互测试、Go 检查与测试、双架构打包。CI 在 Alpine 3.24 容器里实际运行 amd64 程序，检查 CLI、HTTP 健康接口、管理员登录和 SQLite；容器仅用于 CI，服务器部署为原生运行。

只有以下事件在检查全部通过后发布 Release：

1. `main` 分支的 `VERSION` 文件发生变更；首次加入 `VERSION` 也会发布。
2. 推送与 `VERSION` 完全一致的 `v*` 标签。
3. 在 `main` 上手动运行工作流并选择 `publish=true`。

普通代码提交和 PR 不会自动发版。包含 `-alpha` 等后缀的版本标为预发布；已存在的 Release 不会被覆盖。发布使用仓库的 `GITHUB_TOKEN`，仅发布 job 申请 `contents: write`。

**验证范围：** amd64 配置了 CI Alpine 运行检查；arm64 是交叉编译产物，当前 CI 不进行 arm64 实机运行。单元测试使用模拟控制器；首版本地另外启动了真实 ZeroTier One **1.16.2**，通过其 HTTP API 验证了登录、网络创建/读取/修改/删除、地址池与路由、成员授权与撤销、名称备注、审计和注销。这些本地 API 测试已通过；尚不代表用户服务器部署或多节点 P2P、路由转发的端到端验证。

前端交互使用 Vitest/JSDOM 与 Testing Library 验证，不等同于完整浏览器视觉验收。

## 数据与边界

SQLite 保存平台账号、会话、备注和审计。网络配置及成员授权以 ZeroTier 控制器为准。ZeroTier 的 `identity.secret`、`controller.d` 与 Planet 相关文件仍在原数据目录，完整备份需要同时覆盖两部分。

单文件指一个 WebUI 可执行文件；SQLite 及其 WAL/SHM 文件、配置与现有 ZeroTier 数据在程序之外。界面中的控制器在线状态不表示任意两台远端成员之间都已建立 P2P 连接。

- [部署、升级与故障排查](docs/deployment.md)
- [架构与数据归属](docs/architecture.md)
- [HTTP API](docs/api.md)
- [版本记录](CHANGELOG.md)
- [项目来源与第三方许可](THIRD_PARTY_NOTICES.md)
