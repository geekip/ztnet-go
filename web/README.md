# ZTNET Go 前端

此目录复用 [sinamics/ztnet](https://github.com/sinamics/ztnet) 的原始页面、布局、组件、图标、Tailwind/DaisyUI 样式和翻译，并将其 Next.js 运行层迁移为 Vite 静态 SPA。上游基线为提交 `ecca2cabed92aa6ef964561c03df7808ab4ec82a`；许可证保存在 `UPSTREAM-LICENSE`。此版本取代此前的原创简化界面。

原有网络与成员管理、ZeroTier Central、组织及权限、组织聊天、用户管理、邀请、邮件模板、通知、审计、备份恢复、控制器和 Planet 配置、账号与 MFA 页面均保留。页面继续使用原来的 `api.xxx.useQuery/useMutation/useUtils` 调用，数据和授权由 Go 后端实现；前端没有用于生产的演示数据，也不会直连 ZeroTier 控制器。

## 开发和构建

本地开发时将 Go 配置的 `http.public_url` 设为实际的 Vite 浏览器地址，例如 `http://localhost:5173`，也可以在开发配置中省略该项并保留原始 Host。纯 HTTP 开发使用 `secure_cookie=false`。

构建需要 Node.js 24 或更新版本，依赖由 `package-lock.json` 固定：

```sh
cd web
npm ci
npm run dev
npm run build
npm test
```

Vite 开发服务将 `/api` 代理到 `http://127.0.0.1:3000`，保留请求 Host 以配合同源检查。生产构建输出 `web/dist`，由仓库构建脚本嵌入 Go 二进制。部署时不需要 Node.js、Next.js 或浏览器访问的外部字体/CDN。Go 静态文件服务必须将非 API 的页面路由回退到 `index.html`，以支持刷新详情页及带语言前缀的路由。

## 集中适配层

| 文件 | 职责 |
| --- | --- |
| `src/compat/application.tsx` | 加载原页面及 `getLayout`、登录状态初始化、公开页面和会话跳转、错误重试 |
| `src/compat/router.tsx`、`link.tsx`、`head.tsx` | 替代 Next router、Link 和 Head，保留原动态路由及语言前缀 |
| `src/compat/theme.tsx`、`intl.ts` | 保留原主题菜单、主题持久化、系统主题及翻译；无需注入内联脚本 |
| `src/lib/authClient.ts`、`http.ts` | 兼容原认证调用、HttpOnly Cookie 会话、内存中的 CSRF token、统一同源请求 |
| `src/utils/api.ts` | tRPC v11 批处理及 SuperJSON 协议，与 Go `/api/trpc` 对接 |
| `src/compat/dto.ts`、`inputs.ts`、`outputs.ts`、`procedures.ts` | 浏览器 DTO、枚举和每个过程的输入/输出类型，不导入 Prisma 或 TypeScript 服务器实现 |
| `src/compat/events.ts` | 同源 SSE 连接，供网络成员更新和原组织聊天使用 |

`src/compat/procedure-manifest.json` 记录页面实际使用的 procedure 名称与查询/突变类型，方便检查 Go 后端契约。所有页面路由由 `src/pages` 自动发现，未按后端完成情况隐藏菜单。

初始数据通过 `GET /api/bootstrap` 提供，包含安全用户信息、会话、CSRF token、用户所属组织 ID 和公开认证设置。普通数据请求走 `/api/trpc`；认证、TOTP、设备吊销和 Planet 下载保留同源 REST 入口。突变请求自动携带 `X-CSRF-Token`。认证过期返回登录，普通权限不足仍展示接口错误。

实时事件来自 `GET /api/events`，使用 `network-members`、`organization-message`、`organization-changed`、`notification` 事件。服务端按当前用户权限过滤事件，前端再按当前网络和组织筛选；成员列表保留上游的断线轮询机制。

## 验证范围

`npm run build` 执行 TypeScript 检查和生产打包。`npm test` 使用实际上游组件和真实 tRPC 客户端，以模拟 HTTP/SSE 服务器验证以下交互：

- 使用原登录表单以用户名登录、创建网络、进入网络详情、授权成员及接收 SSE 更新。
- 管理菜单、组织创建表单和深色主题。
- 组织聊天提交和 SSE 新消息。
- 中文路由及动态参数/查询参数保留。
- 初始接口失败后的重试恢复。
- 会话过期后回到登录。

测试没有替换原流程规则编辑器；Vitest 单独将 UIW 包解析到 ESM，以避免测试环境同时加载 CodeMirror 的 CJS 与 ESM 类。DOM 交互测试不代替真实浏览器的布局、跨浏览器行为或全部业务端到端验收；Go API 的集成测试由仓库后端测试负责。
