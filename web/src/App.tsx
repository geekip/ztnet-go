import { useCallback, useEffect, useRef, useState } from "react";
import type { ButtonHTMLAttributes, FormEvent, ReactNode } from "react";
import { errorMessage, request, setCSRFToken } from "./api";
import type {
  AuditEvent,
  ControllerStatus,
  Member,
  Network,
  NetworkPatch,
  Session,
} from "./types";

type Page = "overview" | "networks" | "audit" | "settings";
type IconName =
  | "grid"
  | "network"
  | "activity"
  | "settings"
  | "plus"
  | "arrow"
  | "refresh"
  | "close"
  | "search"
  | "edit"
  | "trash"
  | "logout"
  | "lock"
  | "check"
  | "server"
  | "menu"
  | "copy"
  | "chevron";

const iconPaths: Record<IconName, ReactNode> = {
  grid: (
    <>
      <rect x="3" y="3" width="7" height="7" rx="1.5" />
      <rect x="14" y="3" width="7" height="7" rx="1.5" />
      <rect x="3" y="14" width="7" height="7" rx="1.5" />
      <rect x="14" y="14" width="7" height="7" rx="1.5" />
    </>
  ),
  network: (
    <>
      <rect x="8" y="2" width="8" height="6" rx="1.5" />
      <rect x="2" y="16" width="7" height="6" rx="1.5" />
      <rect x="15" y="16" width="7" height="6" rx="1.5" />
      <path d="M12 8v4M5.5 16v-4h13v4" />
    </>
  ),
  activity: (
    <>
      <path d="M3 3v18h18M6 13l4-4 4 7 6-10" />
    </>
  ),
  settings: (
    <>
      <path d="m9.5 3-.7 2.1-2 .8-2-.9-2.4 4.1L4 10.5v2.3l-1.6 1.4L4.8 18l2-.7 2 .9.7 2.1h5l.7-2.1 2-.9 2 .7 2.4-3.8-1.6-1.4v-2.3l1.6-1.4L19.2 5l-2 .9-2-.8L14.5 3z" />
      <circle cx="12" cy="11.6" r="3" />
    </>
  ),
  plus: <path d="M12 5v14M5 12h14" />,
  arrow: <path d="m12 5-7 7 7 7M5 12h15" />,
  refresh: (
    <>
      <path d="M20 7v5h-5M4 17v-5h5" />
      <path d="M6.1 6.1a8 8 0 0 1 13.1 3.4M4.8 14.5a8 8 0 0 0 13.1 3.4" />
    </>
  ),
  close: <path d="m6 6 12 12M18 6 6 18" />,
  search: (
    <>
      <circle cx="10.5" cy="10.5" r="6.5" />
      <path d="m16 16 5 5" />
    </>
  ),
  edit: (
    <>
      <path d="m16 3 5 5-12 12-6 1 1-6zM13 6l5 5" />
    </>
  ),
  trash: (
    <>
      <path d="M3 6h18M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7M14 10v7" />
    </>
  ),
  logout: (
    <>
      <path d="M9 4H4v16h5M9 12h12m-5-5 5 5-5 5" />
    </>
  ),
  lock: (
    <>
      <rect x="5" y="10" width="14" height="11" rx="2" />
      <path d="M8 10V7a4 4 0 0 1 8 0v3M12 14v3" />
    </>
  ),
  check: <path d="m5 12 4 4L19 6" />,
  server: (
    <>
      <rect x="3" y="3" width="18" height="7" rx="2" />
      <rect x="3" y="14" width="18" height="7" rx="2" />
      <path d="M7 6.5h.01M7 17.5h.01M15 6.5h3M15 17.5h3" />
    </>
  ),
  menu: <path d="M4 6h16M4 12h16M4 18h16" />,
  copy: (
    <>
      <rect x="8" y="8" width="12" height="13" rx="2" />
      <path d="M16 8V3H3v13h5" />
    </>
  ),
  chevron: <path d="m9 5 7 7-7 7" />,
};

function Icon({
  name,
  className = "",
}: {
  name: IconName;
  className?: string;
}) {
  return (
    <svg
      className={`icon ${className}`}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.7"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      {iconPaths[name]}
    </svg>
  );
}

function Button({
  children,
  variant = "secondary",
  className = "",
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: "primary" | "secondary" | "ghost" | "danger";
}) {
  return (
    <button className={`button button-${variant} ${className}`} {...props}>
      {children}
    </button>
  );
}

function Notice({
  children,
  kind = "error",
  onRetry,
}: {
  children: ReactNode;
  kind?: "error" | "success" | "info";
  onRetry?: () => void;
}) {
  return (
    <div
      className={`notice notice-${kind}`}
      role={kind === "error" ? "alert" : "status"}
    >
      <span>{children}</span>
      {onRetry && (
        <button type="button" onClick={onRetry}>
          重试
        </button>
      )}
    </div>
  );
}

function Spinner({ label = "正在加载…" }: { label?: string }) {
  return (
    <div className="loading" role="status">
      <span className="spinner" />
      <span>{label}</span>
    </div>
  );
}

function Empty({
  icon = "network",
  title,
  description,
  action,
}: {
  icon?: IconName;
  title: string;
  description: string;
  action?: ReactNode;
}) {
  return (
    <div className="empty">
      <div className="empty-symbol">
        <Icon name={icon} />
      </div>
      <h3>{title}</h3>
      <p>{description}</p>
      {action}
    </div>
  );
}

function Badge({
  children,
  tone = "neutral",
}: {
  children: ReactNode;
  tone?: "green" | "amber" | "neutral";
}) {
  return <span className={`badge badge-${tone}`}>{children}</span>;
}

function PageHeading({
  eyebrow,
  title,
  description,
  children,
}: {
  eyebrow?: string;
  title: ReactNode;
  description?: string;
  children?: ReactNode;
}) {
  return (
    <div className="page-heading">
      <div>
        {eyebrow && <div className="eyebrow">{eyebrow}</div>}
        <h1>{title}</h1>
        {description && <p>{description}</p>}
      </div>
      <div className="heading-actions">{children}</div>
    </div>
  );
}

