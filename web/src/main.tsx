import { StrictMode, useState, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider, QueryCache, MutationCache } from "@tanstack/react-query";
import { TRPCClientError } from "@trpc/client";
import toast from "react-hot-toast";
import { api, createAPIClient } from "~/utils/api";
import { clearSession } from "~/lib/authClient";
import App from "~/pages/_app";
import Application from "~/compat/application";

export function Providers({ children }: { children: ReactNode }) {
  const handleError = (error: Error, showToast = true) => {
    // A failed item in a tRPC batch has HTTP 207; inspect its procedure error.
    if (error instanceof TRPCClientError && error.data?.code === "UNAUTHORIZED") clearSession();
    if (showToast) toast.error(error.message);
  };
  const [queryClient] = useState(() => new QueryClient({
    queryCache: new QueryCache({ onError: (error) => handleError(error) }),
    mutationCache: new MutationCache({ onError: (error, _variables, _context, mutation) => handleError(error, !mutation.options.onError) }),
    defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: true }, mutations: { retry: false } },
  }));
  const [trpcClient] = useState(createAPIClient);
  return <QueryClientProvider client={queryClient}><api.Provider client={trpcClient} queryClient={queryClient}><App>{children}</App></api.Provider></QueryClientProvider>;
}
const root = document.getElementById("root");
if (root) createRoot(root).render(<StrictMode><Providers><Application /></Providers></StrictMode>);
