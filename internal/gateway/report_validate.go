package gateway

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ASTACLE/MuseBridge/internal/activity"
)

// report_validate.go: report v2 quality gate (2026-12-13 feedback
// stream fix, phase 1). A report must read like a human sentence,
// ticking a step must name concrete actions, and finishing must
// carry a structured summary. Legacy reports (no v2 fields) may
// still start a task and heartbeat during the transition, but they
// get an explicit upgrade hint and cannot tick/finish until they
// send actions/summary — old sessions are not cut off mid-flight,
// lazy reporting is.

type reportAction struct {
	Verb   string `json:"verb"`
	Object string `json:"object"`
	Result string `json:"result,omitempty"`
}

// UnmarshalJSON accepts the legacy string form ("已读取 DESIGN.md")
// and the v2 object form ({verb, object, result}).
func (a *reportAction) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) == nil {
		s = strings.TrimSpace(s)
		if i := strings.IndexAny(s, " \t"); i > 0 {
			a.Verb, a.Object = s[:i], strings.TrimSpace(s[i+1:])
		} else {
			a.Verb, a.Object = s, ""
		}
		return nil
	}
	type plain reportAction
	return json.Unmarshal(data, (*plain)(a))
}

func (a reportAction) text() string {
	t := strings.TrimSpace(a.Verb + " " + a.Object)
	if r := strings.TrimSpace(a.Result); r != "" {
		t += "：" + r
	}
	return t
}

const reportV2Example = `{"report_version":2,"task_id":"t-1","narrative":"我正在把汇报闸门接进网关，因为偷懒的电报体汇报让反馈流看不懂在干什么","actions":[{"verb":"已修改","object":"internal/gateway/activity_handlers.go","result":"新增叙事与动作校验"}],"done_step":1,"current_step":2}`

const finishExample = `{"report_version":2,"task_id":"t-1","finish":true,"narrative":"我已经把这一阶段做完并部署好了，现在向你汇报结论和验证结果","actions":[{"verb":"已部署","object":"MuseBridge v0.4.22","result":"双处哈希一致，健康检查通过"}],"summary":{"conclusion":"汇报闸门已上线，偷懒汇报会被打回","evidence":["空动作打钩实测被拒 400","go test ./... 全过"],"files":["internal/gateway/report_validate.go"]}}`

// narrativeVerbs: a human sentence about work in progress contains
// at least one of these; a noun pile ("阶段1 闸门 actions") has none.
var narrativeVerbs = []string{
	"正在", "已经", "先", "再", "把", "给", "让", "为了", "因为", "所以",
	"检查", "修改", "修复", "验证", "部署", "读取", "写入", "运行", "测试",
	"确认", "处理", "解决", "完成", "开始", "继续", "等待", "需要", "发现",
	"查", "改", "修", "看", "做", "写", "跑", "测", "部署", "汇报", "接续",
	"了", "过", "好", "完",
}

func normalizeText(s string) string {
	r := strings.NewReplacer(" ", "", "\t", "", "　", "", "：", "", ":", "", "，", "", ",", "", "。", "", "·", "", "-", "", "_", "", "/", "")
	return strings.ToLower(r.Replace(strings.TrimSpace(s)))
}

func bigramSet(s string) map[string]bool {
	runes := []rune(normalizeText(s))
	out := map[string]bool{}
	for i := 0; i+1 < len(runes); i++ {
		out[string(runes[i:i+2])] = true
	}
	return out
}

// overlapRatio is Jaccard similarity over CJK bigrams.
func overlapRatio(a, b string) float64 {
	sa, sb := bigramSet(a), bigramSet(b)
	if len(sa) == 0 || len(sb) == 0 {
		return 0
	}
	inter := 0
	for k := range sa {
		if sb[k] {
			inter++
		}
	}
	union := len(sa) + len(sb) - inter
	return float64(inter) / float64(union)
}