function Modal({
  title,
  children,
  onClose,
  busy = false,
}: {
  title: string;
  children: ReactNode;
  onClose: () => void;
  busy?: boolean;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    const priorOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    const focusable = () => [
      ...(ref.current?.querySelectorAll<HTMLElement>(
        "button:not([disabled]), input:not([disabled]), textarea:not([disabled]), select:not([disabled]), a[href]",
      ) ?? []),
    ];
    const firstField = ref.current?.querySelector<HTMLElement>(
      "input,textarea,select",
    );
    (firstField ?? focusable()[0])?.focus();
    function handleKey(event: KeyboardEvent) {
      if (
        event.key === "Escape" &&
        !busy &&
        !ref.current?.querySelector('form[aria-busy="true"]')
      )
        onClose();
      if (event.key !== "Tab") return;
      const items = focusable();
      const first = items[0];
      const last = items.at(-1);
      if (!first || !last) return;
      if (event.shiftKey && document.activeElement === first) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first.focus();
      }
    }
    document.addEventListener("keydown", handleKey);
    return () => {
      document.body.style.overflow = priorOverflow;
      document.removeEventListener("keydown", handleKey);
      previous?.focus();
    };
  }, [onClose, busy]);
  return (
    <div
      className="modal-backdrop"
      onMouseDown={(event) => {
        if (
          event.target === event.currentTarget &&
          !busy &&
          !ref.current?.querySelector('form[aria-busy="true"]')
        )
          onClose();
      }}
    >
      <div
        className="modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby="modal-title"
        ref={ref}
      >
        <div className="modal-heading">
          <h2 id="modal-title">{title}</h2>
          <button
            className="icon-button"
            type="button"
            aria-label="关闭弹窗"
            disabled={busy}
            onClick={() => {
              if (!ref.current?.querySelector('form[aria-busy="true"]'))
                onClose();
            }}
          >
            <Icon name="close" />
          </button>
        </div>
        {children}
      </div>
    </div>
  );
}

function useLoad<T>(load: () => Promise<T>, dependencies: unknown[] = []) {
  const loader = useRef(load);
  loader.current = load;
  const [data, setData] = useState<T>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const sequence = useRef(0);
  const dependencyKey = JSON.stringify(dependencies);
  const refresh = useCallback(async () => {
    const current = ++sequence.current;
    setLoading(true);
    setError("");
    try {
      const value = await loader.current();
      if (sequence.current === current) setData(value);
    } catch (reason) {
      if (sequence.current === current) setError(errorMessage(reason));
    } finally {
      if (sequence.current === current) setLoading(false);
    }
  }, [dependencyKey]);
  useEffect(() => {
    void refresh();
    return () => {
      sequence.current++;
    };
  }, [refresh]);
  return { data, loading, error, refresh };
}

function dateText(value?: string | number) {
  if (!value) return "尚无记录";
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) return "尚无记录";
  return new Intl.DateTimeFormat("zh-CN", {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  }).format(date);
}

function validIP(value: string) {
  if (value.includes(":")) {
    if (!/^[0-9a-fA-F:]+$/.test(value)) return false;
    try {
      new URL(`http://[${value}]/`);
      return true;
    } catch {
      return false;
    }
  }
  const parts = value.split(".");
  return (
    parts.length === 4 &&
    parts.every(
      (part) => /^(0|[1-9]\d{0,2})$/.test(part) && Number(part) <= 255,
    )
  );
}

function validCIDR(value: string) {
  const parts = value.split("/");
  return (
    parts.length === 2 &&
    validIP(parts[0]) &&
    /^\d{1,3}$/.test(parts[1]) &&
    Number(parts[1]) <= (parts[0].includes(":") ? 128 : 32)
  );
}

function parsePools(value: string): NonNullable<Network["ipAssignmentPools"]> {
  return value
    .split("\n")
    .map((line) => line.trim())
    .filter(Boolean)
    .map((line, i) => {
      const pair = line.split(/\s*(?:-|,)\s*|\s+/);
      if (pair.length !== 2 || !pair.every(validIP))
        throw new Error(
          `地址池第 ${i + 1} 行格式不正确，请填写“起始 IP - 结束 IP”。`,
        );
      if (pair.some((part) => part.includes(":")))
        throw new Error("本版本的自动分配地址池请使用 IPv4 地址。");
      const number = (ip: string) =>
        ip.split(".").reduce((sum, part) => sum * 256 + Number(part), 0);
      if (number(pair[0]) > number(pair[1]))
        throw new Error(`地址池第 ${i + 1} 行起始 IP 不能大于结束 IP。`);
      return { ipRangeStart: pair[0], ipRangeEnd: pair[1] };
    });
}

function parseRoutes(value: string): NonNullable<Network["routes"]> {
  return value
    .split("\n")
    .map((line) => line.trim())
    .filter(Boolean)
    .map((line, i) => {
      const parts = line.split(/\s+/);
      if (parts.length > 2 || !validCIDR(parts[0]))
        throw new Error(
          `路由第 ${i + 1} 行格式不正确，请填写 CIDR，后面可加网关 IP。`,
        );
      const via = !parts[1] || parts[1] === "-" ? null : parts[1];
      if (via !== null && !validIP(via))
        throw new Error(`路由第 ${i + 1} 行网关 IP 不正确。`);
      return { target: parts[0], via };
    });
}

function CopyID({ value }: { value: string }) {
  const [copied, setCopied] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(
    () => () => {
      clearTimeout(timer.current);
    },
    [],
  );
  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      clearTimeout(timer.current);
      timer.current = setTimeout(() => setCopied(false), 1800);
    } catch {
      /* The selectable ID remains available on non-secure origins. */
    }
  }
  return (
    <span className="copy-id">
      <code>{value}</code>
      {typeof navigator.clipboard !== "undefined" && (
        <button
          className="icon-button small"
          type="button"
          aria-label={copied ? "已复制" : "复制 ID"}
          title={copied ? "已复制" : "复制 ID"}
          onClick={() => void copy()}
        >
          <Icon name={copied ? "check" : "copy"} />
        </button>
      )}
    </span>
  );
}

function Login({
  onLogin,
  notice = "",
  initialError = "",
}: {
  onLogin: (session: Session) => void;
  notice?: string;
  initialError?: string;
}) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState(initialError);
  const [busy, setBusy] = useState(false);
  async function submit(event: FormEvent) {
    event.preventDefault();
    setError("");
    setBusy(true);
    try {
      onLogin(
        await request<Session>("/auth/login", "POST", {
          username: username.trim(),
          password,
        }),
      );
    } catch (reason) {
      setError(errorMessage(reason));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="login-page">
      <div className="login-story">
        <a href="#" className="brand brand-large">
          <span className="brand-mark">
            <Icon name="network" />
          </span>
          <span>
            ZTNET <b>Go</b>
          </span>
        </a>
        <div className="login-story-body">
          <div className="eyebrow">YOUR NETWORK, CONNECTED</div>
          <h1>
            让每个节点
            <br />
            有序连接。
          </h1>
          <p>
            从网络配置到成员授权，
            <br />
            在一个清晰的工作台中管理你的 ZeroTier 网络。
          </p>
          <div className="connection-art" aria-hidden="true">
            <span className="art-node art-node-a">
              <Icon name="server" />
            </span>
            <span className="art-line art-line-a" />
            <span className="art-hub">
              <Icon name="network" />
            </span>
            <span className="art-line art-line-b" />
            <span className="art-node art-node-b">
              <Icon name="server" />
            </span>
            <span className="art-dot" />
          </div>
        </div>
        <div className="login-footnote">
          <span className="status-dot" />
          自托管 · 轻量部署 · 原生运行
        </div>
      </div>
      <main className="login-main">
        <div className="login-card">
          <span className="login-icon">
            <Icon name="lock" />
          </span>
          <h2>登录管理工作台</h2>
          <p className="muted">使用你的管理员账号继续</p>
          {notice && <Notice kind="info">{notice}</Notice>}
          {error && <Notice>{error}</Notice>}
          <form onSubmit={submit}>
            <label className="field">
              <span>用户名</span>
              <input
                autoComplete="username"
                value={username}
                onChange={(event) => setUsername(event.target.value)}
                required
                maxLength={64}
                autoFocus
                placeholder="输入管理员用户名"
                disabled={busy}
              />
            </label>
            <label className="field">
              <span>密码</span>
              <input
                type="password"
                autoComplete="current-password"
                value={password}
                onChange={(event) => setPassword(event.target.value)}
                required
                maxLength={128}
                placeholder="输入密码"
                disabled={busy}
              />
            </label>
            <Button
              variant="primary"
              className="full-width login-submit"
              disabled={busy}
              type="submit"
            >
              {busy ? "正在登录…" : "登录"}
              <Icon name="chevron" />
            </Button>
          </form>
          <details className="first-use">
            <summary>首次使用？</summary>
            <p>
              请先在服务器上使用 <code>ztnet-go admin create</code>{" "}
              创建管理员。安装包中的说明提供了完整命令。
            </p>
          </details>
        </div>
        <p className="login-copyright">ZTNET Go · 自建 ZeroTier 管理平台</p>
      </main>
    </div>
  );
}

