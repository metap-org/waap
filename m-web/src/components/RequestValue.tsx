/**
 * A field of what a visitor's request carried (client address, path, a reporter's contact). The
 * server leaves it out, and marks the record requestDataMasked, for a caller without the right to
 * see request data (UC-09); this says so instead of showing an empty cell.
 */
import { useTranslation } from "react-i18next";
import { ApiError } from "@metap/platform-ui";

export const MASKED_FLAG = "requestDataMasked";

/** The field's text, the "hidden" label when the server hid it, or fallback. */
export function useRequestText() {
  const { t } = useTranslation();
  return (data: Record<string, unknown>, field: string, fallback = "—") => {
    const value = data[field];
    if (typeof value === "string" && value !== "") return value;
    return data[MASKED_FLAG] ? t("waf.requestData.masked") : fallback;
  };
}

export function RequestValue({
  data,
  field,
}: {
  data: Record<string, unknown>;
  field: string;
}) {
  const text = useRequestText();
  const hidden = Boolean(data[MASKED_FLAG]) && !data[field];
  return (
    <span className={hidden ? "italic text-muted-foreground" : undefined}>
      {text(data, field, "")}
    </span>
  );
}

/** Whether a read failed because request data may not be asked about here (403). */
export function requestDataForbidden(error: unknown): boolean {
  return error instanceof ApiError && error.status === 403;
}
