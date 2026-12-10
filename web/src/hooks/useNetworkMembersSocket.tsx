import { useEffect } from "react";
import { create } from "zustand";
import { api } from "~/utils/api";
import { retainEvents, subscribeEvent, subscribeConnection } from "~/compat/events";
interface NetworkSocketState { connected: boolean; setConnected: (connected: boolean) => void }
export const useNetworkSocketStore = create<NetworkSocketState>((set) => ({ connected: false, setConnected: (connected) => set({ connected }) }));
/** Same live invalidation contract as upstream, over authenticated same-origin SSE. */
export const useNetworkMembersSocket = (nwid: string, central = false): void => {
  const utils = api.useUtils();
  const setConnected = useNetworkSocketStore((s) => s.setConnected);
  useEffect(() => {
    if (!nwid || central) { setConnected(false); return; }
    const release = retainEvents();
    const disconnected = subscribeConnection(setConnected);
    const unsubscribe = subscribeEvent("network-members", (data) => {
      if (!data || typeof data !== "object" || !("nwid" in data) || data.nwid !== nwid) return;
      void utils.network.getNetworkMembers.invalidate({ nwid });
      void utils.network.getNetworkById.invalidate({ nwid });
    });
    return () => { unsubscribe(); disconnected(); release(); setConnected(false); };
  }, [nwid, central, utils, setConnected]);
};
export default useNetworkMembersSocket;
