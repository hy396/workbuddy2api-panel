package agentcfg

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
)

// parseCCLink 解析 ccswitch://v1/import?... 深链的查询参数。
func parseCCLink(t *testing.T, raw string) url.Values {
	t.Helper()
	if !strings.HasPrefix(raw, "ccswitch://v1/import?") {
		t.Fatalf("不是 ccswitch 深链：%s", raw)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("解析深链失败：%v", err)
	}
	return u.Query()
}

func TestGenerateCCSwitchDefaults(t *testing.T) {
	res, err := GenerateCCSwitch("http://127.0.0.1:7863", "sk-test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Links) != 2 {
		t.Fatalf("期望 2 条深链，实际 %d", len(res.Links))
	}
	if res.RootURL != "http://127.0.0.1:7863" || res.BaseURL != "http://127.0.0.1:7863/v1" {
		t.Fatalf("地址归一错误：root=%s v1=%s", res.RootURL, res.BaseURL)
	}
	if !res.KeyIncluded {
		t.Fatal("有 key 时 KeyIncluded 应为 true")
	}
	// 6 个默认映射都在。
	want := map[string]string{
		"defaultModel": "cn:deepseek-v4.1-flash",
		"sonnet":       "global:deepseek-v4.1-flash",
		"opus":         "cn:deepseek-v4.1-flash",
		"haiku":        "global:hy4flash-free",
		"fable":        "cn:hy4flash-free",
		"codex":        "cn:deepseek-v4.1-flash",
	}
	for k, v := range want {
		if res.Selection[k] != v {
			t.Errorf("selection[%s]=%q，期望 %q", k, res.Selection[k], v)
		}
	}

	claude := parseCCLink(t, res.Links[0].URL)
	if claude.Get("app") != "claude" || claude.Get("apiFormat") != "anthropic" {
		t.Fatalf("claude 参数错误：%v", claude)
	}
	if claude.Get("endpoint") != "http://127.0.0.1:7863" {
		t.Fatalf("claude endpoint 应是根地址：%s", claude.Get("endpoint"))
	}
	if claude.Get("apiKey") != "sk-test" {
		t.Fatalf("claude apiKey 错误：%s", claude.Get("apiKey"))
	}
	if claude.Get("sonnetModel") != "global:deepseek-v4.1-flash" {
		t.Fatalf("claude sonnetModel 错误：%s", claude.Get("sonnetModel"))
	}

	codex := parseCCLink(t, res.Links[1].URL)
	if codex.Get("app") != "codex" || codex.Get("apiFormat") != "openai_responses" {
		t.Fatalf("codex 参数错误：%v", codex)
	}
	if codex.Get("endpoint") != "http://127.0.0.1:7863/v1" {
		t.Fatalf("codex endpoint 应是 /v1：%s", codex.Get("endpoint"))
	}
	rawCfg, err := base64.StdEncoding.DecodeString(codex.Get("config"))
	if err != nil {
		t.Fatalf("config 不是合法 base64：%v", err)
	}
	cfg := string(rawCfg)
	for _, frag := range []string{`wire_api = "responses"`, `base_url = "http://127.0.0.1:7863/v1"`, `model_catalog_url = "http://127.0.0.1:7863/codex/models"`} {
		if !strings.Contains(cfg, frag) {
			t.Errorf("codex config 缺 %q：\n%s", frag, cfg)
		}
	}
}

func TestGenerateCCSwitchOverrides(t *testing.T) {
	res, err := GenerateCCSwitch("http://127.0.0.1:7863/v1", "sk-test", map[string]string{
		"sonnet": "global:gpt-6-luna",
		"opus":   "", // 空值回落默认
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Selection["sonnet"] != "global:gpt-6-luna" {
		t.Fatalf("覆盖未生效：%s", res.Selection["sonnet"])
	}
	if res.Selection["opus"] != "cn:deepseek-v4.1-flash" {
		t.Fatalf("空值应回落默认：%s", res.Selection["opus"])
	}
	// 带 /v1 输入也应归一，不重复。
	if res.BaseURL != "http://127.0.0.1:7863/v1" {
		t.Fatalf("/v1 输入归一错误：%s", res.BaseURL)
	}
}

func TestGenerateCCSwitchNoKeyPlaceholderAndNewline(t *testing.T) {
	res, err := GenerateCCSwitch("http://127.0.0.1:7863", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.KeyIncluded {
		t.Fatal("空 key 时 KeyIncluded 应为 false")
	}
	if len(res.Notes) == 0 {
		t.Fatal("空 key 应给出提示 note")
	}
	claude := parseCCLink(t, res.Links[0].URL)
	if !strings.Contains(claude.Get("apiKey"), "sk-") {
		t.Fatalf("空 key 应用占位符：%s", claude.Get("apiKey"))
	}

	// 覆盖值含换行必须报错（无法写进深链）。
	if _, err := GenerateCCSwitch("http://127.0.0.1:7863", "sk-test", map[string]string{
		"sonnet": "bad\nmodel",
	}); err == nil {
		t.Fatal("含换行的模型应报错")
	}
}

func TestCCSwitchFieldNamesAndCheck(t *testing.T) {
	names := CCSwitchFieldNames()
	if len(names) != 6 {
		t.Fatalf("期望 6 字段，实际 %d", len(names))
	}
	if !IsCCSwitchField("sonnet") || IsCCSwitchField("evil") {
		t.Fatal("字段校验错误")
	}
	// 返回副本，改动不影响内部。
	names[0] = "tampered"
	if CCSwitchFieldNames()[0] == "tampered" {
		t.Fatal("CCSwitchFieldNames 应返回副本")
	}
}
