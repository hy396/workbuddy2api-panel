// Package agentcfg 的 CC Switch 独立扩展文件。
//
// 本文件是 fork 私有的独立实现：把「官方 CC Switch」深链生成逻辑从上游 agentcfg.go
// 完全剥离出来，通过独立的导出入口 GenerateCCSwitch 提供服务。这样做有两个目的：
//  1. 上游 agentcfg.go 保持原样，git merge upstream 时不再产生冲突；
//  2. 绝不把 ccswitch 加回 knownClients——那正是"客户端接入页下拉框第 8 项找不到"的根源。
//
// 本文件复用上游 agentcfg.go 里的既有工具函数（normalizeBase / quote / maxModelLen /
// placeholderKey），不复制它们，从而上游修 bug 时自动跟进。
package agentcfg

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"

	"github.com/misakano7545/workbuddy2api-panel/internal/logfmt"
)

const ccswitchName = "WorkBuddy 号池"

// CCSwitchLink 一个非文件形态的接入入口（ccswitch:// 深链）。
type CCSwitchLink struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	App   string `json:"app"`
	URL   string `json:"url"`
}

// CCSwitchResult 是「官方 CC Switch」生成结果。
type CCSwitchResult struct {
	RootURL     string            `json:"root_url"`
	BaseURL     string            `json:"base_url"`
	KeyIncluded bool              `json:"key_included"`
	Links       []CCSwitchLink    `json:"links"`
	Selection   map[string]string `json:"selection"`
	Notes       []string          `json:"notes"`
}

// ccswitchFieldOrder 是「官方 CC Switch」模型映射的 6 个字段（config.json 的 ccswitch 对象、
// 接口入参、页面下拉框共用同一套键名与顺序）。
var ccswitchFieldOrder = []string{"defaultModel", "sonnet", "opus", "haiku", "fable", "codex"}

// ccswitchDefaults 是「官方 CC Switch」导入的内置默认映射：国服 + 国际服各两个免费模型。
var ccswitchDefaults = map[string]string{
	"defaultModel": "cn:deepseek-v4.1-flash",
	"sonnet":       "global:deepseek-v4.1-flash",
	"opus":         "cn:deepseek-v4.1-flash",
	"haiku":        "global:hy4flash-free",
	"fable":        "cn:hy4flash-free",
	"codex":        "cn:deepseek-v4.1-flash",
}

// CCSwitchFieldNames 返回「官方 CC Switch」模型映射的字段顺序副本。
func CCSwitchFieldNames() []string {
	return append([]string(nil), ccswitchFieldOrder...)
}

// IsCCSwitchField 判断键名是否是「官方 CC Switch」模型映射的合法字段。
func IsCCSwitchField(key string) bool {
	for _, k := range ccswitchFieldOrder {
		if k == key {
			return true
		}
	}
	return false
}

// GenerateCCSwitch 是「官方 CC Switch」的独立生成入口。
//   - baseURL：网关地址，带不带 /v1 都接受（复用上游 normalizeBase 归一）。
//   - apiKey：空 = 网关未启用鉴权，此时用占位符且 KeyIncluded=false。
//   - overrides：模型映射覆盖值，空值/缺键回落到内置默认。
func GenerateCCSwitch(baseURL, apiKey string, overrides map[string]string) (CCSwitchResult, error) {
	root, v1, err := normalizeBase(baseURL)
	if err != nil {
		return CCSwitchResult{}, err
	}
	sel, err := resolveCcSwitchSelection(overrides)
	if err != nil {
		return CCSwitchResult{}, err
	}

	keyIncluded := strings.TrimSpace(apiKey) != ""
	if !keyIncluded {
		apiKey = placeholderKey
	}

	links, err := ccswitchLinks(root, v1, apiKey, sel)
	if err != nil {
		return CCSwitchResult{}, err
	}

	var notes []string
	if !keyIncluded {
		notes = append(notes, "网关未启用鉴权（api_key 为空），任何 Bearer 值都会放行；链接里写的是占位符，可原样保留。")
	}

	return CCSwitchResult{
		RootURL:     root,
		BaseURL:     v1,
		KeyIncluded: keyIncluded,
		Links:       links,
		Selection:   sel,
		Notes:       notes,
	}, nil
}

