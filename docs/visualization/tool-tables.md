# 工具表（自动生成）

> 生成方式：`python3 scripts/vm/gen-tool-tables.py`，数据来源是
> `client/1mcp-client.py list-tools` 的实时输出，不要手抄。
> 本次工具总数：77 个（期望 77）。分组：files 16、dc 25、win 17、git 14、serena 3、ctx7 2。
> 生成时间：2026-12-07（本次运行 `list-tools` 实测，77 个工具）。

## 表 1：1MCP 全量工具

| 工具名 | 分组 | 读/写 | VM 白名单 | 备注 |
|---|---|---|---|---|
| `ctx7_1mcp_query-docs` | ctx7 | 读 | 是 |  |
| `ctx7_1mcp_resolve-library-id` | ctx7 | 读 | 是 |  |
| `dc_1mcp_create_directory` | dc | 写/控制 | 是 |  |
| `dc_1mcp_edit_block` | dc | 写/控制 | 是 |  |
| `dc_1mcp_force_terminate` | dc | 写/控制 | 否 | 一直拦着 |
| `dc_1mcp_get_config` | dc | 读 | 是 |  |
| `dc_1mcp_get_file_info` | dc | 读 | 是 |  |
| `dc_1mcp_get_more_search_results` | dc | 读 | 是 |  |
| `dc_1mcp_get_recent_tool_calls` | dc | 读 | 是 |  |
| `dc_1mcp_get_usage_stats` | dc | 读 | 是 |  |
| `dc_1mcp_give_feedback_to_desktop_commander` | dc | 写/控制 | 否 | 一直拦着 |
| `dc_1mcp_interact_with_process` | dc | 写/控制 | 是 |  |
| `dc_1mcp_kill_process` | dc | 写/控制 | 否 | 一直拦着 |
| `dc_1mcp_list_directory` | dc | 读 | 是 |  |
| `dc_1mcp_list_processes` | dc | 读 | 是 |  |
| `dc_1mcp_list_searches` | dc | 读 | 是 |  |
| `dc_1mcp_list_sessions` | dc | 读 | 是 |  |
| `dc_1mcp_move_file` | dc | 写/控制 | 否 | 一直拦着 |
| `dc_1mcp_read_file` | dc | 读 | 是 |  |
| `dc_1mcp_read_multiple_files` | dc | 读 | 是 |  |
| `dc_1mcp_read_process_output` | dc | 读 | 是 |  |
| `dc_1mcp_set_config_value` | dc | 写/控制 | 否 | 一直拦着 |
| `dc_1mcp_start_process` | dc | 写/控制 | 是 | 有界面程序必须走它起 |
| `dc_1mcp_start_search` | dc | 读 | 是 |  |
| `dc_1mcp_stop_search` | dc | 读 | 是 |  |
| `dc_1mcp_write_file` | dc | 写/控制 | 是 |  |
| `dc_1mcp_write_pdf` | dc | 写/控制 | 否 | 一直拦着 |
| `files_1mcp_append_file` | files | 写/控制 | 否 | 一直拦着 |
| `files_1mcp_copy_file` | files | 写/控制 | 否 | 一直拦着 |
| `files_1mcp_create_directory` | files | 写/控制 | 是 |  |
| `files_1mcp_directory_tree` | files | 读 | 是 |  |
| `files_1mcp_edit_file` | files | 写/控制 | 是 |  |
| `files_1mcp_get_file_info` | files | 读 | 是 |  |
| `files_1mcp_list_allowed_directories` | files | 读 | 是 |  |
| `files_1mcp_list_directory` | files | 读 | 是 |  |
| `files_1mcp_list_directory_with_sizes` | files | 读 | 是 |  |
| `files_1mcp_move_file` | files | 写/控制 | 否 | 一直拦着 |
| `files_1mcp_read_file` | files | 读 | 是 |  |
| `files_1mcp_read_media_file` | files | 读 | 是 |  |
| `files_1mcp_read_multiple_files` | files | 读 | 是 |  |
| `files_1mcp_read_text_file` | files | 读 | 是 |  |
| `files_1mcp_search_files` | files | 读 | 是 |  |
| `files_1mcp_write_file` | files | 写/控制 | 是 |  |
| `git_1mcp_git_add` | git | 写/控制 | 是 |  |
| `git_1mcp_git_branch` | git | 读 | 是 |  |
| `git_1mcp_git_checkout` | git | 写/控制 | 否 | 一直拦着 |
| `git_1mcp_git_commit` | git | 写/控制 | 是 |  |
| `git_1mcp_git_create_branch` | git | 写/控制 | 是 |  |
| `git_1mcp_git_diff` | git | 读 | 是 |  |
| `git_1mcp_git_diff_staged` | git | 读 | 是 |  |
| `git_1mcp_git_diff_unstaged` | git | 读 | 是 |  |
| `git_1mcp_git_log` | git | 读 | 是 |  |
| `git_1mcp_git_merge` | git | 写/控制 | 否 | 一直拦着 |
| `git_1mcp_git_remote` | git | 读 | 否 | 一直拦着（改远端被拦） |
| `git_1mcp_git_reset` | git | 写/控制 | 否 | 一直拦着 |
| `git_1mcp_git_show` | git | 读 | 是 |  |
| `git_1mcp_git_status` | git | 读 | 是 |  |
| `serena_1mcp_activate_project` | serena | 语义操作 | 是 |  |
| `serena_1mcp_initial_instructions` | serena | 语义操作 | 是 |  |
| `serena_1mcp_serena_repl` | serena | 语义操作 | 是 |  |
| `win_1mcp_App` | win | 写/控制 | 否 |  |
| `win_1mcp_Click` | win | 写/控制 | 否 |  |
| `win_1mcp_Clipboard` | win | 写/控制 | 否 |  |
| `win_1mcp_FileSystem` | win | 写/控制 | 否 |  |
| `win_1mcp_Move` | win | 写/控制 | 否 |  |
| `win_1mcp_MultiEdit` | win | 写/控制 | 否 |  |
| `win_1mcp_MultiSelect` | win | 写/控制 | 否 |  |
| `win_1mcp_Notification` | win | 写/控制 | 否 |  |
| `win_1mcp_PowerShell` | win | 写/控制 | 否 |  |
| `win_1mcp_Process` | win | 写/控制 | 否 |  |
| `win_1mcp_Registry` | win | 写/控制 | 否 |  |
| `win_1mcp_Scrape` | win | 读 | 否 |  |
| `win_1mcp_Scroll` | win | 写/控制 | 否 |  |
| `win_1mcp_Shortcut` | win | 写/控制 | 否 |  |
| `win_1mcp_Snapshot` | win | 读 | 是 |  |
| `win_1mcp_Type` | win | 写/控制 | 否 |  |
| `win_1mcp_Wait` | win | 读 | 是 |  |

