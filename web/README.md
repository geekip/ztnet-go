# Web UI

原创 React + TypeScript 管理界面，以 ZTNET 的核心管理功能为参考；不是上游 Next.js 界面的完整迁移，也没有直接复制上游页面代码。

```sh
npm ci
npm run dev
npm run build
```

开发服务通过 Vite 将 `/api` 转发到本机 `127.0.0.1:3000`。生产构建输出 `web/dist`，由仓库构建脚本嵌入 Go 程序。运行环境不依赖 Node.js，不加载外部字体或 CDN 脚本。

浏览器只访问同源 Go 管理 API。会话保存在 HttpOnly Cookie，CSRF token 仅保存在页面内存；不接触 ZeroTier 管理密钥。前端表单校验提供输入反馈，最终授权和数据校验由 Go 服务执行。
