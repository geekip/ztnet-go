# 原生部署

## 前提与数据目录

- 已有可用的 ZeroTier 控制器，例如本机 `http://127.0.0.1:9993`。
- 有权读取该实例的 `authtoken.secret`。
- 为管理后台提供可写的本地数据目录。
- CPU 架构与下载包匹配。Linux `x86_64` 使用 amd64，`aarch64` 使用 arm64。

项目不创建新的 ZeroTier 身份、不替换现有 Planet、不安装或重启 ZeroTier 核心。它通过 API 管理指定实例。根节点、控制器和实际组网状态仍由原 ZeroTier 服务负责。

## 配置

```json
{
  "http": {
    "listen": "127.0.0.1:3000",
    "secure_cookie": false
  },
  "database": {
    "path": "/var/lib/ztnet-go/ztnet.db"
  },
  "zerotier": {
    "url": "http://127.0.0.1:9993",
    "token_file": "/data/app/zerotier/server/authtoken.secret",
    "timeout_seconds": 10
  }
}
```

| 配置 | 作用 |
|---|---|
| `http.listen` | WebUI 和 API 共用的监听地址。默认只监听本机。 |
| `http.secure_cookie` | HTTPS 入口设为 `true`。纯 HTTP 测试设为 `false`，否则浏览器不会发送 Secure Cookie。 |
| `database.path` | SQLite 文件；相对路径按配置文件目录解析。所在目录需要服务账号可写。 |
| `zerotier.url` | 现有控制器管理 API，包括协议和端口。 |
| `zerotier.token_file` | 管理 token 文件路径；填写路径而非 token 内容。服务账号需可读。 |
| `zerotier.timeout_seconds` | 控制器 HTTP 请求超时。 |

管理后台读取 SQLite，同时需要访问控制器；数据库可用并不表示控制器 API 已连接成功。

## Alpine / OpenRC

以下命令从解压后的发布包目录执行。首次创建专用账号：

```sh
addgroup -S ztnet
adduser -S -D -H -h /var/lib/ztnet-go -s /sbin/nologin -G ztnet ztnet
install -m 755 ztnet-go /usr/local/bin/ztnet-go
mkdir -p /etc/ztnet-go /var/lib/ztnet-go
chown ztnet:ztnet /var/lib/ztnet-go
chmod 750 /etc/ztnet-go /var/lib/ztnet-go
chgrp ztnet /etc/ztnet-go
cp config.example.json /etc/ztnet-go/config.json
chown root:ztnet /etc/ztnet-go/config.json
chmod 640 /etc/ztnet-go/config.json
```

编辑 `/etc/ztnet-go/config.json`：数据库使用 `/var/lib/ztnet-go/ztnet.db`，控制器 token 改为实际路径。

### 仅授予 token 读取权限

如果现有 ZeroTier 服务由 root 运行、数据目录为 `/data/app/zerotier/server`，可以建立专用组，仅授予目录遍历和 token 读取：

```sh
addgroup -S ztapi
addgroup ztnet ztapi
chgrp ztapi /data/app/zerotier/server
chmod g+x /data/app/zerotier/server
chgrp ztapi /data/app/zerotier/server/authtoken.secret
chmod 640 /data/app/zerotier/server/authtoken.secret
```

同时确认 `/data`、`/data/app`、`/data/app/zerotier` 允许服务账号遍历。保留 `identity.secret` 等私钥的原有严格权限；不要递归修改整个 ZeroTier 数据目录的读取权限。若 ZeroTier 重建 token 文件，重新检查这个文件的组和权限。

### 创建管理员与启动

以服务账号创建管理员，程序会在终端隐藏输入密码：

```sh
su -s /bin/sh ztnet -c '/usr/local/bin/ztnet-go admin create --config /etc/ztnet-go/config.json --username admin'
```

自动化时可从受保护的输入源传入密码，附加 `--password-stdin`。不要把真实密码写入版本库或公开的构建日志。

