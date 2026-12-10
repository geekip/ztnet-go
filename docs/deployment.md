# 原生部署

## 前提

v0.2 将复用的 ZTNET 前端和 Go 后端打包在 ztnet-go 二进制中，数据库使用 SQLite。运行机器无需 Docker、Node.js、npm 或 PostgreSQL，已有 ZeroTier One 继续单独运行。

- Linux x86_64 选择 amd64 发布包；aarch64 选择 arm64。
- 准备正常工作的控制器 API，如 http://127.0.0.1:9993。
- 服务账号需要读取对应 authtoken.secret，并写入 WebUI 数据目录。
- 使用 Planet、完整 ZeroTier 备份或恢复时，还需对应 Home 文件读写权限。只读 token 足以管理网络，不足以修改身份目录。

发布包包含程序、示例配置、OpenRC 文件、文档和许可证。保留 LICENSE、licenses/ 和第三方声明，分发修改后的程序需遵守相关许可证。

## 配置

以下配置用于本机 HTTP 测试或 SSH 转发。home 和 token_file 必须对应同一个 ZeroTier 实例：

```json
{
  "http": {
    "listen": "127.0.0.1:3000",
    "secure_cookie": false,
    "public_url": "http://127.0.0.1:3000"
  },
  "database": {
    "path": "/var/lib/ztnet-go/ztnet.db"
  },
  "zerotier": {
    "url": "http://127.0.0.1:9993",
    "token_file": "/data/app/zerotier/server/authtoken.secret",
    "home": "/data/app/zerotier/server",
    "timeout_seconds": 10
  }
}
```

| 配置 | 作用 |
|---|---|
| http.listen | WebUI/API 共用地址，默认仅监听本机。 |
| http.secure_cookie | HTTPS 入口设 true，纯 HTTP 测试设 false。 |
| http.public_url | 浏览器使用的唯一外部来源，例如 https://ztnet.example.com 或 https://ztnet.example.com:8443。用于写请求的 Origin 校验、邮件链接、邀请和 OIDC 回调。不要填写 API 路径。 |
| database.path | SQLite 路径；同目录保存 master.key 和 backups/。 |
| zerotier.url | 默认控制器 API，包括协议与端口。 |
| zerotier.token_file | token 文件路径；请求时重新读取，支持核心轮换 token。 |
| zerotier.home | 实际 ZeroTier 数据目录；省略时采用 token 所在目录。 |
| zerotier.timeout_seconds | 默认 HTTP 超时，范围 1–120 秒。 |

相对路径以配置文件所在目录为基准。管理员可在界面中覆盖实例控制器 URL/密钥，立即生效；清空恢复部署默认值。ZT_ADDR、ZT_SECRET 环境变量优先，存在时对应界面字段不能覆盖。

## Alpine / OpenRC

在发布包解压目录执行：

```sh
addgroup -S ztnet
adduser -S -D -H -h /var/lib/ztnet-go -s /sbin/nologin -G ztnet ztnet
install -m 755 ztnet-go /usr/local/bin/ztnet-go
mkdir -p /etc/ztnet-go /var/lib/ztnet-go
chown ztnet:ztnet /var/lib/ztnet-go
chgrp ztnet /etc/ztnet-go
chmod 750 /etc/ztnet-go /var/lib/ztnet-go
cp config.example.json /etc/ztnet-go/config.json
chown root:ztnet /etc/ztnet-go/config.json
chmod 640 /etc/ztnet-go/config.json
```

修改数据库与 ZeroTier 路径。源码中的模板位于 deploy/config.example.json。

### token 权限

ZeroTier 由 root 运行且 Home 为 /data/app/zerotier/server 时，可用专用组授予遍历和 token 读取：

```sh
addgroup -S ztapi
addgroup ztnet ztapi
chgrp ztapi /data/app/zerotier/server
chmod g+x /data/app/zerotier/server
chgrp ztapi /data/app/zerotier/server/authtoken.secret
chmod 640 /data/app/zerotier/server/authtoken.secret
```

同时确认父目录可遍历。不要递归扩大整个目录权限，identity.secret 与 Planet 签名私钥继续严格保护。核心重建 token 后检查文件组和权限。这组授权只适用于网络管理；界面备份身份或写 Planet 还需要具体文件权限，也可继续由 root 在本机维护这些文件。

### 初始化与启动

以服务账号创建管理员，终端会隐藏密码输入：

```sh
su -s /bin/sh ztnet -c '/usr/local/bin/ztnet-go admin create --config /etc/ztnet-go/config.json --username admin@example.com'
```

