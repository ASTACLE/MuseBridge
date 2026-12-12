import {
  createContext,
  useCallback,
  useContext,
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
  /** 同类操作共用一个 key，勾了「下次不要再提示」后同类直接执行 */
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

export function ConfirmProvider({ children }: { children: ReactNode }) {
  const [opts, setOpts] = useState<ConfirmOptions | null>(null);
  const [dontAsk, setDontAsk] = useState(false);
  const resolveRef = useRef<((v: boolean) => void) | null>(null);

  const confirm = useCallback<ConfirmFn>((o) => {
    if (localStorage.getItem(skipKey(o.key)) === "1") return Promise.resolve(true);
    setDontAsk(false);
    setOpts(o);
    return new Promise<boolean>((resolve) => {
      resolveRef.current = resolve;
    });
  }, []);

  const settle = (ok: boolean) => {
    if (ok && dontAsk && opts) localStorage.setItem(skipKey(opts.key), "1");
    setOpts(null);
    resolveRef.current?.(ok);
    resolveRef.current = null;
  };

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
          <DialogHeader className="flex-row items-start gap-3 px-5 pt-5 pb-1">
            <span
              className={
                opts?.destructive
                  ? "flex size-9 shrink-0 items-center justify-center rounded-full bg-destructive/10 text-destructive"
                  : "flex size-9 shrink-0 items-center justify-center rounded-full bg-muted text-muted-foreground"
              }
            >
              <TriangleAlertIcon className="size-4.5" />
            </span>
            <div className="min-w-0 pt-1">
              <DialogTitle className="text-[15px] leading-snug">{opts?.title}</DialogTitle>
              {opts?.description && (
                <DialogDescription className="mt-1.5 leading-relaxed">
                  {opts.description}
                </DialogDescription>
              )}
            </div>
          </DialogHeader>
          <label className="flex cursor-pointer items-center gap-2 px-5 pt-3 pb-1 text-[13px] text-muted-foreground select-none">
            <Checkbox
              checked={dontAsk}
              onCheckedChange={(v) => setDontAsk(v === true)}
            />
            下次不要再提示
          </label>
          <DialogFooter className="px-5 pt-3 pb-5">
            <Button variant="outline" onClick={() => settle(false)}>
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
