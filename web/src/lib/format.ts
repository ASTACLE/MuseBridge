import type { JobView, Mode, ToolTier } from "./api";

/* Shared plain-language formatting for jobs, tools and activity. */

export function jobCommand(
  job: Pick<JobView, "command" | "program" | "args">,
): string {
  if (job.command) return job.command;
  return [job.program, ...(job.args ?? [])].join(" ").trim();
}

export const TOOL_LABEL: Record<string, string> = {
  report: "汇报进度",
  list: "列目录",
  read: "读文件",
  search: "搜索",
  write: "写文件",
  mkdir: "建目录",
  exec: "跑命令",
  "auto-continue": "自动继续",
};

export const TOOL_DESC: Record<string, string> = {
  report: "Muse 干活前先汇报项目、进度和正在做什么，不汇报不让调用其他工具",
  list: "看授权目录里有什么文件",
  read: "读取授权目录里的文本文件",
  search: "在授权目录里按文件名或内容搜索",
  write: "写入或修改授权目录里的文件",
  mkdir: "在授权目录里新建文件夹",
  exec: "在授权目录里运行命令（构建、测试、git 等）",
};

export const TIER_LABEL: Record<ToolTier, string> = {
  allow: "始终允许",
  ask: "需要批准",
  block: "禁止",
};

export const MODE_LABEL: Record<Mode, string> = {
  strict: "严格",
  standard: "标准",
  loose: "宽松",
};

export const MODE_DESC: Record<Mode, string> = {
  strict: "汇报 5 分钟过期，盯得紧",
  standard: "汇报 10 分钟过期",
  loose: "汇报 30 分钟过期，少打扰",
};

export function timeAgo(iso: string): string {
  const sec = Math.max(
    0,
    Math.floor((Date.now() - new Date(iso).getTime()) / 1000),
  );
  if (sec < 10) return "刚刚";
  if (sec < 60) return `${sec} 秒前`;
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min} 分钟前`;
  const hr = Math.floor(min / 60);
  if (hr < 24) return `${hr} 小时前`;
  return `${Math.floor(hr / 24)} 天前`;
}

export function jobStatusLabel(status: string): string {
  switch (status) {
    case "cancelled":
      return "已取消";
    case "running":
      return "运行中";
    case "done":
      return "成功";
    case "failed":
      return "失败";
    case "timeout":
      return "超时";
    case "unknown":
      // Audit history: a start with no terminal entry means the
      // gateway restarted mid-run; outcome is genuinely unknown.
      return "被重启打断";
    default:
      return status;
  }
}

export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  if (n < 1024) return `${Math.round(n)} B`;
  if (n < 1024 * 1024) return `${trimDecimal(n / 1024, 1)} KB`;
  if (n < 1024 * 1024 * 1024) return `${trimDecimal(n / 1024 / 1024, 2)} MB`;
  return `${trimDecimal(n / 1024 / 1024 / 1024, 2)} GB`;
}

function trimDecimal(n: number, digits: number): string {
  return n.toFixed(digits).replace(/\.0+$|(\.\d*?)0+$/, "$1");
}

export function formatRate(bytesLastMin: number): string {
  return `${formatBytes(bytesLastMin / 60)}/s`;
}