使用实际邮箱方便通知和恢复。自动化可附加 --password-stdin，从受保护输入源提供密码。v0.2 也提供注册流程，第一位注册用户成为管理员；公开部署可先完成本机初始化，再按需调整注册开关。

```sh
install -m 755 ztnet-go.openrc /etc/init.d/ztnet-go
rc-update add ztnet-go default
rc-service ztnet-go start
rc-service ztnet-go status
```

源码服务文件位于 deploy/openrc/ztnet-go，日志为 /var/log/ztnet-go.log 和 /var/log/ztnet-go.err.log。OpenRC 使用 supervise-daemon。前台排查时先停止后台 WebUI，再运行：

```sh
su -s /bin/sh ztnet -c '/usr/local/bin/ztnet-go serve --config /etc/ztnet-go/config.json'
```

## 浏览器入口

### SSH 转发

保留 listen=127.0.0.1:3000、secure_cookie=false，在桌面执行：

```sh
ssh -L 3000:127.0.0.1:3000 root@服务器地址
```

访问 http://127.0.0.1:3000。其他用户需要邮件邀请和恢复链接时，应改用他们可访问的 HTTPS origin。

### HTTPS 反向代理

设置 public_url 为实际 HTTPS origin，secure_cookie=true。Nginx 示例保留 SSE 连接并允许备份上传：

```nginx
location / {
    proxy_pass http://127.0.0.1:3000;
    proxy_http_version 1.1;
    proxy_set_header Host $http_host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_buffering off;
    proxy_read_timeout 180s;
    client_max_body_size 350m;
}
```

TLS 证书沿用实际站点配置。9993/TCP 是控制器管理接口，无需给浏览器开放；浏览器通过 WebUI 会话工作。节点通信仍使用 ZeroTier 自身的 UDP 端口和云安全组规则。

### 排查登录返回 403 invalid_origin

从 v0.2.0-alpha.2 起，如果配置了 `http.public_url`，浏览器写请求的 `Origin` 必须与该地址的协议、主机和有效端口一致。HTTPS 的 443 和 HTTP 的 80 可以省略。多层代理即使将上游 Host 改为 `127.0.0.1:3000`，Go 也按配置的外部来源校验。保留浏览器的原始 Origin。转发头不会扩大允许的来源范围。

如果没有配置 `public_url`，服务端按收到的 Host 校验地址和端口。启用 Secure Cookie 或直接使用 TLS 时要求 HTTPS。v0.2.0-alpha.1 总是按后端收到的 Host 比较，标准 HTTPS 单域名站点可在实际代理 `/api/` 的 location 里设置 `proxy_set_header Host $host;`，避免上游地址或多出的 `:443` 导致误判。

可以对只接受 GET 的会话接口发送一次 POST，检查请求是否通过同源校验。请将示例域名替换为浏览器地址栏中的实际来源。

```sh
panel_url='https://ztnet.example.com'
curl -i -X POST -H "Origin: $panel_url" "$panel_url/api/auth/session"
```

应用返回 `405 METHOD_NOT_SUPPORTED` 和 `Use GET` 表示同源检查已通过。若返回 `403 invalid_origin`，核对实际加载的配置、浏览器来源和最终代理层。请勿清空或覆盖 Origin，也不要通过关闭安全 Cookie 处理这个错误。域名、IP、localhost 和不同端口属于不同的浏览器来源。

## 邮件和 OIDC

管理员邮件设置支持 SMTP、认证与加密模式。先发送测试邮件，再启用组织通知、邀请和恢复。public_url 是收件人浏览器访问地址，不能填写内部监听地址或 /network 页面路径。

OIDC 环境变量放入实际服务启动环境，然后重启 WebUI：

```sh
OAUTH_ID='身份提供商客户端 ID'
OAUTH_SECRET='身份提供商客户端密钥'
OAUTH_WELLKNOWN='https://id.example.com/.well-known/openid-configuration'
OAUTH_SCOPE='openid profile email'
OAUTH_ALLOW_NEW_USERS='false'
OAUTH_EXCLUSIVE_LOGIN='false'
```

提供商登记的回调必须为：

```text
https://ztnet.example.com/api/auth/callback/oauth
```

无 discovery 的提供商可分别使用 OAUTH_AUTHORIZATION_URL、OAUTH_ACCESS_TOKEN_URL、OAUTH_USER_INFO。生产端点用 HTTPS。先确认 OIDC 登录、账户关联和管理员权限，再考虑开启 OAUTH_EXCLUSIVE_LOGIN=true。

