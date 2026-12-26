import { createContext, useContext } from "react";

import type { ConsoleConfig, Me } from "@/lib/api";

// Session is the operator who signed in, at which ward and to which lark.
export interface Session {
  config: ConsoleConfig;
  me: Me;
  signOut: () => void;
}

export const SessionContext = createContext<Session | null>(null);

export function useSession(): Session {
  const session = useContext(SessionContext);
  if (!session) throw new Error("useSession must be used within a signed-in console");
  return session;
}

// useMayChange says whether the operator may act on groups, members and
// reports, and useMaySet whether they may change apps and their settings. The
// console leaves out what they may not do; lark checks every call by itself.
export const useMayChange = () => !!useSession().me.admin;
export const useMaySet = () => !!useSession().me.settings;
