import "@/zod";
import { renderConsole } from "@luminyra/console/console";
import { type ConsoleMutationMeta, createQueryClient } from "@luminyra/console/lib/query";
import { startTheme } from "@luminyra/console/theme-provider";

import { productArt } from "./product-art";
import { App, expireSession } from "@/app";
import { errorAction } from "@/components/raw";
import { ready } from "@/i18n";
import "sonner/dist/styles.css";
import "@/styles.css";

declare module "@tanstack/react-query" {
  interface Register {
    mutationMeta: ConsoleMutationMeta;
  }
}

startTheme("bell");
// The active language is loaded before the first render, so no raw keys
// show while its chunk arrives.
await ready;
renderConsole(<App />, {
  product: { name: "bell", ...productArt, errorAction },
  queryClient: createQueryClient({ onExpired: expireSession }),
});
