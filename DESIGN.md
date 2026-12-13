# MuseBridge 前端设计规范

个人专用软件，一套设计系统贯穿全项目。浅色表面 2026-12-13 向 Muse 网页版靠齐（取样：页底 #fcfcfc、助手气泡 #e9eaeb 中性灰（选中面取它，不取用户气泡 #d2c6c9 的粉调——v0.4.68 把粉调扩到全站被真机打回）、输入框 #fefefe、主字 #111112），暖白中性、去蓝紫调，桥蓝保留作唯一强调色；深色暖中性不动：圆角、颜色、字阶、间距、阴影、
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
- 账号头像色：`tile-1`…`tile-6`（只许账号头像身份色用；工具图标砖
  已改中性 `secondary`，彩砖不再和桥蓝抢强调，批5）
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

## 圆角：药丸定版（批5）

按钮全圆角药丸是定版，实现先行、规范跟上：`rounded-full` 是
按钮/输入框/下拉触发/徽章/菜单项/列表行/分段控件/胶囊/圆钮/
头像的唯一圆角，输入框下拉与药丸同形贴合（高 36、左右内边距 16）。
其余只剩三档：`rounded-sm` 6（复选框）/ `rounded-lg` 12（卡片内
代码块、logo 图）/ `rounded-xl` 16（卡片/对话框/菜单容器/面板）。
`rounded-md` 已退役，`check:design` 直接拦截；药丸原语组件
（button/input/select/badge/dropdown/list-row/tooltip）必须自带
`rounded-full`，检查脚本逐个断言。禁止裸 `rounded`、`rounded-2xl`。
明暗主题圆角一致，不随主题变形。主题钮与顶栏图标钮统一
`size-8 rounded-full`。

## 阴影：四档，各归其位

`shadow-sm`（按钮/输入等小控件）/ `shadow-card`（卡片本体）/
`shadow-panel`（一切浮层：对话框/下拉/菜单/tooltip/任务菜单）/
`shadow-float`（悬浮胶囊与回到底部钮）。胶囊形变外壳要裁内容，
用 `drop-shadow-float`（跟随裁剪后药丸轮廓投影，box-shadow 会被
裁掉）。禁止 `shadow-md/lg/xl/xs` 和任意值阴影；浮层不许借
`shadow-card`。

## 动效：两档时长，一条曲线

150ms（悬停/菜单/小状态）/ 200ms（面板/主题/布局），
曲线 `--ease-standard` cubic-bezier(0.2,0,0,1)。
`transition-*` 默认已是 150ms 标准曲线；需要 200 写 `duration-200`。
禁止其它 duration 和自创曲线。菜单/浮层入场一律 `animate-pop-in`
淡入（下拉、胶囊菜单、任务 +N 菜单、工作区子菜单同此）。
脉冲 `animate-pulse` 只留真运行/真加载（运行中状态点、运行中
工具图标、骨架屏），等你确认/已暂停是停住的状态不许脉冲，
`check:design` 白名单外直接拦截。

## 布局与响应式

- 页面容器 `mb-page`，区块间距 16/24。卡片内边距定死一种：
  内容卡 `p-4`、列表卡 `p-2`（行自带药丸内边距），由 Card
  组件 `variant` 决定，调用处不许再叠 `pt-4/py-1/px-2`；
  横幅 `px-4 py-3`。
- 窄框（≤768px）规则只许写在 index.css 那一块合并的
  `@media (max-width:768px)` 里，不许再追加新块、不许 `!important`
  （无层样式天然压过 Tailwind 工具层）。单列、触控目标 ≥44px、
  底部 5 图标导航、任务胶囊单行横滚。
- 底部任务胶囊 B 型（批5 小文选定，v0.4.70 圆钮放大）：图标型
  高 44，状态点+时长、纠偏药丸、暂停/恢复裸图标无底、停止是桥蓝实心圆钮
  白方块、三点图标，无文字按钮。三点是唯一锚点元素，固定面板
  右下角（距右 12、距面板底 12、导航之上；v0.4.68 居中胶囊右端
  的右下偏中位置被真机打回）：折叠时是 44 白面边框阴影圆钮、
  状态点右上；点开胶囊从锚点向左长开、右缘固定不再居中，三点
  折叠前后同一物理位置不动，展开/折叠底边同线、阴影保留；折叠
  点三点=展开，展开点三点=更多菜单（自动审批/工作区），收起靠
  点别处/滚动。展开态时长与暂停之间有纠偏输入框（社区式）：
  无内框无竖线无图标，浅灰填充小药丸只写「纠偏」；聚焦时
  焦点环包整个胶囊（focus-within），输入框随字数变宽、胶囊
  向左长大、三点锚点不动，窄框最大宽度不溢出、超长框内
  滚动；有字出现主题色上箭头发送圆钮，Enter 发送、中文
  输入法 composing 时 Enter 不误发，发送后缩回提示已排队，
  走现有 directive 通道进反馈流真用户指令卡；空输入无
  发送，草稿不丢。几何测试断言三点中心一致、右缘=面板右缘-12、
  底边对齐、热区 44。