// resolveCcSwitchSelection 合并默认映射与覆盖值：空值/缺键回落到内置默认。
func resolveCcSwitchSelection(overrides map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(ccswitchFieldOrder))
	for _, k := range ccswitchFieldOrder {
		v := strings.TrimSpace(overrides[k])
		if v == "" {
			v = ccswitchDefaults[k]
		}
		if strings.ContainsAny(v, "\r\n") {
			return nil, fmt.Errorf("%s 含换行，无法写入导入链接", k)
		}
		out[k] = logfmt.Truncate(v, maxModelLen)
	}
	return out, nil
}

// ccswitchLinks 生成 Claude Code 与 Codex 两条官方 CC Switch 导入深链：
//   - Claude Code：apiFormat=anthropic，endpoint 填根地址（不带 /v1，Claude Code 自己补 /v1/messages）
//   - Codex：apiFormat=openai_responses，endpoint 填 /v1 地址，configFormat=toml 带
//     wire_api=responses 与 model_catalog_url=<root>/codex/models
func ccswitchLinks(root, v1, key string, sel map[string]string) ([]CCSwitchLink, error) {
	claude, err := ccswitchImportURL(map[string]string{
		"resource":    "provider",
		"app":         "claude",
		"name":        ccswitchName,
		"endpoint":    root,
		"apiKey":      key,
		"apiFormat":   "anthropic",
		"model":       sel["defaultModel"],
		"sonnetModel": sel["sonnet"],
		"opusModel":   sel["opus"],
		"haikuModel":  sel["haiku"],
		"fableModel":  sel["fable"],
	})
	if err != nil {
		return nil, err
	}
	codexConfig := ccswitchCodexConfig(root, v1, sel["codex"])
	codex, err := ccswitchImportURL(map[string]string{
		"resource":     "provider",
		"app":          "codex",
		"name":         ccswitchName,
		"endpoint":     v1,
		"apiKey":       key,
		"apiFormat":    "openai_responses",
		"model":        sel["codex"],
		"configFormat": "toml",
		"config":       base64.StdEncoding.EncodeToString([]byte(codexConfig)),
	})
	if err != nil {
		return nil, err
	}
	return []CCSwitchLink{
		{ID: "claude", Label: "Claude Code", App: "claude", URL: claude},
		{ID: "codex", Label: "Codex", App: "codex", URL: codex},
	}, nil
}

// ccswitchCodexConfig 是随 Codex 深链携带的 config.toml 片段。
// model_catalog_url 指向网关的 Codex 原生模型目录 /codex/models（与 endpoint 同源）。
func ccswitchCodexConfig(root, v1, model string) string {
	var b strings.Builder
	b.WriteString("model_provider = \"custom\"\n")
	b.WriteString("model = " + quote(model) + "\n")
	b.WriteString("\n[model_providers.custom]\n")
	b.WriteString("name = " + quote(ccswitchName) + "\n")
	b.WriteString("base_url = " + quote(v1) + "\n")
	b.WriteString("wire_api = \"responses\"\n")
	b.WriteString("model_catalog_url = " + quote(root+"/codex/models") + "\n")
	return b.String()
}

// ccswitchImportURL 按 ccswitch://v1/import 协议拼装深链（参数做 URL 编码，空值跳过）。
func ccswitchImportURL(params map[string]string) (string, error) {
	u, err := url.Parse("ccswitch://v1/import")
	if err != nil {
		return "", err
	}
	q := url.Values{}
	for k, v := range params {
		if strings.TrimSpace(v) == "" {
			continue
		}
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}