// validateNarrative checks one human sentence against the step
// titles it must not merely repeat. Returns "" when acceptable.
func validateNarrative(narrative string, titles []string) string {
	n := strings.TrimSpace(narrative)
	if len([]rune(n)) < 14 {
		return fmt.Sprintf("叙事太短：narrative 要用一句人话说清正在做什么、为什么（至少 14 个字），不要电报体。改法示例：%s", reportV2Example)
	}
	if !hasCJK(n) {
		return "叙事必须用中文写一句人话（可夹英文术语）：正在做什么、为什么。改法示例：" + reportV2Example
	}
	hasVerb := false
	for _, v := range narrativeVerbs {
		if strings.Contains(n, v) {
			hasVerb = true
			break
		}
	}
	if !hasVerb {
		return "叙事像电报体名词堆叠：要用一句完整的人话，带动作和原因（正在…因为…）。改法示例：" + reportV2Example
	}
	for _, title := range titles {
		if strings.TrimSpace(title) == "" {
			continue
		}
		if normalizeText(n) == normalizeText(title) || overlapRatio(n, title) > 0.65 {
			return fmt.Sprintf("叙事不能复读步骤标题「%s」：说清这一步具体在做什么、为什么。改法示例：%s", title, reportV2Example)
		}
	}
	return ""
}

// validateReportV2 enforces the gate. current is the existing task
// (nil when starting). Returns (errorText, upgradeHint).
func validateReportV2(req *reportRequest, current *activity.Task) (string, string) {
	isWaiting := req.Waiting != nil && *req.Waiting || req.Status == "waiting"
	if isWaiting {
		return "", "" // waiting reports keep their own shape
	}
	tick := req.DoneStep > 0 || req.Finish
	if current != nil && req.CurrentStep > current.CurrentStep && current.CurrentStep > 0 {
		tick = true
	}
	v2 := req.ReportVersion >= 2 || req.Narrative != "" || len(req.Actions) > 0 || req.Summary != nil
	titles := append([]string{}, req.Plan...)
	if current != nil {
		for _, st := range current.Plan {
			titles = append(titles, st.Title)
		}
	}
	if req.Doing != "" {
		titles = append(titles, req.Doing)
	}
	// Narrative: strict whenever supplied; required for tick/finish
	// and for v2 reports. Legacy start/heartbeat may omit it but
	// then doing+purpose must at least form a sentence.
	if strings.TrimSpace(req.Narrative) != "" {
		if msg := validateNarrative(req.Narrative, titles); msg != "" {
			return msg, ""
		}
	} else if v2 || tick {
		return "缺 narrative：汇报要用一句人话说清正在做什么、为什么。改法示例：" + reportV2Example, ""
	}
	// Actions: structured, each with verb+object; tick/finish need ≥1.
	for _, a := range req.Actions {
		if strings.TrimSpace(a.Verb) == "" || strings.TrimSpace(a.Object) == "" {
			return `actions 每条要写清动词和对象，例如 {"verb":"已修改","object":"internal/gateway/activity_handlers.go","result":"新增校验"}，不要只写一个词。改法示例：` + reportV2Example, ""
		}
	}
	if tick && len(req.Actions) == 0 {
		return "打钩/换步骤/完成必须带 actions：列出这一步具体做了什么（动词+对象+结果），空 actions 不打钩。改法示例：" + reportV2Example, ""
	}
	if req.Finish {
		if req.Summary == nil {
			return "完成必须带 summary 小结（结论+验证证据+改动文件清单）。改法示例：" + finishExample, ""
		}
		if len([]rune(strings.TrimSpace(req.Summary.Conclusion))) < 8 {
			return "summary.conclusion 太短：用一句话说清结论。改法示例：" + finishExample, ""
		}
		evidence := 0
		for _, e := range req.Summary.Evidence {
			if strings.TrimSpace(e) != "" {
				evidence++
			}
		}
		if evidence == 0 {
			return "summary.evidence 不能为空：至少一条真实验证证据（测试结果/实测现象）。改法示例：" + finishExample, ""
		}
		if req.Summary.Files == nil {
			return "summary.files 必须给出改动文件清单（没改文件就给空数组 []）。改法示例：" + finishExample, ""
		}
	}
	if !v2 {
		return "", "汇报格式已升级：下次请带 report_version:2、narrative（一句人话：正在做什么+为什么）和 actions（[{verb,object,result}]）；打钩/完成没有 actions/summary 会被打回。示例：" + reportV2Example
	}
	return "", ""
}

// reportText is what the stream shows as narration: the v2 human
// sentence when present, else the legacy doing line.
func reportText(req *reportRequest) string {
	if n := strings.TrimSpace(req.Narrative); n != "" {
		return n
	}
	return req.Doing
}
