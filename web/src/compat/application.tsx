import { Component, useEffect, useState, type ReactNode, type ReactElement, type ComponentType } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslations } from "next-intl";
import { useRouter } from "next/router";
import { useAuthState } from "~/lib/authClient";
import { api } from "~/utils/api";
import { useSocketStore, useAsideChatStore } from "~/utils/store";
import { loadBootstrap, type Bootstrap } from "./bootstrap";
import { retainEvents, subscribeEvent } from "./events";

interface PageProps extends Bootstrap { auth: Bootstrap["user"] }
type Page = ComponentType<PageProps> & { getLayout?: (page: ReactElement<PageProps>) => ReactNode };
const pages = import.meta.glob<{ default: Page }>(["../pages/**/*.tsx", "!../pages/_app.tsx"]);
const routes = Object.fromEntries(Object.entries(pages).map(([name, loader]) => [name.replace("../pages", "").replace(/\/index\.tsx$/, "").replace(/\.tsx$/, "") || "/", loader]));
export const availableRoutes = Object.keys(routes);

function Loading() {
  const t = useTranslations();
  return <div role="status" className="flex min-h-[65vh] items-center justify-center gap-3"><span className="loading loading-spinner loading-lg" /><span>{t("commonSpinners.loading")}</span></div>;
}
function Failure({ message, retry }: { message: string; retry: () => void }) {
  const t = useTranslations("goShell");
  return <div className="mx-auto max-w-2xl p-8"><div role="alert" className="alert alert-error"><span>{message}</span><button type="button" className="btn btn-sm" onClick={retry}>{t("retry")}</button></div></div>;
}
class PageBoundary extends Component<{ children: ReactNode; fallback: ReactNode }, { error: boolean }> {
  state = { error: false };
  static getDerivedStateFromError() { return { error: true }; }
  render() { return this.state.error ? this.props.fallback : this.props.children; }
}
function LiveUpdates({ authenticated }: { authenticated: boolean }) {
  const utils = api.useUtils();
  const client = useQueryClient();
  useEffect(() => {
    if (!authenticated) return;
    const release = retainEvents();
    const refresh = () => { void utils.org.invalidate(); void utils.auth.me.invalidate(); void client.invalidateQueries({ queryKey: ["bootstrap"] }); };
    const offOrg = subscribeEvent("organization-changed", refresh);
    const offNotification = subscribeEvent("notification", () => { void utils.org.getOrgNotifications.invalidate(); });
    return () => { offOrg(); offNotification(); release(); };
  }, [authenticated, utils, client]);
  return null;
}

export default function Application() {
  const t = useTranslations("goShell");
  const router = useRouter();
  const auth = useAuthState();
  const queryClient = useQueryClient();
  const bootstrap = useQuery({ queryKey: ["bootstrap", auth.revision], queryFn: loadBootstrap, retry: 1, staleTime: 60_000 });
  const [loaded, setLoaded] = useState<{ pathname: string; Component: Page }>();
  const [loadError, setLoadError] = useState<string>();
  const [attempt, setAttempt] = useState(0);
  const publicPath = router.pathname.startsWith("/auth/") && router.pathname !== "/auth/password-change-required";
  const bypass = router.pathname === "/404" || router.pathname === "/locale-redirect";
  useEffect(() => {
    useSocketStore.setState({ messages: {}, notifications: {}, hasNewMessages: {} });
    useAsideChatStore.setState({ openChats: [] });
    queryClient.removeQueries({ predicate: (query) => query.queryKey[0] !== "bootstrap" });
  }, [auth.revision, queryClient]);
  useEffect(() => {
    const data = bootstrap.data;
    if (!data) return;
    if (router.pathname === "/") { void router.replace(data.authenticated ? "/network" : "/auth/login"); return; }
    if (bypass) return;
    if (!publicPath && !data.authenticated) { void router.replace("/auth/login"); return; }
    const invitation = router.query.invite || router.query.organizationInvite;
    if (router.pathname === "/auth/register" && !invitation && (!data.enableRegistration || data.oauthExclusiveLogin)) {
      void router.replace(data.oauthExclusiveLogin ? "/auth/login" : "/404"); return;
    }
    if (publicPath && data.authenticated && router.pathname !== "/auth/verifyEmail" && !router.query.organizationInvite) void router.replace("/network");
  }, [bootstrap.data, router, publicPath, bypass]);
  useEffect(() => {
    let cancelled = false; setLoadError(undefined);
    const loader = routes[router.pathname] || routes["/404"];
    void loader().then((module) => { if (!cancelled) setLoaded({ pathname: router.pathname, Component: module.default }); })
      .catch((error: unknown) => { if (!cancelled) setLoadError(error instanceof Error ? error.message : t("pageError")); });
    return () => { cancelled = true; };
  }, [router.pathname, attempt, t]);
  if (bootstrap.isError) return <Failure message={bootstrap.error.message} retry={() => void bootstrap.refetch()} />;
  if (loadError) return <Failure message={loadError} retry={() => setAttempt((n) => n + 1)} />;
  const data = bootstrap.data;
  if (!data || !loaded || loaded.pathname !== router.pathname || router.pathname === "/" || (!data.authenticated && !publicPath && !bypass)) return <Loading />;
  const props: PageProps = { ...data, auth: data.user };
  const page = <loaded.Component {...props} />;
  return <>
    <LiveUpdates authenticated={data.authenticated} />
    <PageBoundary key={`${router.pathname}:${attempt}`} fallback={<Failure message={t("pageError")} retry={() => setAttempt((n) => n + 1)} />}>
      {loaded.Component.getLayout ? loaded.Component.getLayout(page) : page}
    </PageBoundary>
  </>;
}
