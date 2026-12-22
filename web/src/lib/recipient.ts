// The recipients searched for in this page load, by app. They may be
// someone's address, so they stay out of the URL and out of storage: Back
// from a notification finds the search again, a reload does not.
const searched = new Map<string, string>();

export const lastRecipient = (app: string) => searched.get(app) ?? "";

export function searchRecipient(app: string, recipient: string) {
  if (recipient) searched.set(app, recipient);
  else searched.delete(app);
}