## 表 2：VM 客户端白名单

白名单共 49 个工具（`client/1mcp-client.py` 的 `ALLOWED_TOOLS`），
其中在本次全量里的有 49 个。

> 计数口径：Tier 1 只读文件 10 个 + Tier 2 细编辑/搜索/终端/Serena/ctx7/git checkpoint 类 +
> win 只开 `Snapshot` + `Wait`。具体名单以 `client/1mcp-client.py` 的 `ALLOWED_TOOLS` 为准，
> 本表由 `scripts/vm/gen-tool-tables.py` 从 `list-tools` 自动生成，不要手抄。

| 分组 | 白名单工具数 |
|---|---|
| files | 13 |
| dc | 19 |
| win | 2（Snapshot + Wait） |
| git | 10 |
| serena | 3 |
| ctx7 | 2 |

完整名单见表 1 里“VM 白名单 = 是”的行。

## 一直拦着的项

以下 13 个工具不在 VM 白名单里（第 6 步起含 `force_terminate`，
与 `kill_process` 同等待遇）：`set_config_value`、`write_pdf`、
`kill_process`、`force_terminate`、`give_feedback_to_desktop_commander`、
`move_file`（dc）、files 的 `copy_file` / `move_file` / `append_file`、
git 的 `git_reset` / `git_merge` / `git_checkout` / `git_remote`，
另加 win 的桌面控制类（默认只开 `Snapshot` + `Wait`）。
详见 `docs/tools.md`。
