import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { TriangleAlertIcon } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";

export type ConfirmOptions = {
  /** 同类操作共用一个 key。不可逆（destructive）操作永远不许
   * 永久跳过：不显示「下次不要再提示」，旧的跳过记录也作废。 */
  key: string;
  title: string;
  description?: string;
  confirmLabel?: string;
  destructive?: boolean;
};

type ConfirmFn = (opts: ConfirmOptions) => Promise<boolean>;

const ConfirmContext = createContext<ConfirmFn>(async () => false);

export function useConfirm(): ConfirmFn {
  return useContext(ConfirmContext);
}

const skipKey = (key: string) => `mb-confirm-skip:${key}`;
const skipped = (key: string) => {
  try {
    return localStorage.getItem(skipKey(key)) === "1";
  } catch {
    return false;
  }
};

type Entry = { opts: ConfirmOptions; resolve: (v: boolean) => void };

/* FIFO queue: concurrent confirm() calls line up instead of
 * overwriting each other. The old single-slot version replaced
 * the pending resolver on the second call, so the first caller's
 * promise never settled and its action hung forever. Every entry
 * here is resolved exactly once: by its own button, by dismiss,
 * by a same-key "don't ask again" granted to an earlier entry,
 * or with false if the provider unmounts. */
export function ConfirmProvider({ children }: { children: ReactNode }) {
  const [current, setCurrent] = useState<Entry | null>(null);
  const [dontAsk, setDontAsk] = useState(false);
  const currentRef = useRef<Entry | null>(null);
  const queueRef = useRef<Entry[]>([]);

  const show = useCallback((entry: Entry | null) => {
    currentRef.current = entry;
    setDontAsk(false);
    setCurrent(entry);
  }, []);

  // Advance to the next queued entry, auto-resolving any whose
  // key was just granted "don't ask again".
  const advance = useCallback(() => {
    let next = queueRef.current.shift() ?? null;
    while (next && !next.opts.destructive && skipped(next.opts.key)) {
      next.resolve(true);
      next = queueRef.current.shift() ?? null;
    }
    show(next);
  }, [show]);

  const confirm = useCallback<ConfirmFn>(
    (opts) => {
      if (!opts.destructive && skipped(opts.key)) return Promise.resolve(true);
      return new Promise<boolean>((resolve) => {
        const entry: Entry = { opts, resolve };
        if (currentRef.current) queueRef.current.push(entry);
        else show(entry);
      });
    },
    [show],
  );

  const settle = useCallback(
    (ok: boolean) => {
      const entry = currentRef.current;
      if (!entry) return; // already settled (e.g. Dialog close echo)
      currentRef.current = null;
      if (ok && dontAsk && !entry.opts.destructive) {
        try {
          localStorage.setItem(skipKey(entry.opts.key), "1");
        } catch { /* storage unavailable; just ask again next time */ }
      }
      entry.resolve(ok);
      advance();
    },
    [advance, dontAsk],
  );

  useEffect(
    () => () => {
      currentRef.current?.resolve(false);
      currentRef.current = null;
      for (const e of queueRef.current) e.resolve(false);
      queueRef.current = [];
    },
    [],
  );

  const cancelRef = useRef<HTMLButtonElement>(null);
  const returnFocusRef = useRef<HTMLElement | null>(null);
  useEffect(() => {
    if (current) {
      if (!returnFocusRef.current && document.activeElement instanceof HTMLElement)
        returnFocusRef.current = document.activeElement;
      // Initial focus lands on 取消， never on the destructive
      // button: Enter/Space by reflex must not confirm.
      const t = setTimeout(() => cancelRef.current?.focus(), 0);
      return () => clearTimeout(t);
    }
    const el = returnFocusRef.current;
    returnFocusRef.current = null;
    el?.focus();
  }, [current]);

  const opts = current?.opts ?? null;
  return (
    <ConfirmContext.Provider value={confirm}>
      {children}
      <Dialog
        open={opts !== null}
        onOpenChange={(open) => {
          if (!open) settle(false);
        }}
      >
        <DialogContent showCloseButton={false} className="gap-0 p-0 sm:max-w-sm">
          <DialogHeader className="flex-row items-start gap-3 px-6 pt-6 pb-1">
            <span
              className={
                opts?.destructive
                  ? "flex size-9 shrink-0 items-center justify-center rounded-full bg-bad-bg text-bad-foreground"
                  : "flex size-9 shrink-0 items-center justify-center rounded-full bg-muted text-muted-foreground"
              }
            >
              <TriangleAlertIcon className="size-4.5" />
            </span>
            <div className="min-w-0 pt-1">
              <DialogTitle className="text-base leading-snug">{opts?.title}</DialogTitle>
              {opts?.description && (
                <DialogDescription className="mt-2 leading-relaxed">
                  {opts.description}
                </DialogDescription>
              )}
            </div>
          </DialogHeader>
          {opts?.destructive ? (
            <p className="px-6 pt-3 pb-1 text-sm text-muted-foreground">
              这是不可逆操作，每次都会问，不提供「下次不要再提示」。
            </p>
          ) : (
            <label className="flex cursor-pointer items-center gap-2 px-6 pt-3 pb-1 text-sm text-muted-foreground select-none">
              <Checkbox
                checked={dontAsk}
                onCheckedChange={(v) => setDontAsk(v === true)}
              />
              下次不要再提示
            </label>
          )}
          <DialogFooter className="px-6 pt-3 pb-6">
            <Button variant="outline" ref={cancelRef} onClick={() => settle(false)}>
              取消
            </Button>
            <Button
              variant={opts?.destructive ? "destructive" : "default"}
              onClick={() => settle(true)}
            >
              {opts?.confirmLabel ?? "确定"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </ConfirmContext.Provider>
  );
}
