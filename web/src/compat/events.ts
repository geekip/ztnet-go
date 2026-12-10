type Listener = (data: unknown) => void;
const handlers = new Map<string, Set<Listener>>();
const connectionListeners = new Set<(connected: boolean) => void>();
let source: EventSource | undefined;
let connected = false;
let users = 0;

function connection(value: boolean) {
  connected = value;
  connectionListeners.forEach((listener) => listener(value));
}
function ensureConnection() {
  if (source || typeof EventSource === "undefined") return;
  source = new EventSource("/api/events", { withCredentials: true });
  source.onopen = () => connection(true);
  source.onerror = () => connection(false);
  for (const event of ["network-members", "organization-message", "organization-changed", "notification"]) {
    source.addEventListener(event, (message: MessageEvent<string>) => {
      try {
        const data: unknown = JSON.parse(message.data);
        handlers.get(event)?.forEach((listener) => listener(data));
      } catch { /* Ignore malformed pushes; the query polling fallback remains active. */ }
    });
  }
}
export function retainEvents() {
  users += 1; ensureConnection();
  return () => {
    users = Math.max(0, users - 1);
    if (users === 0) { source?.close(); source = undefined; connection(false); }
  };
}
export function subscribeEvent(event: string, listener: Listener) {
  if (!handlers.has(event)) handlers.set(event, new Set());
  handlers.get(event).add(listener);
  return () => { handlers.get(event)?.delete(listener); };
}
export function subscribeConnection(listener: (connected: boolean) => void) {
  connectionListeners.add(listener); listener(connected);
  return () => { connectionListeners.delete(listener); };
}
