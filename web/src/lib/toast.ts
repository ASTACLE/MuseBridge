import { toast as sonnerToast } from "sonner";

/* Single toast entry for the whole UI (batch 4): action-failure
 * errors are red and never auto-dismiss — a failure the user
 * missed is a failure they cannot act on; they close it
 * themselves. Success keeps the default short feedback.
 *
 * State errors are different: "channel not listening" describes a
 * moment, and the channel recovering makes the toast a false
 * alarm that contradicts the green top-bar dot (2026-12-13: an
 * Infinity toast outlived the outage it reported). State errors
 * carry a stable id, auto-dismiss, and are dismissed the moment
 * the state reads healthy again — one judgement source, the live
 * connection status. */
export const toast = {
  success: (message: string) => sonnerToast.success(message),
  error: (message: string) =>
    sonnerToast.error(message, {
      duration: Infinity,
      closeButton: true,
      // Red styling lives in components/ui/sonner.tsx
      // (classNames.error), the design-gate exempted layer.
    }),
  stateError: (id: string, message: string) =>
    sonnerToast.error(message, { id, duration: 8000, closeButton: true }),
  dismiss: (id: string) => sonnerToast.dismiss(id),
};

/* Stable id for the EasyTier channel state toast, shared by the
 * access page (raises it) and the status provider (dismisses it
 * on recovery). */
export const EASYTIER_TOAST_ID = "easytier-channel-state";