安装服务文件：

```sh
install -m 755 ztnet-go.openrc /etc/init.d/ztnet-go
rc-update add ztnet-go default
rc-service ztnet-go start
rc-service ztnet-go status
```

从源码目录安装时，服务文件是 `deploy/openrc/ztnet-go`。日志位于 `/var/log/ztnet-go.log` 与 `/var/log/ztnet-go.err.log`。后台守护进程由 OpenRC 的 `supervise-daemon` 管理，配置固定在 `/etc/ztnet-go/config.json`。

## 浏览器访问

### SSH 转发

保持 `listen=127.0.0.1:3000`，在桌面执行：

```sh
ssh -L 3000:127.0.0.1:3000 root@服务器地址
```

浏览器访问 `http://127.0.0.1:3000`，对应 `secure_cookie=false`。

### HTTPS 反向代理

已有 Nginx 等反代时，将 HTTPS 站点代理到 `127.0.0.1:3000`，保持网页与 `/api` 同源。配置 `secure_cookie=true`，并传递原始 Host。

Nginx 的相关 location 示例（TLS 证书按你的现有配置设置）：

```nginx
location / {
    proxy_pass http://127.0.0.1:3000;
    proxy_set_header Host $http_host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
}
```

控制器 API 可继续只通过本机访问；浏览器通过管理后台会话调用 Go API，不需要接触 ZeroTier token。

## 修改和重置密码

已登录管理员可以在界面修改密码。忘记密码时，在本机以数据库所属账号执行：

```sh
su -s /bin/sh ztnet -c '/usr/local/bin/ztnet-go admin reset-password --config /etc/ztnet-go/config.json --username admin'
```

修改或重置密码会撤销现有登录会话，需要重新登录。

## 升级与备份

升级使用新二进制，保留配置和数据目录；数据库迁移由程序管理。测试版升级前应备份数据。

对于单实例，可以先停止 WebUI，备份 SQLite 数据目录与配置，然后替换程序并启动。在线备份必须使用 SQLite 一致性备份机制；不要在服务运行中仅复制 `ztnet.db` 而遗漏仍在 WAL 中的事务。

完整备份还要覆盖 ZeroTier Home，尤其 `identity.secret`、`controller.d` 及自建 Planet 的文件和签名材料。仅恢复 SQLite 无法恢复 ZeroTier 控制器身份，单独恢复控制器也无法找回 WebUI 账号和备注。参考 [ZeroTier 控制器备份说明](https://docs.zerotier.com/controller/)。

## 排查

| 现象 | 检查 |
|---|---|
| API 提示控制器连接失败 | 目标 `zerotier-one` 是否运行、URL 和端口是否对应实际实例。 |
| 控制器返回 401 | token 是否来自该实例、服务账号能否读文件、请求来源是否被本机 NAT 改写。 |
| 浏览器登录后仍未认证 | HTTP 测试是否误设 `secure_cookie=true`，反代是否保留 Host，是否使用同一浏览器地址。 |
| SQLite 无法写入 | 数据库目录及 WAL/SHM 所在目录是否允许服务账号写入。 |
| 创建了管理员但登录失败 | CLI 和服务是否使用同一个配置文件与数据库路径。 |
| 端口未开放到公网 | 默认绑定本机，可使用 SSH 转发或已有 HTTPS 反代。 |

## 版本验证范围

发布工作流在 Alpine 3.24 的 amd64 环境中验证二进制能直接运行、创建管理员、访问 HTTP 并读取 SQLite。arm64 产物当前只进行交叉编译，不宣称已经过 arm64 实机验证。

首版本地另以隔离的真实 ZeroTier One **1.16.2** 进程完成了 API 联调：管理后台登录、网络增删改查、地址池与路由配置、成员授权与撤销、名称备注、审计和注销均通过。该记录验证控制器 API 互操作，不包含用户服务器上的部署、多节点加入、P2P 打洞或业务流量转发；这些场景仍需在实际网络验证。
