import type { Product } from "@luminyra/console/console";
import { type ConsoleMutationMeta, createQueryClient } from "@luminyra/console/lib/query";

import { errorAction } from "@/components/raw";
import { productArt } from "@/product-art";

declare module "@tanstack/react-query" {
  interface Register {
    mutationMeta: ConsoleMutationMeta;
  }
}

// What this console has of its own, whether it stands alone (main.tsx) or in
// another page (embed.tsx).

export const product: Product = { name: "bell", ...productArt, errorAction };

export const queryClient = (onExpired: () => void) => createQueryClient({ onExpired });