- 反馈流跟随：贴底才跟随新事件（瞬时贴底不平滑拽），在看历史
  时新事件不拽回底部。回到底部是与三点锚点同尺寸同样式（44
  白面边框阴影）的向下箭头圆钮，叠在锚点上方间距 12，无文字；
  有未读新动态时右上标小绿点，不计数。

## 组件

优先用 `web/src/components/ui/` 的 shadcn 式组件（Button/Badge/
Input/Dialog…）和 cva 变体；className 只管布局，不覆盖组件的
颜色字号。原生 `<button>` 只许图标钮/列表行这类无对应变体的场合。
共享件（批5 抽出，不许各页手搓）：状态点/状态角标
`components/status-dot.tsx`（StatusDot/StatusChip，尺寸与脉冲
规则只在这里）、列表行 `components/ui/list-row.tsx`
（ListRow/ListRowButton 药丸行）。工具页分类选中只用桥蓝主色，
英文原名只进 title 不占一行。
焦点环全站一种：全局 `:focus-visible` 2px ring 描边 offset 2，
组件不许再叠 `ring-[3px]`（检查脚本拦截）。

## 文案词表（一个东西一个叫法）

任务状态只用 `TASK_STATUS_LABEL`：进行中/已暂停/等你确认/
已完成/已停止/已停滞/可关闭，不发明「运行中/正在处理/等待确认」
同义词（命令运行状态「运行中」是另一回事）。自动放行只叫
「自动审批」，不叫「自动继续」。工作区/全部项目照旧。

## 例外（检查脚本放行，新增要在这里登记）

- `components/ui/sonner.tsx` 的 `!` 前缀类：压第三方 toast 样式。
- （已删）`focus-visible:ring-[3px]` 焦点环例外：批5 统一全局描边。
- 窗口按钮 `w-[46px]`、开关圆点定位：系统几何尺寸。
- 遮罩走 `scrim` token（`bg-scrim/50`），不用 `bg-black`；
  彩色底上的白字走 `text-primary-foreground`，不用 `text-white`。
- 大间距缩进/留白（`pl-12` 对齐头像、`pb-24` 躲底部导航等）
  和原生 `<button>` 存量（图标钮/列表行/菜单行）在
  `web/scripts/design-baseline.json` 逐条登记理由，数量只许减不许增；
  任意值工具类只许基线白名单里的几何尺寸。

## 守门三层

1. 设计系统：本文件 + `web/src/index.css` token（颜色语义 token
   明暗两套、字阶五档、间距 4 倍数、圆角药丸 + 三档
   （sm 6/lg 12/xl 16）、阴影四档、
   动效 150/200 + `--ease-standard`，`--spacing` 锁 0.25rem）。
2. lint 守门：`npm run check:design`（构建第一步，违规构建失败）。
   拦 `!important`/`!` 前缀类、原始色板与任意色值、任意字号、
   阶梯外字号/字重/间距/圆角/阴影/时长/曲线、白名单外任意值、
   超基线的原生 `<button>`。
3. 几何不变量测试：`npm run geometry`（先 `npm run build`）。
   精简版不维护基准图：零新依赖，系统 Chromium 走 CDP，
   mock 本地接口+冻时钟，七页×五档视口（宽浅 1280/窄浅 390/
   360/320/宽暗 1280）断言：
   无横向溢出、交互元素不越界不互相遮挡、叶子文本不裁切。
   改样式后跑它，破版当场报警。

- 无障碍：键盘焦点全局可见（`:focus-visible`）；`prefers-reduced-motion` 时关动效（全站唯一允许 `!important` 处）；图标按钮必须 `aria-label`，输入框不能只靠 placeholder，导航当前项 `aria-current`，等确认横幅 `role="alert"`。
