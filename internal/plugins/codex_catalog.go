package plugins

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// CodexCatalog mirrors the official Codex plugin marketplace
// (openai/plugins, openai-curated). Fetched live, cached 6h.
// Marketplace interaction shape references OpenMausBot (Apache-2.0):
// catalog browse, one-click install, OAuth on install.
var (
	codexMu    sync.Mutex
	codexCache []Plugin
	codexAt    time.Time
)

// codexZh gives a plain-Chinese one-liner per official plugin; the
// upstream shortDescription (English) is kept in Detail.
var codexZh = map[string]string{
	"linear": "规划和推进产品，管议题和项目", "atlassian-rovo": "查 Jira 议题和 Confluence 文档", "google-calendar": "读取和创建日程", "gmail": "读取和发送邮件", "slack": "发布动态和读取频道", "teams": "读取 Teams 消息和会议", "sharepoint": "浏览和管理 SharePoint 文件", "outlook-email": "读取和发送 Outlook 邮件", "outlook-calendar": "读取和创建 Outlook 日程", "canva": "做设计图和演示文稿", "figma": "读取 Figma 设计稿", "stripe": "查支付、客户和账单", "vercel": "部署网站和查部署状态", "game-studio": "做游戏原型和玩法", "superpowers": "一套强力开发工作流技能", "github": "议题、拉取请求和代码", "circleci": "查持续集成流水线", "google-drive": "浏览和管理云盘文件", "notion": "页面和数据库", "cloudflare": "管域名、Workers 和存储", "sentry": "查线上报错和崩溃", "build-ios-apps": "构建 iOS 应用", "build-macos-apps": "构建 macOS 应用", "build-web-apps": "构建网页应用", "build-web-data-visualization": "做数据可视化图表", "test-android-apps": "测试安卓应用", "life-science-research": "生命科学文献研究", "zotero": "管文献库和引用", "expo": "开发跨平台移动应用", "coderabbit": "自动审查代码", "remotion": "用代码做视频", "plugin-eval": "评测插件质量", "granola": "整理会议记录", "monday-com": "管项目和任务看板", "temporal": "编排可靠的工作流", "hyperframes": "做动态视频画面", "supabase": "数据库、登录和存储", "codex-security": "扫描代码安全问题", "twilio-developer-kit": "发短信和打电话的开发工具", "openai-developers": "查 OpenAI 接口文档", "datadog": "监控服务和日志", "zoom": "管会议和录制", "mixpanel-headless": "分析产品使用数据", "airtable": "管表格数据库", "nvidia": "英伟达开发工具和文档", "posthog": "分析用户行为和实验", "ngs-analysis": "分析基因测序数据", "shopify": "管店铺和订单", "magicpath": "设计和生成界面原型", "openai-ads-conversions": "回传广告转化数据", "boltz-api-cli": "预测蛋白质结构", "dropbox": "浏览和管理云盘文件", "product-design": "做产品设计方案", "data-analytics": "分析数据并出结论", "creative-production": "制作创意素材", "public-equity-investing": "研究上市股票投资", "adobe": "用 Adobe 工具做创意", "lovable": "用描述生成应用", "clickup": "管任务和项目", "consensus": "查学术研究共识", "chatcut": "剪辑视频", "higgsfield": "生成视频素材", "crowdstrike-falcon-foundry": "安全应用开发平台", "crowdstrike-falcon-fusion": "安全自动化编排", "qodo": "生成和审查测试代码",
}
var codexCatZh = map[string]string{
	"Productivity": "效率", "Communication": "沟通", "Creativity": "创意", "Finance": "金融", "Developer Tools": "开发", "Education & Research": "教育研究", "Scientific Research": "科学研究", "Security": "安全", "Data & Analytics": "数据分析", "Business & Operations": "商业运营",
}

// verifiedCodex: only plugins proven installable here — remote MCP
// with OAuth dynamic client registration, so mcp-remote can pop the
// browser authorization and tools load after approval (probed
// 2026-12-10: 31/65 have no MCP config, 6 are local-relative or
// mac-only, 16 remote have no DCR/no OAuth metadata and hang in
// loading without ever popping authorization, e.g. GitHub).
var verifiedCodex = map[string]bool{
	"linear": true, "canva": true, "figma": true, "vercel": true,
	"notion": true, "granola": true, "posthog": true, "dropbox": true,
	"clickup": true, "consensus": true,
}

type codexPluginJSON struct {
	Description string `json:"description"`
	Interface   struct {
		DisplayName      string `json:"displayName"`
		ShortDescription string `json:"shortDescription"`
		LongDescription  string `json:"longDescription"`
		Logo             string `json:"logo"`
		ComposerIcon     string `json:"composerIcon"`
		BrandColor       string `json:"brandColor"`
	} `json:"interface"`
}

type codexMarket struct {
	Plugins []struct {
		Name     string `json:"name"`
		Category string `json:"category"`
		Source   struct {
			Path string `json:"path"`
		} `json:"source"`
		Interface struct {
			DisplayName string `json:"displayName"`
		} `json:"interface"`
		Policy struct {
			Authentication string `json:"authentication"`
		} `json:"policy"`
	} `json:"plugins"`
}

func fetchCodex(rawurl string) (*http.Response, error) {
	proxy, _ := url.Parse("http://127.0.0.1:7890")
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	resp, err := client.Get(rawurl)
	if err == nil {
		return resp, nil
	}
	client2 := &http.Client{Timeout: 10 * time.Second}
	return client2.Get(rawurl)
}

