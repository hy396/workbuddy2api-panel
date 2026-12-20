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

// mergeCCDeep 模拟 SaveConfig 的深合并（保留未知键）。
func mergeCCDeep(cur, incoming map[string]any) map[string]any {
	for k, v := range incoming {
		if inMap, ok := v.(map[string]any); ok {
			if curMap, ok := cur[k].(map[string]any); ok {
				cur[k] = mergeCCDeep(curMap, inMap)
				continue
			}
		}
		cur[k] = v
	}
	return cur
}

// newCCPanel 造一个带 config.json 与 SaveConfig 闭包的面板（落盘走真实文件）。
func newCCPanel(t *testing.T) (*Panel, string) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	initial := `{"listen":"127.0.0.1:7863","api_key":"cc-test-key","auth_dir":"./auths","models":{"hidden":["keep-me"]}}`
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	p := New(Config{
		Version:    "test",
		APIKey:     "cc-test-key",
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
			merged := mergeCCDeep(cur, incoming)
			out, err := json.MarshalIndent(merged, "", "  ")
			if err != nil {
				return nil, err
			}
			return nil, os.WriteFile(cfgPath, out, 0o600)
		},
	})
	return p, cfgPath
}

func ccReq(t *testing.T, p *Panel, method, target, body string, withAuth bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if withAuth {
		req.Header.Set("Authorization", "Bearer cc-test-key")
	}
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	return rec
}

func TestCCSwitchPagesPublicAndAPINeedsAuth(t *testing.T) {
	p, _ := newCCPanel(t)
	// 独立页与脚本免鉴权（浏览器直接打开不带 Bearer）。
	for _, path := range []string{"/panel/ccswitch", "/panel/ccswitch.js"} {
		rec := ccReq(t, p, "GET", path, "", false)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 免鉴权应 200，实际 %d", path, rec.Code)
		}
	}
	if !strings.Contains(ccReq(t, p, "GET", "/panel/ccswitch", "", false).Body.String(), "ccswitch.js") {
		t.Fatal("页面应引用 ccswitch.js")
	}
	// 生成接口需要鉴权。
	if rec := ccReq(t, p, "GET", "/panel/api/ccswitch", "", false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("无 key 的生成接口应 401，实际 %d", rec.Code)
	}
}

func TestCCSwitchGenerate(t *testing.T) {
	p, _ := newCCPanel(t)
	rec := ccReq(t, p, "GET", "/panel/api/ccswitch?base_url=http://127.0.0.1:7863", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("生成接口应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var body struct {
		OK     bool `json:"ok"`
		Result struct {
			Links []struct {
				URL string `json:"url"`
			} `json:"links"`
			Selection map[string]string `json:"selection"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.OK || len(body.Result.Links) != 2 || len(body.Result.Selection) != 6 {
		t.Fatalf("生成结果异常：%+v", body)
	}
	if !strings.HasPrefix(body.Result.Links[0].URL, "ccswitch://v1/import?") {
		t.Fatalf("深链格式错误：%s", body.Result.Links[0].URL)
	}
}

func TestCCSwitchSavePersistAndReset(t *testing.T) {
	p, cfgPath := newCCPanel(t)
	// 保存一个覆盖值。
	rec := ccReq(t, p, "POST", "/panel/api/ccswitch/save", `{"sonnet":"global:gpt-6-luna"}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("保存应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	// 落盘后 config.json 顶层 ccswitch.sonnet 更新，且 auth_dir 等其它键不变。
	raw, _ := os.ReadFile(cfgPath)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	cc, _ := doc["ccswitch"].(map[string]any)
	if cc["sonnet"] != "global:gpt-6-luna" {
		t.Fatalf("sonnet 未落盘：%v", cc)
	}
	if doc["auth_dir"] != "./auths" {
		t.Fatalf("auth_dir 被误改：%v", doc["auth_dir"])
	}
	// 读回应是覆盖值。
	rec = ccReq(t, p, "GET", "/panel/api/ccswitch?base_url=http://127.0.0.1:7863", "", true)
	if !strings.Contains(rec.Body.String(), "global:gpt-6-luna") {
		t.Fatalf("读回未含覆盖值：%s", rec.Body.String())
	}
	// reset 恢复默认。
	rec = ccReq(t, p, "POST", "/panel/api/ccswitch/save", `{"reset":true}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset 应 200，实际 %d", rec.Code)
	}
	rec = ccReq(t, p, "GET", "/panel/api/ccswitch?base_url=http://127.0.0.1:7863", "", true)
	if !strings.Contains(rec.Body.String(), "global:deepseek-v4.1-flash") {
		t.Fatalf("reset 后应回默认值：%s", rec.Body.String())
	}
}

func TestCCSwitchSaveValidation(t *testing.T) {
	p, _ := newCCPanel(t)
	cases := []string{
		`{"evil":"x"}`,      // 未知字段
		`{"sonnet":123}`,    // 非字符串
		`{"sonnet":"a\nb"}`, // 含换行
		`[1,2,3]`,           // 非对象
	}
	for _, body := range cases {
		rec := ccReq(t, p, "POST", "/panel/api/ccswitch/save", body, true)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("body=%s 应 400，实际 %d：%s", body, rec.Code, rec.Body.String())
		}
	}
}

func TestCCSwitchFrontendWiring(t *testing.T) {
	html, err := os.ReadFile("ccswitch.html")
	if err != nil {
		t.Fatal(err)
	}
	js, err := os.ReadFile("ccswitch.js")
	if err != nil {
		t.Fatal(err)
	}
	h, j := string(html), string(js)
	for _, frag := range []string{"src=\"/panel/ccswitch.js\"", "id=\"ccOut\"", "id=\"keyVeil\"", "id=\"toasts\""} {
		if !strings.Contains(h, frag) {
			t.Errorf("html 缺 %q", frag)
		}
	}
	for _, frag := range []string{"api('ccswitch')", "ccswitch/save", "data-cc-field", "btnCcReset", "function esc", "function toast", "function copyText"} {
		if !strings.Contains(j, frag) {
			t.Errorf("js 缺 %q", frag)
		}
	}
}
