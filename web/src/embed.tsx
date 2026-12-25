import "@/zod";
import { defineModule, SessionGate, useHost } from "@luminyra/console/embed";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { type AnyRouter, RouterProvider } from "@tanstack/react-router";
import type { ReactNode } from "react";

import { SessionContext, useSession } from "@/context/session";
import { Home } from "@/features/embed/home";
import { Person } from "@/features/embed/person";
import { texts } from "@/i18n";
import { api, type App, connect, settled } from "@/lib/api";
import { signedIn } from "@/lib/queries";
import { qk } from "@/lib/query-keys";
import { product, queryClient } from "@/own";
import { makeRouter } from "@/router";

// The console as a part of another page, bridge's. App (app.tsx) is its
// counterpart where the console stands alone: here the page signed the
// operator in, and bell is only asked who that is.

function Session({ children }: { children: ReactNode }) {
  const host = useHost();
  const client = useQueryClient();
  const who = useQuery({ queryKey: qk.me("host"), queryFn: () => signedIn(client), staleTime: Infinity });
  return <SessionGate query={who}>{(me) => <SessionContext value={{ config: settled(), me, signOut: host!.signOut }}>{children}</SessionContext>}</SessionGate>;
}

function View({ router }: { router: AnyRouter }) {
  const session = useSession();
  const queryClient = useQueryClient();
  return <RouterProvider router={router} context={{ session, queryClient }} />;
}

const apps = () => api.get<{ apps?: App[] }>("apps").then((r) => (r.apps ?? []).map((a) => ({ id: a.appId, name: a.name })));

export default defineModule({ product, texts, connect, client: queryClient, router: makeRouter, Session, View, Home, Person, apps });
