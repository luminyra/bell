import { z } from "zod";

import { i18n } from "./text.ts";

// Form fields hold text as typed; these schemas check it and turn it into
// the values the API takes. Their messages follow the console's language.

// required is text that may not be blank.
export const required = z
  .string()
  .trim()
  .min(1, { error: () => i18n.t("forms.required") });
