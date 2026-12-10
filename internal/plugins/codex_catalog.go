package plugins

import (
 "encoding/json"
 "net/http"
 "strings"
 "sync"
 "time"
)

// CodexCatalog mirrors the official Codex plugin marketplace
// (openai/plugins, openai-curated). Fetched live, cached 6h, so the
// directory follows upstream updates. Reference shape follows
// OpenMausBot's one-click marketplace (Apache-2.0): catalog browse,
// one-click install, OAuth-on-install noted honestly.
var (
 codexMu sync.Mutex
 codexCache []Plugin
 codexAt time.Time
)

type codexMarket struct {
 Plugins []struct{
  Name string `json:"name"`
  Category string `json:"category"`
  Policy struct{ Authentication string `json:"authentication"` } `json:"policy"`
 } `json:"plugins"`
}

func CodexCatalog() []Plugin {
 codexMu.Lock(); defer codexMu.Unlock()
 if len(codexCache)>0 && time.Since(codexAt)<6*time.Hour { return codexCache }
 client:=&http.Client{Timeout:8*time.Second}
 resp,err:=client.Get("https://raw.githubusercontent.com/openai/plugins/main/.agents/plugins/marketplace.json")
 if err!=nil { return codexCache }
 defer resp.Body.Close()
 var m codexMarket
 if json.NewDecoder(resp.Body).Decode(&m)!=nil { return codexCache }
 out:=[]Plugin{}
 for _,p:=range m.Plugins {
  name:=strings.ReplaceAll(p.Name,"-"," ")
  out=append(out,Plugin{ID:"codex-"+p.Name,Name:name,Description:"Codex 官方市场插件 · "+p.Category,Category:p.Category,Icon:"puzzle",Source:"Codex 官方市场（openai-curated）",Detail:"来自 Codex 官方插件目录，目录随上游更新。"+map[bool]string{true:"安装时需要登录授权（OAuth）。",false:""}[p.Policy.Authentication=="ON_INSTALL"],Tags:[]string{"Codex",p.Category}})
 }
 if len(out)>0 { codexCache,codexAt=out,time.Now() }
 return codexCache
}