组织 Webhook 默认要求 HTTPS 公网目标；私网接收端可由部署者设置 WEBHOOK_ALLOW_PRIVATE_TARGETS=true，仍禁止 loopback、link-local 和云元数据地址。Central API key 在用户设置中填写，与本地控制器 token 分开存储。

## 现有网络与 Planet

已有网络初始出现在管理员的“未分配网络”列表。分配给实际账户后，该账户才能访问；进入组织使用所有权转移功能。读取控制器不会自动把全部网络归给首个访问者。

原 alpha SQLite 中的成员显示名和备注，在网络获得归属后首次读取成员时导入。原 ZTNET 的 PostgreSQL 数据库不能直接替换本项目 SQLite 文件。

Planet 页面读取 zerotier.home 的身份，支持生成、导入和重置。修改实际 planet/local.conf 后需重启对应 ZeroTier 核心，使其重新加载配置；WebUI 不执行系统服务停止和启动。使用自建 Planet 的其他节点也需要匹配的 Planet 文件和可达 UDP endpoint。

## 备份、恢复与升级

### 平台与控制器备份

WebUI 备份用 SQLite VACUUM INTO 生成一致快照，并保存 master.key，归档位于数据库旁 backups/。数据库归档含账户、组织、归属、备注、规则源、日志及解密设置所需密钥，应按完整管理凭据保管。

运行中可能存在 WAL/SHM，不要只复制单个 .db 文件。手工离线备份先停止 WebUI，复制完整数据目录和配置。丢失 master.key 将无法解密原设置。

选择 ZeroTier 组件时还需读取身份、controller.d、planet、local.conf、zt-mkworld 等文件。SQLite 的事务一致性不等于运行中的 ZeroTier 文件集也在同一时间点。需要完整控制器恢复点时，先停止核心、保持 WebUI 运行，再创建包含 ZeroTier 的备份。

### 恢复顺序

恢复 ZeroTier 文件时，先停止独立核心，服务名按实际安装调整：

```sh
rc-service zerotier stop
```

**保持 ztnet-go WebUI 运行**，在备份页面上传本项目归档、选择数据库/ZeroTier 组件并完成恢复。核心停止期间网络列表连接错误属于预期；备份页仍由 Go 提供。核心仍在运行时，恢复 ZeroTier 文件的请求会被拒绝。

确认恢复成功后再启动核心：

```sh
rc-service zerotier start
```

使用自定义脚本管理核心时，改用相应脚本。只恢复 SQLite 不要求停止核心，但数据库网络归属须对应当前控制器身份。恢复可能撤销当前会话，需用备份中账户重新登录。备份格式为 ztnet-go-sqlite-v1，原 ZTNET/PostgreSQL 归档不能直接导入。

### 升级

先备份、停止 WebUI、替换匹配架构的二进制，再启动。保留配置、数据库所在目录、master.key 和 ZeroTier Home。迁移由程序执行，旧版本未必能打开新 schema，回退需匹配的数据备份。

## 密码恢复和排查

```sh
su -s /bin/sh ztnet -c '/usr/local/bin/ztnet-go admin reset-password --config /etc/ztnet-go/config.json --username admin@example.com'
```

重置密码撤销已有会话；启用 2FA 的账户仍需第二因素或恢复码。

| 现象 | 检查 |
|---|---|
| 控制器连接失败 | 核心进程、默认或管理员覆盖 URL、实际实例是否一致。 |
| 控制器返回 401 | token 来源和权限，loopback 请求是否被过宽 NAT 规则改写。 |
| 个人网络列表为空 | 网络是否尚未分配，或已经属于组织。 |
| 可查看但不能改路由/授权 | 组织角色、networkConfigRole、网络数和成员配额。 |
| 登录后未认证 | HTTP 是否误设 Secure Cookie，域名与 public_url 是否一致。 |
| 邮件或 OIDC 链接错误 | public_url、提供商回调、SMTP 和服务环境变量。 |
| 状态历史未立即变化 | 日志是否启用，采样周期及连续两次确认机制。 |
| SQLite/备份/Planet 写入失败 | 数据目录和 Home 的实际服务账号权限。 |
| 加密设置解密失败 | master.key 是否丢失或被另一实例文件替换。 |

## 验证范围

Go 测试覆盖业务权限及主要状态变化，前端构建校验类型与资源。发布流程包含 Linux amd64/arm64 交叉构建及 amd64 Alpine 运行检查；未做 arm64 实机验证时，不将交叉编译等同于运行验证。控制器 API 联调、多节点 P2P、NAT 和长期在线运行是不同验证层次，实际结果以每次 Release 和 CI 记录为准。
