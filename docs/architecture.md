# 架构：ZTNET 原界面、Go 后端与 SQLite

## 运行结构

v0.2 的前端复用 [sinamics/ztnet](https://github.com/sinamics/ztnet/tree/ecca2cabed92aa6ef964561c03df7808ab4ec82a) 的页面、组件、主题、图标和语言文件。构建时使用 Vite 生成静态资源，由 Go 的 `go:embed` 放入同一个可执行文件。原有 Next.js 路由、服务端渲染、鉴权客户端及事件连接经过适配，业务服务由 Go 实现。

部署环境需要 `ztnet-go` 二进制、配置、可写数据目录及已经运行的 ZeroTier One。Node.js、npm、Next.js 服务器和 PostgreSQL 不属于运行依赖。ZeroTier One 仍是独立进程：WebUI 管理其控制器 API，不承担组网协议、UDP 打洞或成员业务流量转发。

```mermaid
flowchart TD
    Browser["浏览器：ZTNET 页面"] --> Panel["Go HTTP 服务与内嵌静态资源"]
    Panel --> API["会话、tRPC 兼容接口与 REST API"]
    API --> DB["SQLite：账户、组织、归属与附加数据"]
    API --> Controller["ZeroTier 本地控制器 API"]
    API --> Central["ZeroTier Central API"]
    Controller --> Core["独立 ZeroTier One 进程"]
```

## 数据归属

| 数据 | 权威来源与处理方式 |
|---|---|
| 用户、密码摘要、会话、2FA、设备和 API token | SQLite；浏览器会话和 REST token 分开验证。 |
| 组织、成员角色、网络归属、配额与通知设置 | SQLite；后端逐个网络核对归属。 |
| 网络参数、授权、地址池、管理路由、规则编译结果 | ZeroTier 控制器；Go 校验后调用真实 API。 |
| 成员显示名、私有备注、标签说明、路由备注和规则源 | SQLite；控制器没有的附加信息由平台保存。 |
| 实时成员状态与缓存 | 控制器成员和 peer 数据；缓存用于组织统计和已暂存成员显示。 |
| 状态历史 | Go 后台采样写入 SQLite；只代表本服务器观察到的连接。 |
| 身份、controller.d、planet、local.conf | 配置指定的 ZeroTier Home。 |
| SMTP、Central、OIDC 和控制器等敏感设置 | SQLite 内加密；数据库旁的 master.key 负责解密。 |

SQLite 与控制器不构成跨服务事务。先完整校验输入和权限，控制器更新成功后再保存本地附加数据。如果第二步失败，接口会说明控制器已经更新，避免把失败伪装成全部回滚。后续读取以控制器真实状态为准，不以 SQLite 的旧 authorized 值代替实际授权。

## 后端模块

| 路径 | 职责 |
|---|---|
| cmd/ztnet、internal/config | 启动、版本、本机账户管理、配置校验和路径解析。 |
| internal/compat/app.go | 原前端 tRPC 传输、HTTP 会话与 SSE。 |
| internal/compat/accounts*、auth*、mfa.go、oauth.go | 注册、登录、账户、恢复、2FA 和 OIDC。 |
| internal/compat/organizations*、invitations.go | 组织、角色、配额、邀请、聊天、通知和 Webhook 设置。 |
| internal/compat/network*、member*、central.go | 网络、成员、附加数据、Central 和 REST 更新。 |
| internal/compat/flow.go | Goja 中执行原 ZeroTier 纯 JavaScript 规则编译器，不启动 Node.js。 |
| internal/compat/status.go | 成员刷新、SSE、去抖状态历史及保留期。 |
| internal/compat/admin.go、controller.go | 控制器热更新、统计、未分配网络和审计。 |
| internal/compat/settings.go、mail*、webhooks.go | 设置、模板、SMTP 与真实 Webhook 投递。 |
| internal/compat/backup.go、planet.go、world.go | SQLite/ZeroTier 备份恢复及原生 Planet 生成、导入和重置。 |
| internal/compat/rest.go | 原 ZTNET /api/v1 形状的 Bearer token 接口。 |
| internal/store | SQLite 迁移、密码摘要、会话和审计存储。 |
| internal/zerotier | 带超时、响应上限和凭据隔离的控制器客户端。 |
| internal/httpapi、internal/webui | 同源 HTTP 服务、静态资源和兼容入口挂载。 |
| web/src/compat | 浏览器路由、鉴权、API 和事件适配。 |

## 权限边界

个人网络由其所有者访问；组织网络根据 SQLite 中的真实组织归属检查角色。请求中的 organizationId 不能覆盖数据库归属。组织 networkConfigRole 进一步约束地址池、路由、DNS、IPv6 和规则修改。成员数和网络数配额在服务端执行；设置成员配额的组织不能将网络改为自动授权所有加入者的公共网络。

只读组织成员不能读取成员私有备注。彻底移除永久删除的成员将允许该设备作为新加入请求再次出现，因此组织内要求管理员权限。浏览器修改请求需要会话和 CSRF token；REST 使用独立 token，并检查 PERSONAL / ORGANIZATION 范围。

控制器 URL 和 token 为实例级管理员设置，保存后立即热切换；正在进行的请求在原客户端上完成。浏览器只得到是否配置密钥的标志。Central 使用当前账户凭据，禁止跟随重定向或把凭据发到私网目标。

## 成员生命周期和状态

- **暂存**：先撤销控制器授权，清空 IP、tags 和 capabilities，再保留平台元数据。
- **永久删除**：保留标记和附加信息，设备重新出现时仍识别为已删除。
- **恢复**：清除删除标记，保留备注；不会默认重新授权，仍授权的恢复需先检查配额。
- **彻底移除**：删除控制器成员及平台备注、标签关联和缓存，之后可重新收到加入请求。

后台每 10 秒刷新本地成员并通过 SSE 通知页面。状态日志按管理员配置采样；变化连续出现两次才记录，首次采样、重启和重新启用只建立基线。历史查询按网络成员关系及加入/恢复时间过滤，防止同一节点加入另一网络后暴露此前历史。Direct、Relay、Offline 是该控制器的 peer 观察结果，不代表任意两台客户端之间的 P2P 测量。

外部修改、会写缓存的网络查询、后台同步和备份恢复共用写锁。同步在锁内重查网络是否仍存在，避免删除或恢复后写回旧快照。读取失败返回真实错误，不生成虚构状态。

## 备份与构建

SQLite 备份使用 VACUUM INTO 一致快照，并保存 master.key。丢失该密钥将无法恢复加密设置。ZeroTier 组件另包含受支持的身份、控制器、Planet 和配置文件；原 ZTNET PostgreSQL 备份不能直接作为本项目的 ztnet-go-sqlite-v1 归档导入。

恢复 ZeroTier 文件前必须停止独立核心服务，保持 WebUI 运行，恢复完成后再启动核心。详情见 [原生部署](deployment.md)。

前端构建结果嵌入 Go，SQLite 使用无 CGO 驱动。Linux amd64/arm64 分别构建，部署不依赖 glibc。规则编译由嵌入源码与 Goja 完成。自动化测试覆盖权限、CRUD、配额、恢复、分页、备注、规则、状态采样、控制器热切换等；真实 API 联调不替代多节点、不同 NAT 和长期负载验证。各版本实际验证结果以 Release 和 CI 为准。
