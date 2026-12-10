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

type codexMarket struct {
	Plugins []struct {
		Name     string `json:"name"`
		Category string `json:"category"`
		Policy   struct {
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
	out := []Plugin{}
	for _, p := range m.Plugins {
		auth := ""
		if p.Policy.Authentication == "ON_INSTALL" {
			auth = "oauth"
		}
		out = append(out, Plugin{ID: "codex-" + p.Name, Name: strings.ReplaceAll(p.Name, "-", " "), Description: "Codex 官方市场插件 · " + p.Category, Category: p.Category, Icon: "puzzle", Source: "Codex 官方市场（openai-curated）", Auth: auth, Detail: "来自 Codex 官方插件目录，目录随上游更新。点安装会拉取该插件的 MCP 配置：远程服务经 mcp-remote 桥接，首次运行打开浏览器授权（OAuth），授权后工具真可用；卸载真移除。", Tags: []string{"Codex", p.Category}})
	}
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
