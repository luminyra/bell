import { createContext, useContext } from "react";

import type { ConsoleConfig, Operator } from "@/lib/api";

// Session is the operator who signed in, and to which ward.
export interface Session {
  config: ConsoleConfig;
  me: Operator;
  signOut: () => void;
}

export const SessionContext = createContext<Session | null>(null);

export function useSession(): Session {
  const session = useContext(SessionContext);
  if (!session) throw new Error("useSession must be used within a signed-in console");
  return session;
}