func CodexCatalog() []Plugin {
	codexMu.Lock()
	defer codexMu.Unlock()
	if len(codexCache) > 0 && time.Since(codexAt) < 6*time.Hour {
		return codexCache
	}
	resp, err := fetchCodex("https://raw.githubusercontent.com/openai/plugins/main/.agents/plugins/marketplace.json")
	if err != nil {
		return codexCache
	}
	defer resp.Body.Close()
	var m codexMarket
	if json.NewDecoder(resp.Body).Decode(&m) != nil {
		return codexCache
	}
	kept := m.Plugins[:0]
	for _, p := range m.Plugins {
		if verifiedCodex[p.Name] {
			kept = append(kept, p)
		}
	}
	m.Plugins = kept
	out := make([]Plugin, len(m.Plugins))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 12)
	for i, p := range m.Plugins {
		wg.Add(1)
		go func(i int, name, category, auth, path, display string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			cat := codexCatZh[category]
			if cat == "" {
				cat = category
			}
			pl := Plugin{ID: "codex-" + name, Name: strings.ReplaceAll(name, "-", " "), Description: codexZh[name], Category: cat, Icon: "puzzle", Source: "Codex 官方市场（openai-curated）", Auth: auth, Tags: []string{"Codex", cat}}
			if display != "" {
				pl.Name = display
			}
			detail := "来自 Codex 官方插件目录，目录随上游更新。点连接会拉取该插件的 MCP 配置：远程服务经 mcp-remote 桥接，首次运行打开浏览器授权（OAuth），授权后工具真可用；卸载真移除。"
			// Real icon + descriptions from the plugin's own manifest.
			if path != "" {
				var resp *http.Response
				var err error
				for try := 0; try < 3; try++ {
					resp, err = fetchCodex("https://raw.githubusercontent.com/openai/plugins/main/plugins/" + name + "/.codex-plugin/plugin.json")
					if err == nil && resp.StatusCode == 200 {
						break
					}
					if resp != nil {
						resp.Body.Close()
						resp = nil
					}
				}
				if err == nil && resp != nil {
					var pj codexPluginJSON
					if json.NewDecoder(resp.Body).Decode(&pj) == nil {
						if pj.Interface.DisplayName != "" {
							pl.Name = pj.Interface.DisplayName
						}
						logo := pj.Interface.Logo
						if logo == "" {
							logo = pj.Interface.ComposerIcon
						}
						if logo != "" && !strings.HasPrefix(logo, "http") {
							pl.IconURL = "https://raw.githubusercontent.com/openai/plugins/main/plugins/" + name + "/" + strings.TrimPrefix(logo, "./")
						} else {
							pl.IconURL = logo
						}
						pl.BrandColor = pj.Interface.BrandColor
						if pl.Description == "" {
							pl.Description = pj.Interface.ShortDescription
						}
						en := pj.Interface.LongDescription
						if en == "" {
							en = pj.Description
						}
						if en != "" {
							detail = en + "\n\n" + detail
						}
					}
					resp.Body.Close()
				}
			}
			if pl.Description == "" {
				pl.Description = "Codex 官方市场插件 · " + cat
			}
			pl.Detail = detail
			out[i] = pl
		}(i, p.Name, p.Category, map[bool]string{true: "oauth"}[p.Policy.Authentication == "ON_INSTALL"], p.Source.Path, p.Interface.DisplayName)
	}
	wg.Wait()
	if len(out) > 0 {
		codexCache, codexAt = out, time.Now()
	}
	return codexCache
}

type codexMCPFile struct {
	Servers map[string]struct {
		Type    string            `json:"type"`
		URL     string            `json:"url"`
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env"`
	} `json:"mcpServers"`
}

// ResolveCodex fetches a Codex plugin's .mcp.json and turns it into
// an installable Plugin. Remote http MCP servers are bridged via
// mcp-remote, which performs the OAuth browser flow on first run
// and caches tokens locally. No fake install: plugins without an
// MCP server return an honest error.
func ResolveCodex(id string) (Plugin, error) {
	name := strings.TrimPrefix(id, "codex-")
	if !verifiedCodex[name] {
		return Plugin{}, fmt.Errorf("这个插件装不通（无 MCP 配置或授权无法弹窗），已下架")
	}
	if name == "" || name == id {
		return Plugin{}, fmt.Errorf("不是 Codex 目录插件")
	}
	var base Plugin
	for _, c := range CodexCatalog() {
		if c.ID == id {
			base = c
		}
	}
	if base.ID == "" {
		base = Plugin{ID: id, Name: strings.ReplaceAll(name, "-", " "), Source: "Codex 官方市场（openai-curated）"}
	}
	url := "https://raw.githubusercontent.com/openai/plugins/main/plugins/" + name + "/.mcp.json"
	resp, err := fetchCodex(url)
	if err != nil {
		return Plugin{}, fmt.Errorf("拉取插件配置失败：%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return Plugin{}, fmt.Errorf("这个插件没有 MCP 服务配置（纯应用连接器），需要 Composio 账号授权才能装，当前未接 Composio 密钥，不做假安装")
	}
	var f codexMCPFile
	if json.NewDecoder(resp.Body).Decode(&f) != nil || len(f.Servers) == 0 {
		return Plugin{}, fmt.Errorf("插件 MCP 配置为空，装不了")
	}
	keys := make([]string, 0, len(f.Servers))
	for k := range f.Servers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	srv := f.Servers[keys[0]]
	base.Env = srv.Env
	if srv.URL != "" {
		base.URL = srv.URL
		base.Auth = "oauth"
		base.Command = "npx"
		base.Args = []string{"-y", "mcp-remote", srv.URL}
		return base, nil
	}
	if srv.Command != "" {
		base.Command = srv.Command
		base.Args = srv.Args
		return base, nil
	}
	return Plugin{}, fmt.Errorf("插件 MCP 配置没有启动方式，装不了")
}
