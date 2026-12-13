# 安装与首次运行

## 工具链（2026-12-08 在小文电脑上实测的版本）

- Go 1.27.4（windows/amd64）
- Node.js v26.13.1、npm 11.20.0、pnpm 12.25.1
- WebView2 Runtime 158.0.4370.61（窗口渲染靠它，没装窗口打不开）
- MyGo v0.10.0（已钉死在 `go.mod`，模块缓存里有，不用现下）

## 端口

- 后端：`127.0.0.1:18080`（第 2 步查过，空着）
- 单实例锁：MyGo 自带的文件锁，不占端口；设计稿提议的 `127.0.0.1:18091`
  没用上，留空。

## 构建

在仓库根目录跑 PowerShell：

```powershell
scripts/build.ps1
```

它会：`pnpm install` → `pnpm build`（前端）→ 把 `web/dist` 拷到
`internal/gateway/dist` → `go mod tidy` → 编出 `musebridge.exe`
（无控制台窗口版）。

构建要联网（pnpm 装依赖、Go 整理模块）。脚本不写死代理：
网络需要代理时，先设环境变量再跑（例如
`$env:MUSEBRIDGE_PROXY = "http://127.0.0.1:7890"`），
CI 和无代理环境直接跑即可。

## 运行

双击 `musebridge.exe`。窗口打开后：

- 点右上角关闭 → 窗口藏到托盘，进程还在。
- 点托盘图标 → 窗口再打开；右键托盘 → 菜单（打开主窗口 / 退出）。
- 健康接口：浏览器打开 `http://127.0.0.1:18080/api/v1/health`，
  应返回 `{"ok":true,"version":"1"}`。
- 日志：`%AppData%\MuseBridge\musebridge.log`。

## 常见问题

- 窗口打不开、日志说 WebView 不可用：装 WebView2 Runtime 再试。
- `18080` 被占：先停掉旧的 Python 状态服务 / exe（v0.2.0 的），再启动。
- 第二次双击没反应：第一个实例还在托盘里，点托盘图标把它叫出来。

## 网关实测（第 3 步，2026-12-08 在小文电脑上量的数）

- 1MCP 只认一个授权目录（工作目录）；`..` 逃出去会被拦，
  指向外面的目录链接（junction）两边后端都拒绝跟过去。
- 单次读上限：1.5 MB 能读（12.6 秒），2 MB 报 `schema_budget_exceeded`，
  8 MB 以上会把 1MCP 的文件服务读崩（工具从 77 个掉到 61 个，要重启
  1MCP 才回来）。网关的规矩：1.5 MB 以内一次读完，超了返回 413
  （写清 1.5MB 限额、分片读暂不支持）。分片读本来靠 dc 按行拼装，
  但本机发起的 dc 调用被 1MCP 的 legacy 交互租约堵死（回环与 Serve 都一样，
  远程节点调才通；尾网现已移除），所以第 3 步没有分片读。读二进制文件（exe）同样会
  读崩文件服务，`raw=1` 本版直接报 501 不读。
- 单次写上限：64 KB 能写，100 KB 报 HTTP 500 且一个字节都没写进去。
  网关的规矩：48 KB 一块，首块 `write_file`、后续块 `append_file`，
  写完按大小验、1.5 MB 以下再读回来比哈希。
- 内容搜索是网关侧 grep（递归列目录 + 读文件 + Go 里匹配，不区分大小写），
  跳过 >1.5MB 的文件和生成目录（`.git`、`node_modules`、`dist`、`.venv`、
  `__pycache__`）；只读文本扩展名白名单（`.txt` `.md` `.go` `.js` `.json`
  `.ps1` 等 + LICENSE/Makefile 等无扩展名文本文件）——1MCP files 后端读
  二进制会崩（实测：读 1MB Chrome Crashpad `.pma` 后工具数 77→61，
  必须重启 1MCP；见设计稿 §13）。读后仍做二进制嗅探。慢，但结果准。
  原生的 dc 内容搜索等 1MCP 修好本机 dc 再换回来。
- 搜索带子目录范围参数 `path`（默认整根别名）：整根内容搜实测 16 分钟多
  没跑完，没法用；正常用法是传一个项目目录（如 `MuseBridge-v03`），
  须 1 分钟内出结果。`path` 走同一套路径守卫，相对路径、不能逃出根。
- 按文件名搜也是网关侧：`files_1mcp_search_files` 在整根下 100000 条就停
  （`stopped after visiting 100000 entries`），整根搜不动。
  两种搜索都跳过生成目录（`.git`、`node_modules`、`dist`、`.venv`、`__pycache__`）。
- `dc start_process` 返回的文字里带 PID（`Process started with PID …`），
  第 6 步取消作业就靠解析它。
