# 架构

## 组件

```mermaid
flowchart TD
    Browser["浏览器"] --> HTTP["Go HTTP 服务"]
    HTTP --> UI["内嵌 React 静态资源"]
    HTTP --> API["认证、权限与管理 API"]
    API --> Store["SQLite 平台数据"]
    API --> Client["ZeroTier HTTP 客户端"]
    Client --> ZT["已有 ZeroTier 控制器"]
    ZT --> Files["原 ZeroTier 数据目录"]
```

`ztnet-go` 是管理应用。它使用 ZeroTier 本地 API 创建和修改网络，不转发成员的业务流量，不实现 ZeroTier 协议，也不代替 Planet 根节点。后端和前端同源，浏览器只取得管理后台会话，不取得 ZeroTier 管理 token。

## 数据归属

| 数据 | 权威来源 |
|---|---|
| 管理员、密码摘要、会话 | SQLite |
| 成员名称、备注、操作审计 | SQLite |
| 网络参数、成员授权、分配地址、管理路由 | ZeroTier Controller API |
| 节点身份、控制器持久化状态、Planet | 原 ZeroTier Home |

首版按请求读取控制器数据；只有界面附加信息写入 SQLite。修改网络与授权时，后端先校验输入和管理会话，再调用控制器接口，并记录实际结果。数据库事务不跨越 HTTP 请求。

SQLite 与控制器不共享一个原子事务。控制器成功而本地元数据保存失败时，需要明确呈现结果，并重新读取控制器状态；不能从本地“已授权”字段推断网络侧已经生效。

## 模块

| 路径 | 职责 |
|---|---|
| `cmd/ztnet/` | CLI、管理员初始化、进程启动与版本 |
| `internal/config/` | 配置校验和文件路径解析 |
| `internal/httpapi/` | HTTP 接口、会话、CSRF、请求校验 |
| `internal/store/` | SQLite、身份与会话、附加信息和审计 |
| `internal/zerotier/` | 控制器客户端、超时和错误处理 |
| `internal/webui/` | 编译后的内嵌静态资源 |
| `web/` | React 源码及前端构建 |
| `scripts/` | 构建、许可证收集、打包与 CI 验证 |

## 身份与权限

当前是管理员面板，不提供公开注册。管理员通过本机 CLI 创建；后端仍对每一个管理 API 验证会话。修改请求还需 CSRF token。认证状态和私有控制器 token 是两套独立凭据。

控制器连接由部署配置指定，浏览器不能请求后端代理任意地址。成员和网络 ID 按 ZeroTier 格式校验。API 不把控制器 token 或原始上游错误中的凭据返回浏览器。

## 扩展方向

后续可增加组织与网络归属、后台状态采样、标准 OpenAPI 描述、通知和 Planet 管理。引入多用户时必须将网络归属授权放在后端；引入缓存时需定义控制器状态的同步与失效策略。Flow Rules 文本编译和 Planet 生成具有各自格式、工具及许可要求，应作为明确模块引入。

## 构建

前端先编译为静态 HTML/JS/CSS，然后复制到 `internal/webui/dist` 供 `go:embed` 嵌入。Go 使用无 CGO 的 SQLite 驱动，Linux 产物无需 glibc 动态链接。不同操作系统和 CPU 架构仍需各自构建和验证。

构建与运行分别管理：Go、Node、npm、Python 等是构建工具；部署机器只需二进制、配置、可写数据目录，以及已经运行的 ZeroTier 控制器。
