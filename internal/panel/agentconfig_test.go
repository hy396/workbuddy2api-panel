package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newAgentConfigPanel 启用鉴权（空密钥 = 不鉴权，测不了 401）。
func newAgentConfigPanel() *Panel {
	return New(Config{Version: "test", APIKey: "ac-test-key"})
}

func agentConfigGet(t *testing.T, p *Panel, target string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", target, nil)
	for k, v := range header {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	if _, ok := header["Authorization"]; !ok {
		req.Header.Set("Authorization", "Bearer ac-test-key")
	}
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	return rec
}

func decodeAgentConfig(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是 JSON：%v\n%s", err, rec.Body.String())
	}
	return body
}

func TestAgentConfigListsClients(t *testing.T) {
	rec := agentConfigGet(t, newAgentConfigPanel(), "/panel/api/agent_config", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d，body = %s", rec.Code, rec.Body.String())
	}
	body := decodeAgentConfig(t, rec)
	clients, _ := body["clients"].([]any)
	if len(clients) != 8 {
		t.Fatalf("clients = %v", body["clients"])
	}
	if !strings.Contains(rec.Body.String(), "claude-code") {
		t.Errorf("缺 claude-code：%s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"ccswitch"`) {
		t.Errorf("缺 ccswitch：%s", rec.Body.String())
	}
}

func TestAgentConfigGeneratesWithKey(t *testing.T) {
	rec := agentConfigGet(t, newAgentConfigPanel(),
		"/panel/api/agent_config?client=codex&base_url=https://gw.example.com", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d，body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q，want no-store", got)
	}
	body := decodeAgentConfig(t, rec)
	res, _ := body["result"].(map[string]any)
	if res == nil {
		t.Fatalf("缺 result：%v", body)
	}
	if res["base_url"] != "https://gw.example.com/v1" {
		t.Errorf("base_url = %v", res["base_url"])
	}
	if !strings.Contains(rec.Body.String(), "ac-test-key") {
		t.Errorf("片段里应带当前 api_key：%s", rec.Body.String())
	}
}

func TestAgentConfigDerivesBaseFromRequest(t *testing.T) {
	// 未显式给 base_url：按 Host 推导，反代的 X-Forwarded-Proto 优先于 TLS 判定。
	rec := agentConfigGet(t, newAgentConfigPanel(),
		"/panel/api/agent_config?client=claude-code",
		map[string]string{"X-Forwarded-Proto": "https", "Host": "panel.example.com"})
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d，body = %s", rec.Code, rec.Body.String())
	}
	body := decodeAgentConfig(t, rec)
	res, _ := body["result"].(map[string]any)
	if res == nil {
		t.Fatalf("缺 result：%v", body)
	}
	if res["root_url"] != "https://panel.example.com" {
		t.Errorf("root_url = %v", res["root_url"])
	}
}

