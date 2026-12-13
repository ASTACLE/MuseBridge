import { Toaster as Sonner, type ToasterProps } from "sonner";

function Toaster(props: ToasterProps) {
  return (
    <Sonner
      position="bottom-right"
      toastOptions={{
        classNames: {
          toast:
            "!bg-popover !text-popover-foreground !border-border !shadow-panel !rounded-xl !font-sans",
          description: "!text-muted-foreground",
          actionButton: "!bg-primary !text-primary-foreground",
          cancelButton: "!bg-muted !text-muted-foreground",
          // Errors are uniformly red (batch 4); persistence is
          // set in lib/toast.ts.
          error: "!border-bad/60 !bg-bad-bg !text-bad-foreground",
        },
      }}
      {...props}
    />
  );
}

export { Toaster };
