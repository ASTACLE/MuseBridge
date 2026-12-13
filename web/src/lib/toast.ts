import { toast as sonnerToast } from "sonner";

/* Single toast entry for the whole UI (batch 4): errors are red
 * and never auto-dismiss — a failure the user missed is a failure
 * they cannot act on; they close it themselves. Success keeps the
 * default short feedback. Fixing this at each of the ~60 call
 * sites would drift; the wrapper is the root. */
export const toast = {
  success: (message: string) => sonnerToast.success(message),
  error: (message: string) =>
    sonnerToast.error(message, {
      duration: Infinity,
      closeButton: true,
      // Red styling lives in components/ui/sonner.tsx
      // (classNames.error), the design-gate exempted layer.
    }),
};
