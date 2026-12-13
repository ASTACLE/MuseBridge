# MuseBridge 前端设计规范

个人专用软件，一套设计系统贯穿全项目。浅色表面 2026-12-13 向 Muse 网页版靠齐（取样：页底 #fcfcfc、气泡 #e9eaeb、用户气泡暖灰 #d2c6c9、输入框 #fefefe、主字 #111112），暖白中性、去蓝紫调，桥蓝保留作唯一强调色；深色暖中性不动：圆角、颜色、字阶、间距、阴影、
动效、布局只用下面定死的档位，不随手发明。改样式前先看这份；
`npm run check:design`（web/ 下）违规会报警，构建前跑一遍。

## 颜色：只用语义 token

组件里只许语义类名，禁止原始色板（`amber-500`、`emerald-600`…）、
禁止手写 `dark:` 覆盖、禁止十六进制色值。明暗两套在
`web/src/index.css` 的 token 里切换，组件不感知主题。

- 底/面：`background` `card` `popover` `sidebar` `muted` `accent` `secondary`
- 字：`foreground` `muted-foreground`，各面配 `-foreground`
- 主操作：`primary`（桥蓝，唯一强调色；停止/确认等主按钮一律走它）
- 状态三件套：`ok`/`ok-bg`/`ok-foreground`、`warn`/`warn-bg`/`warn-foreground`、`bad`/`bad-bg`/`bad-foreground`、`destructive`/`destructive-foreground`。实心状态色只许圆点/边框，文字一律用配对的 `-foreground`（浅色黄绿实心字只有 2.6–3.1、深色警告前景曾抄浅色值只有 1.15）；徽章/横幅统一浅底 `*-bg` + `*-foreground` 字，不许实心底压字。所有文字/底面配对在 `check:design` 里按 WCAG 4.5:1 验算，明暗两套都查，改 token 破对比度构建直接失败
- 终端：`terminal` / `terminal-foreground`
- 工具彩砖：`tile-1`…`tile-6`（分类色，只许工具图标砖用）
- 窗口关闭钮悬停：`window-close`/`window-close-foreground`（Windows 惯例红，只许这一处）
- 线/框：`border` `input` `ring`

## 字阶：五档

`text-xs` 12 / `text-sm` 14（正文默认）/ `text-base` 16 /
`text-xl` 20 / `text-display` 28。各页左上角大标题已去掉（2026-12-13 小文定，太占空间），display 档只留给真正需要大字的空状态等场景，不要再给页面加标题行。禁止 `text-[13px]`
这类任意值。字重只用 400/500/600/700（normal/medium/semibold/bold）。

## 间距：4 的倍数

只许 4/8/12/16/24/32（`gap-1/2/3/4/6/8`、`p-1/2/3/4/6/8`…）。
禁止半档（`gap-1.5`、`px-2.5`、`py-0.5`）。开关圆点定位
（`top-0.5`、`left-[22px]`）是几何不是间距，不在此列。

## 圆角：五档

`rounded-sm` 6（小芯片/复选框）/ `rounded-md` 8（按钮/输入/菜单项）/
`rounded-lg` 12（卡片内块/菜单）/ `rounded-xl` 16（卡片/对话框/面板）/
`rounded-full`（胶囊/圆钮/头像）。禁止裸 `rounded`、`rounded-2xl`。
明暗主题圆角一致，不随主题变形。

## 阴影：三档

`shadow-sm`（按钮/小控件）/ `shadow-card`（卡片）/
`shadow-panel`（面板/对话框/浮层）/ `shadow-float`（悬浮在滚动
内容之上的胶囊，四周阴影）。禁止 `shadow-md/lg/xl/xs`
和任意值阴影。

## 动效：两档时长，一条曲线

150ms（悬停/菜单/小状态）/ 200ms（面板/主题/布局），
曲线 `--ease-standard` cubic-bezier(0.2,0,0,1)。
`transition-*` 默认已是 150ms 标准曲线；需要 200 写 `duration-200`。
禁止其它 duration 和自创曲线。入场动画用 `pop-in`。

## 布局与响应式

- 页面容器 `mb-page`，卡片内边距以 16 为主（`p-4`），
  区块间距 16/24。
- 窄框（≤768px）规则只许写在 index.css 那一块合并的
  `@media (max-width:768px)` 里，不许再追加新块、不许 `!important`
  （无层样式天然压过 Tailwind 工具层）。单列、触控目标 ≥44px、
  底部 5 图标导航、任务胶囊单行横滚。
- 底部任务控件是 Cursor 式小药丸：状态+停止常驻，其余收溢出菜单。

## 组件

优先用 `web/src/components/ui/` 的 shadcn 式组件（Button/Badge/
Input/Dialog…）和 cva 变体；className 只管布局，不覆盖组件的
颜色字号。原生 `<button>` 只许图标钮/列表行这类无对应变体的场合。

## 例外（检查脚本放行，新增要在这里登记）

- `components/ui/sonner.tsx` 的 `!` 前缀类：压第三方 toast 样式。
- `focus-visible:ring-[3px]`：shadcn 焦点环原样。
- 窗口按钮 `w-[46px]`、开关圆点定位：系统几何尺寸。
- 遮罩走 `scrim` token（`bg-scrim/50`），不用 `bg-black`；
  彩色底上的白字走 `text-primary-foreground`，不用 `text-white`。
- 大间距缩进/留白（`pl-12` 对齐头像、`pb-24` 躲底部导航等）
  和原生 `<button>` 存量（图标钮/列表行/菜单行）在
  `web/scripts/design-baseline.json` 逐条登记理由，数量只许减不许增；
  任意值工具类只许基线白名单里的几何尺寸。

## 守门三层

1. 设计系统：本文件 + `web/src/index.css` token（颜色语义 token
   明暗两套、字阶五档、间距 4 倍数、圆角五档、阴影三档、
   动效 150/200 + `--ease-standard`，`--spacing` 锁 0.25rem）。
2. lint 守门：`npm run check:design`（构建第一步，违规构建失败）。
   拦 `!important`/`!` 前缀类、原始色板与任意色值、任意字号、
   阶梯外字号/字重/间距/圆角/阴影/时长/曲线、白名单外任意值、
   超基线的原生 `<button>`。
3. 几何不变量测试：`npm run geometry`（先 `npm run build`）。
   精简版不维护基准图：零新依赖，系统 Chromium 走 CDP，
   mock 本地接口+冻时钟，七页×宽浅/窄浅/宽暗断言：
   无横向溢出、交互元素不越界不互相遮挡、叶子文本不裁切。
   改样式后跑它，破版当场报警。

- 无障碍：键盘焦点全局可见（`:focus-visible`）；`prefers-reduced-motion` 时关动效（全站唯一允许 `!important` 处）；图标按钮必须 `aria-label`，输入框不能只靠 placeholder，导航当前项 `aria-current`，等确认横幅 `role="alert"`。
