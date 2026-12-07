import { useI18n } from "vue-i18n";
import { toast } from "@/components/ui/sonner";
import { commercialErrorMessageKey } from "~/lib/api/growth-errors";

/**
 * Shows the localized commercial-limit message for a failed response, or the
 * caller's existing fallback message when the response has no known code.
 * Returns true when a commercial message was shown.
 */
export function useCommercialErrorToast() {
  const { t } = useI18n();

  return (status: number, data: unknown, fallbackKey: string, params: Record<string, unknown> = {}): boolean => {
    const messageKey = commercialErrorMessageKey(status, data);
    toast.error(messageKey ? t(messageKey) : t(fallbackKey, params));
    return messageKey !== null;
  };
}
