import { toast } from "@metap/ui";

/** Where a person is in the add-a-zone flow. */
export type Step = 0 | 1 | 2 | 3;

export function copy(text: string, done: string) {
  void navigator.clipboard
    ?.writeText(text)
    .then(() => toast(done, { variant: "default" }))
    .catch(() => undefined);
}