function NetworkForm({
  network,
  onSave,
  onCancel,
}: {
  network?: Network;
  onSave: (network: Network) => void;
  onCancel?: () => void;
}) {
  const [name, setName] = useState(network?.name ?? "");
  const [isPrivate, setPrivate] = useState(network?.private !== false);
  const [mtu, setMTU] = useState(network?.mtu?.toString() ?? "2800");
  const [autoAssign, setAutoAssign] = useState(
    network?.v4AssignMode?.zt ?? false,
  );
  const [pools, setPools] = useState(
    (network?.ipAssignmentPools ?? [])
      .map((pool) => `${pool.ipRangeStart} - ${pool.ipRangeEnd}`)
      .join("\n"),
  );
  const [routes, setRoutes] = useState(
    (network?.routes ?? [])
      .map((route) => `${route.target}${route.via ? ` ${route.via}` : ""}`)
      .join("\n"),
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function submit(event: FormEvent) {
    event.preventDefault();
    setError("");
    let patch: NetworkPatch;
    try {
      const ipAssignmentPools = parsePools(pools);
      if (autoAssign && ipAssignmentPools.length === 0)
        throw new Error("开启自动分配时，请至少配置一个地址池。");
      patch = {
        name: name.trim(),
        private: isPrivate,
        routes: parseRoutes(routes),
        ipAssignmentPools,
        v4AssignMode: { zt: autoAssign },
      };
      if (!patch.name) throw new Error("请输入网络名称。");
      if (network) {
        const value = Number(mtu);
        if (!Number.isInteger(value) || value < 576 || value > 10000)
          throw new Error("MTU 请填写 576–10000 之间的整数。");
        patch.mtu = value;
      }
    } catch (reason) {
      setError(errorMessage(reason));
      return;
    }
    setBusy(true);
    try {
      const result = await request<{ network: Network }>(
        network ? `/networks/${network.id}` : "/networks",
        network ? "PATCH" : "POST",
        patch,
      );
      onSave(result.network);
    } catch (reason) {
      setError(errorMessage(reason));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form className="form-content" onSubmit={submit} aria-busy={busy}>
      {error && <Notice>{error}</Notice>}
      <div className="form-grid">
        <label className="field">
          <span>
            网络名称 <em>*</em>
          </span>
          <input
            value={name}
            onChange={(event) => setName(event.target.value)}
            required
            maxLength={128}
            placeholder="例如：办公网络"
            disabled={busy}
          />
        </label>
        {network && (
          <label className="field">
            <span>MTU</span>
            <input
              type="number"
              value={mtu}
              onChange={(event) => setMTU(event.target.value)}
              min={576}
              max={10000}
              required
              disabled={busy}
            />
          </label>
        )}
      </div>
      <label className="check-field">
        <input
          type="checkbox"
          checked={isPrivate}
          onChange={(event) => setPrivate(event.target.checked)}
          disabled={busy}
        />
        <span>
          <strong>私有网络</strong>
          <small>加入网络的节点需要管理员授权后才能通信。</small>
        </span>
      </label>
      {!isPrivate && (
        <Notice kind="info">
          公开网络允许节点无需管理员授权加入，请确认这符合你的使用方式。
        </Notice>
      )}
      <div className="form-divider" />
      <h3 className="form-section-title">地址与路由</h3>
      <label className="check-field">
        <input
          type="checkbox"
          checked={autoAssign}
          onChange={(event) => setAutoAssign(event.target.checked)}
          disabled={busy}
        />
        <span>
          <strong>自动分配 IPv4 地址</strong>
          <small>从下方地址池为成员分配虚拟地址。</small>
        </span>
      </label>
      <label className="field">
        <span>IPv4 地址池</span>
        <textarea
          className="mono"
          value={pools}
          onChange={(event) => setPools(event.target.value)}
          rows={3}
          placeholder={"10.147.17.10 - 10.147.17.250"}
          disabled={busy}
        />
        <small>
          每行一个范围，格式为“起始 IP - 结束 IP”。留空表示没有地址池。
        </small>
      </label>
      <label className="field">
        <span>托管路由</span>
        <textarea
          className="mono"
          value={routes}
          onChange={(event) => setRoutes(event.target.value)}
          rows={3}
          placeholder={"10.147.17.0/24\n192.168.10.0/24 10.147.17.2"}
          disabled={busy}
        />
        <small>
          每行填写 CIDR，可在后面加网关
          IP。虚拟网段本身通常需要一条不带网关的直连路由。
        </small>
      </label>
      <div className="form-actions">
        {onCancel && (
          <Button type="button" onClick={onCancel} disabled={busy}>
            取消
          </Button>
        )}
        <Button type="submit" variant="primary" disabled={busy}>
          {busy ? "正在保存…" : network ? "保存配置" : "创建网络"}
        </Button>
      </div>
    </form>
  );
}

function Overview({
  onCreate,
  navigate,
}: {
  onCreate: () => void;
  navigate: (page: Page, id?: string) => void;
}) {
  const controller = useLoad(() =>
    request<ControllerStatus>("/controller/status"),
  );
  const networks = useLoad(() => request<{ networks: Network[] }>("/networks"));
  const items = networks.data?.networks ?? [];
  const online = controller.data?.controller.online;
  function refresh() {
    void controller.refresh();
    void networks.refresh();
  }
  return (
    <>
      <PageHeading
        eyebrow="WORKSPACE OVERVIEW"
        title="网络概览"
        description="查看控制器状态，开始管理你的网络。"
      >
        <Button
          onClick={refresh}
          disabled={controller.loading || networks.loading}
        >
          <Icon name="refresh" />
          刷新
        </Button>
        <Button variant="primary" onClick={onCreate}>
          <Icon name="plus" />
          创建网络
        </Button>
      </PageHeading>
      {controller.error && (
        <Notice onRetry={() => void controller.refresh()}>
          控制器连接失败：{controller.error}
        </Notice>
      )}
      {networks.error && (
        <Notice onRetry={() => void networks.refresh()}>
          {networks.error}
        </Notice>
      )}
      <div className="stats-grid">
        <div className="stat-card">
          <span className="stat-icon">
            <Icon name="server" />
          </span>
          <div>
            <span className="stat-label">控制器连接</span>
            <strong className="stat-text">
              {controller.loading && !controller.data
                ? "连接中"
                : controller.data
                  ? "已连接"
                  : "连接异常"}
            </strong>
            <small>
              {controller.data
                ? online === false
                  ? "API 可访问 · ZeroTier 节点离线"
                  : online === true
                    ? "ZeroTier 节点在线"
                    : "管理 API 可访问"
                : "等待连接控制器"}
            </small>
          </div>
        </div>
        <div className="stat-card">
          <span className="stat-icon blue">
            <Icon name="network" />
          </span>
          <div>
            <span className="stat-label">管理网络</span>
            <strong>{networks.data ? items.length : "—"}</strong>
            <small>当前控制器中的网络</small>
          </div>
        </div>
        <div className="stat-card">
          <span className="stat-icon purple">
            <Icon name="lock" />
          </span>
          <div>
            <span className="stat-label">私有网络</span>
            <strong>
              {networks.data
                ? items.filter((network) => network.private).length
                : "—"}
            </strong>
            <small>需要管理员批准成员加入</small>
          </div>
        </div>
      </div>
      <div className="overview-grid">
        <section className="panel">
          <div className="panel-heading">
            <div>
              <h2>你的网络</h2>
              <p>选择网络以管理节点、地址和路由</p>
            </div>
            <button
              className="text-button"
              onClick={() => navigate("networks")}
            >
              查看全部
              <Icon name="chevron" />
            </button>
          </div>
          {networks.loading && !networks.data ? (
            <Spinner />
          ) : items.length ? (
            <div className="network-mini-list">
              {items.slice(0, 5).map((network) => (
                <button
                  className="network-mini"
                  key={network.id}
                  onClick={() => navigate("networks", network.id)}
                >
                  <span className="network-symbol">
                    <Icon name="network" />
                  </span>
                  <span className="network-mini-main">
                    <strong>{network.name || "未命名网络"}</strong>
                    <code>{network.id}</code>
                  </span>
                  <Badge tone={network.private ? "green" : "amber"}>
                    {network.private ? "私有" : "公开"}
                  </Badge>
                  <Icon name="chevron" />
                </button>
              ))}
            </div>
          ) : (
            <Empty
              title="创建你的第一个网络"
              description="创建网络后，让客户端使用 Network ID 加入。"
              action={
                <Button variant="primary" onClick={onCreate}>
                  <Icon name="plus" />
                  创建网络
                </Button>
              }
            />
          )}
        </section>
        <section className="panel controller-panel">
          <div className="panel-heading">
            <div>
              <h2>控制器信息</h2>
              <p>你当前连接的 ZeroTier 实例</p>
            </div>
            <Icon name="server" />
          </div>
          <dl className="detail-list">
            <div>
              <dt>节点 ID</dt>
              <dd>
                {controller.data?.controller.address ? (
                  <CopyID value={controller.data.controller.address} />
                ) : (
                  "—"
                )}
              </dd>
            </div>
            <div>
              <dt>ZeroTier 版本</dt>
              <dd>{controller.data?.controller.version ?? "—"}</dd>
            </div>
            <div>
              <dt>节点状态</dt>
              <dd>
                {online === true ? (
                  <Badge tone="green">
                    <span className="status-dot" />
                    在线
                  </Badge>
                ) : online === false ? (
                  <Badge tone="amber">离线</Badge>
                ) : (
                  "—"
                )}
              </dd>
            </div>
          </dl>
          <div className="controller-note">
            <Icon name="lock" />
            <p>
              成员权限由控制器执行。管理界面通过服务器上的本地连接读取和修改配置。
            </p>
          </div>
        </section>
      </div>
      <section className="getting-started">
        <span className="step-number">01</span>
        <div>
          <h3>创建网络</h3>
          <p>设置虚拟网段与分配地址池</p>
        </div>
        <span className="step-separator" />
        <span className="step-number">02</span>
        <div>
          <h3>客户端加入</h3>
          <p>将 Network ID 填入客户端</p>
        </div>
        <span className="step-separator" />
        <span className="step-number">03</span>
        <div>
          <h3>授权连接</h3>
          <p>在成员列表中批准设备加入</p>
        </div>
      </section>
    </>
  );
}

function NetworkList({
  onCreate,
  navigate,
}: {
  onCreate: () => void;
  navigate: (page: Page, id?: string) => void;
}) {
  const { data, loading, error, refresh } = useLoad(() =>
    request<{ networks: Network[] }>("/networks"),
  );
  const [search, setSearch] = useState("");
  const [editing, setEditing] = useState<Network>();
  const [actionError, setActionError] = useState("");
  const [deleting, setDeleting] = useState<string>();
  const networks = data?.networks ?? [];
  const filtered = networks.filter((network) =>
    `${network.name ?? ""} ${network.id}`
      .toLowerCase()
      .includes(search.toLowerCase()),
  );
  async function remove(network: Network) {
    if (
      !window.confirm(
        `确定删除网络“${network.name || network.id}”？现有成员将失去该网络的访问权限。`,
      )
    )
      return;
    setDeleting(network.id);
    setActionError("");
    try {
      await request(`/networks/${network.id}`, "DELETE");
      await refresh();
    } catch (reason) {
      setActionError(errorMessage(reason));
    } finally {
      setDeleting(undefined);
    }
  }
  const closeEditor = useCallback(() => setEditing(undefined), []);
  return (
    <>
      <PageHeading
        eyebrow="NETWORKS"
        title="网络管理"
        description="管理网络、连接设备和虚拟地址。"
      >
        <Button onClick={() => void refresh()} disabled={loading}>
          <Icon name="refresh" />
          刷新
        </Button>
        <Button variant="primary" onClick={onCreate}>
          <Icon name="plus" />
          创建网络
        </Button>
      </PageHeading>
      {error && <Notice onRetry={() => void refresh()}>{error}</Notice>}
      {actionError && <Notice>{actionError}</Notice>}
      <section className="panel">
        <div className="table-toolbar">
          <div className="section-title">
            <h2>全部网络</h2>
            <span className="count">{networks.length}</span>
          </div>
          <label className="search-input">
            <Icon name="search" />
            <input
              aria-label="搜索网络"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder="搜索网络名称或 ID"
            />
          </label>
        </div>
        {loading && !data ? (
          <Spinner />
        ) : !networks.length ? (
          <Empty
            title="还没有网络"
            description="创建一个网络，然后邀请你的设备加入。"
            action={
              <Button variant="primary" onClick={onCreate}>
                <Icon name="plus" />
                创建网络
              </Button>
            }
          />
        ) : !filtered.length ? (
          <Empty
            icon="search"
            title="没有匹配的网络"
            description="试试其他名称或 Network ID。"
          />
        ) : (
          <div className="table-scroll">
            <table>
              <thead>
                <tr>
                  <th>网络</th>
                  <th>访问方式</th>
                  <th>地址池</th>
                  <th>路由</th>
                  <th className="align-right">操作</th>
                </tr>
              </thead>
              <tbody>
                {filtered.map((network) => (
                  <tr key={network.id}>
                    <td>
                      <button
                        className="row-link"
                        onClick={() => navigate("networks", network.id)}
                      >
                        <span className="network-symbol small">
                          <Icon name="network" />
                        </span>
                        <span>
                          <strong>{network.name || "未命名网络"}</strong>
                          <code>{network.id}</code>
                        </span>
                      </button>
                    </td>
                    <td>
                      <Badge tone={network.private ? "green" : "amber"}>
                        {network.private ? "私有网络" : "公开网络"}
                      </Badge>
                    </td>
                    <td>
                      <span className="cell-secondary">
                        {network.ipAssignmentPools?.length
                          ? network.ipAssignmentPools.map((pool) => (
                              <span
                                className="stacked mono"
                                key={`${pool.ipRangeStart}-${pool.ipRangeEnd}`}
                              >
                                {pool.ipRangeStart} – {pool.ipRangeEnd}
                              </span>
                            ))
                          : "尚未配置"}
                      </span>
                    </td>
                    <td>{network.routes?.length ?? 0} 条</td>
                    <td>
                      <div className="row-actions">
                        <Button
                          variant="ghost"
                          onClick={() => navigate("networks", network.id)}
                        >
                          管理
                          <Icon name="chevron" />
                        </Button>
                        <button
                          className="icon-button"
                          aria-label={`编辑网络 ${network.name || network.id}`}
                          onClick={() => setEditing(network)}
                          disabled={!!deleting}
                        >
                          <Icon name="edit" />
                        </button>
                        <button
                          className="icon-button danger"
                          aria-label={`删除网络 ${network.name || network.id}`}
                          onClick={() => void remove(network)}
                          disabled={!!deleting}
                        >
                          <Icon name="trash" />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <div className="table-footer">
          {search
            ? `${filtered.length} 个匹配网络`
            : `共 ${networks.length} 个网络`}
          <span>配置来自当前 ZeroTier 控制器</span>
        </div>
      </section>
      {editing && (
        <Modal title="编辑网络" onClose={closeEditor}>
          <NetworkForm
            network={editing}
            onCancel={closeEditor}
            onSave={() => {
              closeEditor();
              void refresh();
            }}
          />
        </Modal>
      )}
    </>
  );
}

function MemberForm({
  member,
  nwid,
  onSave,
  onCancel,
}: {
  member: Member;
  nwid: string;
  onSave: () => void;
  onCancel: () => void;
}) {
  const [name, setName] = useState(member.name ?? "");
  const [note, setNote] = useState(member.note ?? "");
  const [addresses, setAddresses] = useState(
    (member.ipAssignments ?? []).join("\n"),
  );
  const [authorized, setAuthorized] = useState(!!member.authorized);
  const [noAuto, setNoAuto] = useState(!!member.noAutoAssignIps);
  const [bridge, setBridge] = useState(!!member.activeBridge);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function submit(event: FormEvent) {
    event.preventDefault();
    setError("");
    const ips = addresses
      .split(/[\s,]+/)
      .map((ip) => ip.trim())
      .filter(Boolean);
    if (!ips.every(validIP)) {
      setError("请填写有效的 IPv4 或 IPv6 地址，每行一个，不需要填写掩码。");
      return;
    }
    setBusy(true);
    try {
      await request(`/networks/${nwid}/members/${member.id}`, "PATCH", {
        name: name.trim(),
        note: note.trim(),
        ipAssignments: [...new Set(ips)],
        authorized,
        noAutoAssignIps: noAuto,
        activeBridge: bridge,
      });
      onSave();
    } catch (reason) {
      setError(errorMessage(reason));
    } finally {
      setBusy(false);
    }
  }
  return (
    <form className="form-content" onSubmit={submit} aria-busy={busy}>
      <div className="member-form-id">
        <span className="muted">节点 ID</span>
        <CopyID value={member.id} />
      </div>
      {error && <Notice>{error}</Notice>}
      <label className="field">
        <span>设备名称</span>
        <input
          value={name}
          onChange={(event) => setName(event.target.value)}
          maxLength={128}
          placeholder="例如：办公室网关"
          disabled={busy}
        />
      </label>
      <label className="field">
        <span>备注</span>
        <textarea
          value={note}
          onChange={(event) => setNote(event.target.value)}
          rows={2}
          maxLength={2000}
          placeholder="记录设备用途或负责人"
          disabled={busy}
        />
      </label>
      <label className="field">
        <span>分配的虚拟 IP</span>
        <textarea
          className="mono"
          value={addresses}
          onChange={(event) => setAddresses(event.target.value)}
          rows={3}
          placeholder="每行一个 IPv4 或 IPv6 地址"
          disabled={busy}
        />
        <small>请使用所属网络的地址，避免与其他成员重复。</small>
      </label>
      <label className="check-field">
        <input
          type="checkbox"
          checked={authorized}
          onChange={(event) => setAuthorized(event.target.checked)}
          disabled={busy}
        />
        <span>
          <strong>授权此成员</strong>
          <small>允许节点加入该私有网络。</small>
        </span>
      </label>
      <label className="check-field">
        <input
          type="checkbox"
          checked={noAuto}
          onChange={(event) => setNoAuto(event.target.checked)}
          disabled={busy}
        />
        <span>
          <strong>禁用自动分配 IP</strong>
          <small>启用后，由管理员手动维护该节点的虚拟地址。</small>
        </span>
      </label>
      <label className="check-field">
        <input
          type="checkbox"
          checked={bridge}
          onChange={(event) => setBridge(event.target.checked)}
          disabled={busy}
        />
        <span>
          <strong>允许以太网桥接</strong>
          <small>仅在此设备需要为其他设备桥接二层流量时启用。</small>
        </span>
      </label>
      <div className="form-actions">
        <Button type="button" onClick={onCancel} disabled={busy}>
          取消
        </Button>
        <Button type="submit" variant="primary" disabled={busy}>
          {busy ? "正在保存…" : "保存成员"}
        </Button>
      </div>
    </form>
  );
}

function NetworkDetail({
  id,
  navigate,
}: {
  id: string;
  navigate: (page: Page, id?: string) => void;
}) {
  const network = useLoad(
    () => request<{ network: Network }>(`/networks/${id}`),
    [id],
  );
  const members = useLoad(
    () => request<{ members: Member[] }>(`/networks/${id}/members`),
    [id],
  );
  const [tab, setTab] = useState<"members" | "configuration">("members");
  const [editing, setEditing] = useState<Member>();
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState("all");
  const [busy, setBusy] = useState<string>();
  const [actionError, setActionError] = useState("");
  const [success, setSuccess] = useState("");
  const items = members.data?.members ?? [];
  const filtered = items.filter(
    (member) =>
      `${member.id} ${member.name ?? ""} ${(member.ipAssignments ?? []).join(" ")}`
        .toLowerCase()
        .includes(search.toLowerCase()) &&
      (filter === "all" ||
        (filter === "authorized" ? member.authorized : !member.authorized)),
  );
  const closeEditor = useCallback(() => setEditing(undefined), []);
  function refresh() {
    void network.refresh();
    void members.refresh();
  }
  async function authorize(member: Member) {
    setBusy(member.id);
    setActionError("");
    setSuccess("");
    try {
      await request(`/networks/${id}/members/${member.id}`, "PATCH", {
        authorized: !member.authorized,
      });
      await members.refresh();
    } catch (reason) {
      setActionError(errorMessage(reason));
    } finally {
      setBusy(undefined);
    }
  }
  async function remove(member: Member) {
    if (
      !window.confirm(
        `删除节点 ${member.name || member.id} 的控制器记录？客户端继续尝试加入时，未授权记录可能重新出现。`,
      )
    )
      return;
    setBusy(member.id);
    setActionError("");
    setSuccess("");
    try {
      await request(`/networks/${id}/members/${member.id}`, "DELETE");
      await members.refresh();
    } catch (reason) {
      setActionError(errorMessage(reason));
    } finally {
      setBusy(undefined);
    }
  }
  return (
    <>
      <button className="back-link" onClick={() => navigate("networks")}>
        <Icon name="arrow" />
        返回网络列表
      </button>
      <PageHeading title={network.data?.network.name || "网络详情"}>
        <Button onClick={refresh} disabled={network.loading || members.loading}>
          <Icon name="refresh" />
          刷新
        </Button>
      </PageHeading>
      <div className="network-subheading">
        <CopyID value={id} />
        {network.data && (
          <Badge tone={network.data.network.private ? "green" : "amber"}>
            {network.data.network.private ? "私有网络" : "公开网络"}
          </Badge>
        )}
        <span className="muted">在客户端中输入此 Network ID 加入</span>
      </div>
      {network.error && (
        <Notice onRetry={() => void network.refresh()}>{network.error}</Notice>
      )}
      {actionError && <Notice>{actionError}</Notice>}
      {success && <Notice kind="success">{success}</Notice>}
      <div className="tabs" role="tablist" aria-label="网络详情">
        <button
          role="tab"
          aria-selected={tab === "members"}
          className={tab === "members" ? "active" : ""}
          onClick={() => setTab("members")}
        >
          <Icon name="network" />
          网络成员<span className="count">{items.length}</span>
        </button>
        <button
          role="tab"
          aria-selected={tab === "configuration"}
          className={tab === "configuration" ? "active" : ""}
          onClick={() => setTab("configuration")}
        >
          <Icon name="settings" />
          网络配置
        </button>
      </div>
      {tab === "members" ? (
        <section className="panel">
          <div className="table-toolbar">
            <div className="member-summary">
              <span className="status-dot" />
              <strong>
                {items.filter((member) => member.authorized).length}
              </strong>
              <span>已授权</span>
              <span className="summary-divider" />
              <strong>
                {items.filter((member) => !member.authorized).length}
              </strong>
              <span>待授权</span>
            </div>
            <div className="toolbar-filters">
              <label className="search-input">
                <Icon name="search" />
                <input
                  aria-label="搜索成员"
                  value={search}
                  onChange={(event) => setSearch(event.target.value)}
                  placeholder="搜索设备、节点 ID 或 IP"
                />
              </label>
              <select
                aria-label="筛选授权状态"
                value={filter}
                onChange={(event) => setFilter(event.target.value)}
              >
                <option value="all">全部成员</option>
                <option value="authorized">已授权</option>
                <option value="pending">待授权</option>
              </select>
            </div>
          </div>
          {members.error && (
            <div className="panel-notice">
              <Notice onRetry={() => void members.refresh()}>
                {members.error}
              </Notice>
            </div>
          )}
          {members.loading && !members.data ? (
            <Spinner />
          ) : !items.length ? (
            <Empty
              title="等待设备加入"
              description="在 ZeroTier 客户端加入此网络后，设备会显示在这里。刷新列表即可查看。"
              action={<CopyID value={id} />}
            />
          ) : !filtered.length ? (
            <Empty
              icon="search"
              title="没有匹配的成员"
              description="调整搜索内容或授权状态筛选条件。"
            />
          ) : (
            <div className="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th>设备 / 节点 ID</th>
                    <th>授权</th>
                    <th>虚拟 IP</th>
                    <th>最近联系</th>
                    <th className="align-right">操作</th>
                  </tr>
                </thead>
                <tbody>
                  {filtered.map((member) => (
                    <tr key={member.id}>
                      <td>
                        <div className="member-name-cell">
                          <span className="node-avatar">
                            {member.id.slice(-2).toUpperCase()}
                          </span>
                          <span>
                            <strong>{member.name || "未命名设备"}</strong>
                            <code>{member.id}</code>
                            {member.note && (
                              <small
                                className="member-note"
                                title={member.note}
                              >
                                {member.note}
                              </small>
                            )}
                          </span>
                        </div>
                      </td>
                      <td>
                        <div className="switch-label">
                          <button
                            type="button"
                            role="switch"
                            aria-checked={!!member.authorized}
                            aria-label={`授权 ${member.name || member.id}`}
                            className={`switch ${member.authorized ? "enabled" : ""}`}
                            disabled={!!busy}
                            onClick={() => void authorize(member)}
                          >
                            <span />
                          </button>
                          <span>
                            {busy === member.id
                              ? "更新中"
                              : member.authorized
                                ? "已授权"
                                : "待授权"}
                          </span>
                        </div>
                      </td>
                      <td>
                        <div className="address-list">
                          {member.ipAssignments?.length ? (
                            member.ipAssignments.map((ip) => (
                              <code key={ip}>{ip}</code>
                            ))
                          ) : (
                            <span className="muted">尚未分配</span>
                          )}
                        </div>
                      </td>
                      <td
                        className="cell-secondary"
                        title="控制器记录的最近联系时间，不代表设备间的直连状态"
                      >
                        {dateText(member.lastSeen || member.lastOnline)}
                      </td>
                      <td>
                        <div className="row-actions">
                          <button
                            className="icon-button"
                            aria-label={`编辑成员 ${member.name || member.id}`}
                            onClick={() => setEditing(member)}
                            disabled={!!busy}
                          >
                            <Icon name="edit" />
                          </button>
                          <button
                            className="icon-button danger"
                            aria-label={`删除成员 ${member.name || member.id}`}
                            onClick={() => void remove(member)}
                            disabled={!!busy}
                          >
                            <Icon name="trash" />
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <div className="table-footer">
            显示 {filtered.length} / {items.length} 个成员
            <span>最近联系时间来自控制器记录</span>
          </div>
        </section>
      ) : (
        <section className="panel settings-panel">
          <div className="panel-heading">
            <div>
              <h2>网络配置</h2>
              <p>修改将应用到当前网络的控制器配置</p>
            </div>
          </div>
          {network.loading && !network.data ? (
            <Spinner />
          ) : network.data ? (
            <NetworkForm
              key={`${id}-${JSON.stringify(network.data.network)}`}
              network={network.data.network}
              onSave={() => {
                setSuccess("网络配置已保存。");
                void network.refresh();
              }}
            />
          ) : (
            <Empty
              icon="settings"
              title="暂时无法读取配置"
              description="请检查控制器连接后重试。"
            />
          )}
        </section>
      )}
      {editing && (
        <Modal title="编辑成员" onClose={closeEditor}>
          <MemberForm
            member={editing}
            nwid={id}
            onCancel={closeEditor}
            onSave={() => {
              closeEditor();
              setSuccess("成员配置已保存。");
              void members.refresh();
            }}
          />
        </Modal>
      )}
    </>
  );
}

const auditLabels: Record<string, string> = {
  "auth.login": "登录工作台",
  "auth.logout": "退出登录",
  "auth.password": "修改密码",
  "auth.password_changed": "修改密码",
  "network.create": "创建网络",
  "network.update": "修改网络",
  "network.delete": "删除网络",
  "member.update": "更新成员",
  "member.delete": "删除成员",
  "admin.create": "创建管理员",
  "admin.reset_password": "重置管理员密码",
};

function AuditPage() {
  const { data, loading, error, refresh } = useLoad(() =>
    request<{ events: AuditEvent[] }>("/audit?limit=100"),
  );
  const [search, setSearch] = useState("");
  const events = data?.events ?? [];
  const filtered = events.filter((event) =>
    `${event.actor} ${event.action} ${auditLabels[event.action] ?? ""} ${event.target}`
      .toLowerCase()
      .includes(search.toLowerCase()),
  );
  return (
    <>
      <PageHeading
        eyebrow="ACTIVITY LOG"
        title="操作记录"
        description="追踪管理操作与配置变更。"
      >
        <Button onClick={() => void refresh()} disabled={loading}>
          <Icon name="refresh" />
          刷新
        </Button>
      </PageHeading>
      {error && <Notice onRetry={() => void refresh()}>{error}</Notice>}
      <section className="panel">
        <div className="table-toolbar">
          <div className="section-title">
            <h2>最近操作</h2>
            <span className="count">{events.length}</span>
          </div>
          <label className="search-input">
            <Icon name="search" />
            <input
              aria-label="搜索操作记录"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder="搜索操作人、操作或对象"
            />
          </label>
        </div>
        {loading && !data ? (
          <Spinner />
        ) : !filtered.length ? (
          <Empty
            icon="activity"
            title={search ? "没有匹配的记录" : "还没有操作记录"}
            description={
              search ? "试试其他搜索条件。" : "网络管理和账号操作会记录在这里。"
            }
          />
        ) : (
          <div className="table-scroll">
            <table>
              <thead>
                <tr>
                  <th>操作</th>
                  <th>操作人</th>
                  <th>对象</th>
                  <th>时间</th>
                  <th>详情</th>
                </tr>
              </thead>
              <tbody>
                {filtered.map((event) => (
                  <tr key={event.id}>
                    <td>
                      <span className="audit-action">
                        <span className="audit-dot" />
                        {auditLabels[event.action] ?? event.action}
                      </span>
                    </td>
                    <td>{event.actor}</td>
                    <td>
                      <code className="audit-target">
                        {event.target || "—"}
                      </code>
                    </td>
                    <td className="cell-secondary">
                      {dateText(event.createdAt)}
                    </td>
                    <td>
                      {event.details ? (
                        <details className="audit-details">
                          <summary>查看</summary>
                          <pre>{event.details}</pre>
                        </details>
                      ) : (
                        "—"
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <div className="table-footer">
          最近 {events.length} 条记录<span>时间按浏览器所在时区显示</span>
        </div>
      </section>
    </>
  );
}

function SettingsPage({
  username,
  onPasswordChanged,
}: {
  username: string;
  onPasswordChanged: () => void;
}) {
  const [currentPassword, setCurrent] = useState("");
  const [newPassword, setNew] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function submit(event: FormEvent) {
    event.preventDefault();
    setError("");
    if (newPassword !== confirmation) {
      setError("两次输入的新密码不一致。");
      return;
    }
    const length = new TextEncoder().encode(newPassword).length;
    if (length < 12 || length > 128) {
      setError(
        "新密码长度需要为 12–128 字节；建议使用至少 12 个字母、数字或符号。",
      );
      return;
    }
    setBusy(true);
    try {
      await request("/auth/password", "POST", { currentPassword, newPassword });
      onPasswordChanged();
    } catch (reason) {
      setError(errorMessage(reason));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <PageHeading
        eyebrow="ACCOUNT"
        title="账号设置"
        description="管理你的工作台登录凭据。"
      />
      <div className="account-layout">
        <section className="panel profile-card">
          <span className="profile-avatar">
            {username.slice(0, 1).toUpperCase()}
          </span>
          <h2>{username}</h2>
          <Badge tone="green">管理员</Badge>
          <p>此账号可以管理当前控制器中的网络和成员。</p>
        </section>
        <section className="panel password-panel">
          <div className="panel-heading">
            <div>
              <h2>修改密码</h2>
              <p>修改成功后，所有现有登录会话将退出。</p>
            </div>
            <Icon name="lock" />
          </div>
          <form className="form-content" onSubmit={submit} aria-busy={busy}>
            {error && <Notice>{error}</Notice>}
            <label className="field">
              <span>当前密码</span>
              <input
                type="password"
                autoComplete="current-password"
                value={currentPassword}
                onChange={(event) => setCurrent(event.target.value)}
                required
                disabled={busy}
              />
            </label>
            <label className="field">
              <span>新密码</span>
              <input
                type="password"
                autoComplete="new-password"
                value={newPassword}
                onChange={(event) => setNew(event.target.value)}
                required
                maxLength={128}
                disabled={busy}
              />
              <small>建议至少 12 个字母、数字或符号。</small>
            </label>
            <label className="field">
              <span>确认新密码</span>
              <input
                type="password"
                autoComplete="new-password"
                value={confirmation}
                onChange={(event) => setConfirmation(event.target.value)}
                required
                maxLength={128}
                disabled={busy}
              />
            </label>
            <div className="form-actions">
              <Button variant="primary" disabled={busy} type="submit">
                {busy ? "正在更新…" : "更新密码"}
              </Button>
            </div>
          </form>
        </section>
      </div>
    </>
  );
}

function readRoute(): { page: Page; id?: string } {
  const [page, id] = window.location.hash.replace(/^#\/?/, "").split("/");
  const validPages: Page[] = ["overview", "networks", "audit", "settings"];
  return {
    page: validPages.includes(page as Page) ? (page as Page) : "overview",
    id: page === "networks" && /^[0-9a-f]{16}$/.test(id ?? "") ? id : undefined,
  };
}

const pages: { id: Page; label: string; icon: IconName }[] = [
  { id: "overview", label: "网络概览", icon: "grid" },
  { id: "networks", label: "网络管理", icon: "network" },
  { id: "audit", label: "操作记录", icon: "activity" },
  { id: "settings", label: "账号设置", icon: "settings" },
];

export default function App() {
  const [session, setSession] = useState<Session>();
  const [checking, setChecking] = useState(true);
  const [initialError, setInitialError] = useState("");
  const [notice, setNotice] = useState("");
  const [route, setRoute] = useState(readRoute);
  const [mobileMenu, setMobileMenu] = useState(false);
  const [creating, setCreating] = useState(false);
  const [loggingOut, setLoggingOut] = useState(false);
  const [logoutError, setLogoutError] = useState("");
  const [version, setVersion] = useState("");
  function applySession(value: Session) {
    setCSRFToken(value.csrfToken);
    setSession(value);
    setInitialError("");
    setNotice("");
  }
  useEffect(() => {
    let active = true;
    void request<Session>("/auth/session")
      .then((value) => {
        if (active) applySession(value);
      })
      .catch((error) => {
        if (active) setInitialError(errorMessage(error));
      })
      .finally(() => {
        if (active) setChecking(false);
      });
    void request<{ version: string }>("/health")
      .then((value) => {
        if (active) setVersion(value.version);
      })
      .catch(() => {});
    function expired() {
      setCSRFToken();
      setSession({ authenticated: false });
      setNotice("登录状态已失效，请重新登录。");
      setCreating(false);
    }
    window.addEventListener("session-expired", expired);
    return () => {
      active = false;
      window.removeEventListener("session-expired", expired);
    };
  }, []);
  useEffect(() => {
    function changed() {
      setRoute(readRoute());
      setMobileMenu(false);
    }
    window.addEventListener("hashchange", changed);
    return () => window.removeEventListener("hashchange", changed);
  }, []);
  function navigate(page: Page, id?: string) {
    window.location.hash = id ? `${page}/${id}` : page;
    setRoute({ page, id });
    setMobileMenu(false);
    window.scrollTo({ top: 0 });
  }
  const closeCreate = useCallback(() => setCreating(false), []);
  async function logout() {
    setLoggingOut(true);
    setLogoutError("");
    try {
      await request("/auth/logout", "POST", {});
      setCSRFToken();
      setSession({ authenticated: false });
      setNotice("你已安全退出。");
    } catch (reason) {
      setLogoutError(errorMessage(reason));
    } finally {
      setLoggingOut(false);
    }
  }
  if (checking)
    return (
      <div className="startup">
        <span className="brand-mark">
          <Icon name="network" />
        </span>
        <Spinner label="正在连接工作台…" />
      </div>
    );
  if (!session?.authenticated)
    return (
      <Login
        onLogin={applySession}
        notice={notice}
        initialError={initialError}
      />
    );
  const username = session.user?.username ?? "管理员";
  return (
    <div className="app-shell">
      {mobileMenu && (
        <button
          className="sidebar-overlay"
          aria-label="关闭导航"
          onClick={() => setMobileMenu(false)}
        />
      )}
      <aside className={`sidebar ${mobileMenu ? "is-open" : ""}`}>
        <a href="#overview" className="brand">
          <span className="brand-mark">
            <Icon name="network" />
          </span>
          <span>
            ZTNET <b>Go</b>
          </span>
        </a>
        <div className="workspace-chip">
          <span className="workspace-icon">Z</span>
          <div>
            <strong>自建网络工作台</strong>
            <span>个人控制器</span>
          </div>
        </div>
        <div className="nav-label">工作空间</div>
        <nav aria-label="主导航">
          {pages.map((page) => (
            <a
              key={page.id}
              className={`nav-item ${route.page === page.id ? "active" : ""}`}
              href={`#${page.id}`}
              onClick={() => setMobileMenu(false)}
              aria-current={route.page === page.id ? "page" : undefined}
            >
              <Icon name={page.icon} />
              <span>{page.label}</span>
              {route.page === page.id && <span className="nav-indicator" />}
            </a>
          ))}
        </nav>
        <div className="sidebar-bottom">
          <div className="sidebar-version">
            <span className="status-dot" />
            {version || "ZTNET Go"}
            <Badge>ALPHA</Badge>
          </div>
          <div className="user-menu">
            <span className="user-avatar">
              {username.slice(0, 1).toUpperCase()}
            </span>
            <div>
              <strong>{username}</strong>
              <span>管理员</span>
            </div>
            <button
              className="icon-button"
              aria-label="退出登录"
              title="退出登录"
              disabled={loggingOut}
              onClick={() => void logout()}
            >
              <Icon name="logout" />
            </button>
          </div>
        </div>
      </aside>
      <div className="main-shell">
        <header className="topbar">
          <div className="topbar-location">
            <button
              className="icon-button mobile-menu"
              aria-label="打开导航"
              onClick={() => setMobileMenu(true)}
            >
              <Icon name="menu" />
            </button>
            <span>工作空间</span>
            <Icon name="chevron" />
            <strong>
              {pages.find((page) => page.id === route.page)?.label}
            </strong>
          </div>
          <span className="topbar-label">
            <Icon name="lock" />
            管理控制台
          </span>
        </header>
        <main className="main-content" id="main-content">
          {logoutError && <Notice>{logoutError}</Notice>}
          {route.page === "overview" && (
            <Overview onCreate={() => setCreating(true)} navigate={navigate} />
          )}
          {route.page === "networks" &&
            (route.id ? (
              <NetworkDetail key={route.id} id={route.id} navigate={navigate} />
            ) : (
              <NetworkList
                onCreate={() => setCreating(true)}
                navigate={navigate}
              />
            ))}
          {route.page === "audit" && <AuditPage />}
          {route.page === "settings" && (
            <SettingsPage
              username={username}
              onPasswordChanged={() => {
                setCSRFToken();
                setSession({ authenticated: false });
                setNotice("密码已更新，请使用新密码登录。");
              }}
            />
          )}
          <footer className="app-footer">
            <span>ZTNET Go</span>
            <span>轻量、自托管的 ZeroTier 管理工作台</span>
          </footer>
        </main>
      </div>
      {creating && (
        <Modal title="创建网络" onClose={closeCreate}>
          <NetworkForm
            onCancel={closeCreate}
            onSave={(network) => {
              closeCreate();
              navigate("networks", network.id);
            }}
          />
        </Modal>
      )}
    </div>
  );
}