func TestAgentConfigBadClient(t *testing.T) {
	rec := agentConfigGet(t, newAgentConfigPanel(),
		"/panel/api/agent_config?client=nope&base_url=https://gw.example.com", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code = %d，want 400；body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "未知客户端") {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func TestAgentConfigRequiresAuth(t *testing.T) {
	p := newAgentConfigPanel()
	req := httptest.NewRequest("GET", "/panel/api/agent_config?client=codex", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("code = %d，want 401", rec.Code)
	}
}

func TestRequestBaseURL(t *testing.T) {
	cases := []struct {
		name   string
		target string
		header map[string]string
		want   string
	}{
		{"http 默认", "http://panel.local/panel/api/agent_config", nil, "http://panel.local"},
		{"反代 https 多级", "http://panel.local/panel/api/agent_config",
			map[string]string{"X-Forwarded-Proto": "https, http"}, "https://panel.local"},
		{"非法 proto 忽略", "http://panel.local/panel/api/agent_config",
			map[string]string{"X-Forwarded-Proto": "javascript"}, "http://panel.local"},
		{"Host 头兜底", "http://panel.local/panel/api/agent_config",
			map[string]string{"X-Forwarded-Host": "a.example.com, b.example.com"}, "http://a.example.com"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("GET", tc.target, nil)
		for k, v := range tc.header {
			req.Header.Set(k, v)
		}
		if tc.name == "Host 头兜底" {
			req.Host = ""
		}
		if got := requestBaseURL(req); got != tc.want {
			t.Errorf("%s: got %q，want %q", tc.name, got, tc.want)
		}
	}
}

// mergeCcSwitchTestMaps 模拟 cmd/server 的 mergeConfigMaps 深合并（保留未知键）。
func mergeCcSwitchTestMaps(cur, incoming map[string]any) map[string]any {
	for k, v := range incoming {
		if inMap, ok := v.(map[string]any); ok {
			if curMap, ok := cur[k].(map[string]any); ok {
				cur[k] = mergeCcSwitchTestMaps(curMap, inMap)
				continue
			}
		}
		cur[k] = v
	}
	return cur
}

// newCcSwitchPanel 造一个带 config.json 与 SaveConfig 闭包的面板（落盘走真实文件）。
func newCcSwitchPanel(t *testing.T) (*Panel, string) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	initial := `{"listen":"127.0.0.1:7863","api_key":"ac-test-key","models":{"hidden":["keep-me"]}}`
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	p := New(Config{
		Version:    "test",
		APIKey:     "ac-test-key",
		ConfigPath: cfgPath,
		SaveConfig: func(raw []byte) ([]string, error) {
			oldRaw, err := os.ReadFile(cfgPath)
			if err != nil {
				return nil, err
			}
			var cur, incoming map[string]any
			if err := json.Unmarshal(oldRaw, &cur); err != nil {
				return nil, err
			}
			if err := json.Unmarshal(raw, &incoming); err != nil {
				return nil, err
			}
			merged := mergeCcSwitchTestMaps(cur, incoming)
			out, err := json.MarshalIndent(merged, "", "  ")
			if err != nil {
				return nil, err
			}
			return nil, os.WriteFile(cfgPath, out, 0o600)
		},
	})
	return p, cfgPath
}

func agentConfigPost(t *testing.T, p *Panel, target, body string, withAuth bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if withAuth {
		req.Header.Set("Authorization", "Bearer ac-test-key")
	}
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	return rec
}

func agentConfigSelection(t *testing.T, rec *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	body := decodeAgentConfig(t, rec)
	res, _ := body["result"].(map[string]any)
	if res == nil {
		t.Fatalf("缺 result：%v", body)
	}
	raw, _ := res["selection"].(map[string]any)
	out := map[string]string{}
	for k, v := range raw {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

func TestAgentConfigCcSwitchSavedAndQueryOverride(t *testing.T) {
	p, cfgPath := newCcSwitchPanel(t)
	// 磁盘上保存了部分字段（另一个字段为空串 = 未设置，应回落默认）
	saved := `{"listen":"127.0.0.1:7863","api_key":"ac-test-key","ccswitch":{"sonnet":"global:custom-sonnet","haiku":"","opus":"cn:custom-opus"}}`
	if err := os.WriteFile(cfgPath, []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := agentConfigGet(t, p, "/panel/api/agent_config?client=ccswitch&base_url=http://127.0.0.1:7863", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d，body = %s", rec.Code, rec.Body.String())
	}
	sel := agentConfigSelection(t, rec)
	if sel["sonnet"] != "global:custom-sonnet" {
		t.Errorf("已保存的 sonnet 未生效：%q", sel["sonnet"])
	}
	if sel["opus"] != "cn:custom-opus" {
		t.Errorf("已保存的 opus 未生效：%q", sel["opus"])
	}
	if sel["haiku"] != "global:hy4flash-free" {
		t.Errorf("空串应回落默认：%q", sel["haiku"])
	}
	if sel["defaultModel"] != "cn:deepseek-v4.1-flash" || sel["codex"] != "cn:deepseek-v4.1-flash" {
		t.Errorf("未保存字段应回落默认：%+v", sel)
	}
	if !strings.Contains(rec.Body.String(), "ccswitch://v1/import") {
		t.Errorf("应返回 ccswitch 深链：%s", rec.Body.String())
	}

	// query 覆盖优先级最高
	rec2 := agentConfigGet(t, p, "/panel/api/agent_config?client=ccswitch&base_url=http://127.0.0.1:7863&sonnet=global:query-sonnet&haiku=cn:query-haiku", nil)
	sel2 := agentConfigSelection(t, rec2)
	if sel2["sonnet"] != "global:query-sonnet" || sel2["haiku"] != "cn:query-haiku" {
		t.Errorf("query 覆盖未生效：%+v", sel2)
	}
	if sel2["opus"] != "cn:custom-opus" {
		t.Errorf("未覆盖字段应沿用已保存值：%q", sel2["opus"])
	}
}

func TestAgentConfigCcSwitchSavePersistAndReset(t *testing.T) {
	p, cfgPath := newCcSwitchPanel(t)
	payload := `{"defaultModel":"cn:a","sonnet":"global:b","opus":"cn:c","haiku":"global:d","fable":"cn:e","codex":"global:f"}`
	rec := agentConfigPost(t, p, "/panel/api/agent_config/ccswitch", payload, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("保存 code = %d，body = %s", rec.Code, rec.Body.String())
	}
	body := decodeAgentConfig(t, rec)
	sel, _ := body["selection"].(map[string]any)
	if sel["sonnet"] != "global:b" || sel["codex"] != "global:f" {
		t.Errorf("保存返回的 selection 不对：%v", sel)
	}
	// 落盘校验：ccswitch 写入且其它顶层键保留
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var disk map[string]any
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatal(err)
	}
	block, _ := disk["ccswitch"].(map[string]any)
	if block["sonnet"] != "global:b" || block["haiku"] != "global:d" {
		t.Errorf("config.json ccswitch 未落盘：%s", raw)
	}
	if disk["listen"] != "127.0.0.1:7863" {
		t.Errorf("其它配置键被破坏：%s", raw)
	}
	if models, _ := disk["models"].(map[string]any); models == nil || models["hidden"] == nil {
		t.Errorf("嵌套配置键被破坏：%s", raw)
	}

	// 再次 GET（模拟重启后）：拿到保存值
	rec2 := agentConfigGet(t, p, "/panel/api/agent_config?client=ccswitch&base_url=http://127.0.0.1:7863", nil)
	sel2 := agentConfigSelection(t, rec2)
	if sel2["sonnet"] != "global:b" || sel2["fable"] != "cn:e" {
		t.Errorf("GET 未读回保存值：%+v", sel2)
	}

	// reset：回到内置默认
	rec3 := agentConfigPost(t, p, "/panel/api/agent_config/ccswitch", `{"reset":true}`, true)
	if rec3.Code != http.StatusOK {
		t.Fatalf("reset code = %d，body = %s", rec3.Code, rec3.Body.String())
	}
	resetSel := agentConfigSelection(t, agentConfigGet(t, p, "/panel/api/agent_config?client=ccswitch&base_url=http://127.0.0.1:7863", nil))
	if resetSel["sonnet"] != "global:deepseek-v4.1-flash" || resetSel["codex"] != "cn:deepseek-v4.1-flash" {
		t.Errorf("reset 后应回到默认：%+v", resetSel)
	}
}

func TestAgentConfigCcSwitchSaveValidation(t *testing.T) {
	p, _ := newCcSwitchPanel(t)
	cases := []struct {
		name string
		body string
		want int
		msg  string
	}{
		{"未知字段", `{"sonnet":"x","evil":"y"}`, http.StatusBadRequest, "未知字段"},
		{"非字符串", `{"sonnet":123}`, http.StatusBadRequest, "必须是字符串"},
		{"换行", "{\"sonnet\":\"a\\nb\"}", http.StatusBadRequest, "换行"},
		{"过长", `{"sonnet":"` + strings.Repeat("m", 201) + `"}`, http.StatusBadRequest, "过长"},
		{"非法 JSON", `{`, http.StatusBadRequest, "invalid JSON"},
		{"非对象", `[]`, http.StatusBadRequest, "JSON 对象"},
	}
	for _, tc := range cases {
		rec := agentConfigPost(t, p, "/panel/api/agent_config/ccswitch", tc.body, true)
		if rec.Code != tc.want {
			t.Errorf("%s: code = %d，want %d；body = %s", tc.name, rec.Code, tc.want, rec.Body.String())
			continue
		}
		if !strings.Contains(rec.Body.String(), tc.msg) {
			t.Errorf("%s: body = %s，want 含 %q", tc.name, rec.Body.String(), tc.msg)
		}
	}

	// 未鉴权 → 401
	if rec := agentConfigPost(t, p, "/panel/api/agent_config/ccswitch", `{"reset":true}`, false); rec.Code != http.StatusUnauthorized {
		t.Errorf("未鉴权 code = %d，want 401", rec.Code)
	}
	// SaveConfig 未注入 → 501
	if rec := agentConfigPost(t, newAgentConfigPanel(), "/panel/api/agent_config/ccswitch", `{"reset":true}`, true); rec.Code != http.StatusNotImplemented {
		t.Errorf("无 SaveConfig code = %d，want 501", rec.Code)
	}
}
