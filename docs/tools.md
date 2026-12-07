# 工具清单详解

> 数据来源：2026-12-07 跑 `client.py list-tools` 实测 77 个，分组
> files 16 / dc 25 / win 17 / git 14 / serena 3 / ctx7 2。
> 两张表（全量 + 白名单）由 `scripts/vm/gen-tool-tables.py` 自动生成，
> 见 `docs/visualization/tool-tables.md`，不要手抄。

## 1MCP 全量 77 个

前缀：`files_1mcp_` / `dc_1mcp_` / `win_1mcp_` / `git_1mcp_` / `serena_1mcp_` / `ctx7_1mcp_`。
读写属性按工具名义划分：读 = 只读不改文件/系统；写 = 会改文件、进程、配置或桌面状态。

**files（16）**

- 读（10 个）：`directory_tree`、`get_file_info`、`list_allowed_directories`、
  `list_directory`、`list_directory_with_sizes`、`read_file`、`read_media_file`、
  `read_multiple_files`、`read_text_file`、`search_files`
- 写（6 个）：`append_file`、`copy_file`、`create_directory`、`edit_file`、
  `move_file`、`write_file`

**dc（25）**

- 读（14 个）：`get_config`、`get_file_info`、`get_more_search_results`、
  `get_recent_tool_calls`、`get_usage_stats`、`list_directory`、`list_processes`、
  `list_searches`、`list_sessions`、`read_file`、`read_multiple_files`、
  `read_process_output`、`start_search`、`stop_search`
- 写 / 控制（11 个）：`create_directory`、`edit_block`、`force_terminate`、
  `give_feedback_to_desktop_commander`、`interact_with_process`、`kill_process`、
  `move_file`、`set_config_value`、`start_process`、`write_file`、`write_pdf`

**win（17）**

- 读 / 等待（3 个）：`Snapshot`、`Wait`、`Scrape`
- 写 / 控制（14 个）：`App`、`Click`、`Clipboard`、`FileSystem`、`Move`、
  `MultiEdit`、`MultiSelect`、`Notification`、`PowerShell`、`Process`、
  `Registry`、`Scroll`、`Shortcut`、`Type`

**git（14）**

- 读（8 个）：`git_branch`、`git_diff`、`git_diff_staged`、`git_diff_unstaged`、
  `git_log`、`git_remote`、`git_show`、`git_status`
  （`git_remote` 只读列远端时算读，改远端被拦）
- 写（6 个）：`git_add`、`git_checkout`、`git_commit`、`git_create_branch`、
  `git_merge`、`git_reset`

**serena（3）**：`activate_project`、`initial_instructions`、`serena_repl`——语义操作，读 + 项目内操作。

**ctx7（2）**：`query-docs`、`resolve-library-id`——只读查询。

## VM 客户端白名单

`client/1mcp-client.py` 的 `ALLOWED_TOOLS`，共 49 个（第 6 步起：
`dc_1mcp_force_terminate` 已删出白名单，与 `kill_process` 同等待遇，原来 50 个）：

- **Tier 1——只读文件 10 个**：files 的 10 个读工具。这是默认安全基线。
- **Tier 2——小文 2026-12-03 批准“可以先改这些”**：在 Tier 1 之上加细编辑、
  搜索、终端、Serena、ctx7、git checkpoint 类工具。win 只开 `Snapshot` + `Wait`。
  - files 再加 `edit_file`、`write_file`、`create_directory`（共 13 个）
  - dc 19 个（见表 1 里“VM 白名单 = 是”的行）
  - git 10 个（`git_status`、`git_log`、`git_diff`、`git_diff_staged`、
    `git_diff_unstaged`、`git_show`、`git_branch`、`git_add`、`git_commit`、
    `git_create_branch`）
  - serena 3 个、ctx7 2 个、win 2 个（`Snapshot` + `Wait`）
- **服务器端实际暴露的比白名单多**：白名单之外的工具经这个 VM 客户端调不到，
  但这只是客户端自己在拦，不是服务器没提供——尾网内直接调 `:9443/mcp`
  就能用全部 77 个。白名单是自我约束，不是防线，见 `docs/security.md`。

## 一直拦着的项

| 被拦的项 | 原因 |
|---|---|
| `set_config_value`（dc） | 改 Desktop Commander 配置，误改影响全局 |
| `write_pdf`（dc） | 写 PDF，非日常需要 |
| `kill_process`（dc） | 杀进程不可逆，易误杀 |
| `force_terminate`（dc） | 强行终止进程，不可逆，易误杀；与 `kill_process` 同等待遇，第 6 步起已删出白名单 |
| `move_file`（dc） | 移动文件，误操作难回退 |
| `give_feedback_to_desktop_commander`（dc） | 给 Desktop Commander 的反馈通道，非日常需要 |
| files 的 `copy_file` / `move_file` / `append_file` | 复制 / 移动 / 追加文件，误操作难回退 |
| git 的 `git_reset` / `git_merge` / `git_checkout` / `git_remote` | reset 丢改动、merge 冲突、checkout 切错分支、remote 改远端 |
| win 的桌面控制类（Click / Type 等） | 点错、输错直接改桌面状态，只在小文逐次批准的步骤里临时加、用完即删 |

以上 13 个工具（不含 win 桌面控制类一组）都不在白名单里。注意：这张“拦着”只是
VM 客户端的自我约束，不是服务器防线——尾网内任何成员直接调 `:9443/mcp`
都能用全部 77 个工具，见 `docs/security.md`。

临时放开：2026-12-07 21:05 为 MuseLink 测试临时加回白名单的
`win_1mcp_Click` / `Type` / `Clipboard` / `Shortcut` / `Scroll` / `App`，
已于测试步骤结束（步骤 2.7，2026-12-07 21:47 清理）时删回，恢复只开 Snapshot + Wait，
工具表里不再标“临时放开”。

## 单文件读上限

**待核实。**`client.py` / files 后端里没有找到单文件读的上限数值
（`client.py` 里只有 HTTP 分块读取的 `chunk_size=8192`，那是传输分块，不是文件读上限），
本文件不编数字。第 3 步已核对 `client.py`，核不到就写“待核实”。
大文件不要一次读完，要分段读 / 只读需要的部分；不要一次读整库、
不要把大文件全文贴进汇报。
