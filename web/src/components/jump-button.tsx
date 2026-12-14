import { ArrowDownIcon } from "lucide-react";

/* Jump-to-bottom / new-message pill, Muse web form: centered
 * above the composer capsule, pale accent tint (the
 * --accent-tint token, derived from --primary so it follows
 * theme + accent preset), arrow + count when new activity
 * arrived while reading history. Replaces the old right-aligned
 * white circle with a green dot that did not count — the count
 * is the point: it tells the reader how much is waiting below
 * before they commit to jumping. Height is --capsule-btn, the
 * same token as the capsule's round buttons. */
export function JumpToBottomButton({
  unseen,
  onClick,
}: {
  unseen: number;
  onClick: () => void;
}) {
  const label =
    unseen > 0 ? `有 ${unseen} 条新动态，回到底部` : "回到底部";
  return (
    <button
      type="button"
      data-mb-jump-bottom=""
      data-mb-jump-unseen={unseen}
      onClick={onClick}
      aria-label={label}
      title={label}
      className="mb-jump-pill mb-hit mb-hit-y4 pointer-events-auto inline-flex shrink-0 items-center justify-center gap-1 rounded-full px-4 text-sm font-medium whitespace-nowrap transition active:scale-95"
    >
      <ArrowDownIcon className="size-4 shrink-0" />
      {unseen > 0 ? `${unseen > 99 ? "99+" : unseen} 条新动态` : "回到底部"}
    </button>
  );
}
