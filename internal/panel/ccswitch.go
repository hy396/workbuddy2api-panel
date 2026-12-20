// Package panel 的 CC Switch 独立页面与接口实现（fork 私有文件）。
//
// 本文件把「官方 CC Switch」的所有 HTTP 层逻辑集中在一个独立文件里：
//   - 独立页面 /panel/ccswitch 与脚本 /panel/ccswitch.js（go:embed 内嵌，此处声明 embed）；
//   - 生成接口 GET /panel/api/ccswitch 与保存接口 POST /panel/api/ccswitch/save；
//   - 免鉴权白名单通过 init() 追加，不改上游 panel.go 的 publicPanelPaths；
//   - 路由集中在 ccSwitchRoutes()，上游 panel.go 只需加 1 行调用。
//
// 这样上游核心文件（index.go / panel.go / agentconfig.go）保持原样，git merge upstream 不冲突。
package panel

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/misakano7545/workbuddy2api-panel/internal/agentcfg"
)

//go:embed ccswitch.html
var ccSwitchHTML []byte

//go:embed ccswitch.js
var ccSwitchJS []byte

// init 把独立页与脚本加入免鉴权白名单（页面本身不含秘密，数据接口仍要 Bearer）。
// 用 init 追加而非改 panel.go 的白名单表，避免触碰上游文件。
func init() {
	publicPanelPaths["/panel/ccswitch"] = struct{}{}
	publicPanelPaths["/panel/ccswitch.js"] = struct{}{}
}

// ccSwitchRoutes 集中注册本模块全部路由，供上游 panel.go 的 routes() 一行调用。
func (p *Panel) ccSwitchRoutes() {
	p.mux.HandleFunc("GET /panel/ccswitch", p.ccSwitchPage)
	p.mux.HandleFunc("GET /panel/ccswitch.js", p.ccSwitchScript)
	p.mux.HandleFunc("GET /panel/api/ccswitch", p.ccSwitchGenerate)
	p.mux.HandleFunc("POST /panel/api/ccswitch/save", p.ccSwitchSave)
}

// ccSwitchPage 输出独立「官方 CC Switch」页（静态无秘密）。
func (p *Panel) ccSwitchPage(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(ccSwitchHTML)
}

// ccSwitchScript 输出独立页脚本（CSP 要求脚本外链，不能内联）。
func (p *Panel) ccSwitchScript(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w)
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(ccSwitchJS)
}

// ccSwitchLoadSaved 读取 config.json 里保存的「官方 CC Switch」模型映射（顶层 ccswitch 对象）。
//
// 配置结构体不含这个键（它属于面板偏好，不进 cmd/server 的 Config 结构体），所以直接读
// 原始 JSON；文件缺失、坏 JSON、非对象/非字符串一律当空，不报错。空字符串视为未设置。
func (p *Panel) ccSwitchLoadSaved() map[string]string {
	out := map[string]string{}
	if p.cfg.ConfigPath == "" {
		return out
	}
	raw, err := os.ReadFile(p.cfg.ConfigPath)
	if err != nil {
		return out
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return out
	}
	block, ok := doc["ccswitch"].(map[string]any)
	if !ok {
		return out
	}
	for _, key := range agentcfg.CCSwitchFieldNames() {
		if v, ok := block[key].(string); ok {
			if v = strings.TrimSpace(v); v != "" {
				out[key] = v
			}
		}
	}
	return out
}

// ccSwitchGenerate GET /panel/api/ccswitch?base_url=...
//
// 生成两条官方 CC Switch 深链与最终模型映射。base_url 缺省时从请求头推导（反代友好）。
func (p *Panel) ccSwitchGenerate(w http.ResponseWriter, r *http.Request) {
	res, err := agentcfg.GenerateCCSwitch(requestBaseURL(r), p.apiKey(), p.ccSwitchLoadSaved())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

// ccSwitchSave POST /panel/api/ccswitch/save
//
// 保存「官方 CC Switch」模型映射到 config.json 顶层 ccswitch 字段（重启不丢）。
// body：{"defaultModel":"…","sonnet":"…","opus":"…","haiku":"…","fable":"…","codex":"…"}
// 或 {"reset":true} 恢复默认（把 6 个字段写为空串，读取时视为未设置）。
// 只允许这 6 个键 + reset；值必须字符串、≤200 字节、不含换行；空串 = 清除该字段。
// 落盘走注入的 SaveConfig 闭包（深合并保留其它配置键、原子写 + .bak、热应用）。
func (p *Panel) ccSwitchSave(w http.ResponseWriter, r *http.Request) {
	if p.cfg.SaveConfig == nil {
		writeErr(w, http.StatusNotImplemented, "config api not available")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	body, ok := parsed.(map[string]any)
	if !ok || body == nil {
		writeErr(w, http.StatusBadRequest, "请求体必须是 JSON 对象")
		return
	}
	fields := agentcfg.CCSwitchFieldNames()
	reset, _ := body["reset"].(bool)
	patch := map[string]any{}
	if reset {
		// 注意：SaveConfig 是深合并，空对象不会删掉磁盘上已有的键；
		// 所以把 6 个字段都写成空串——ccSwitchLoadSaved 会忽略空串，等效于恢复默认。
		cleared := map[string]any{}
		for _, key := range fields {
			cleared[key] = ""
		}
		patch["ccswitch"] = cleared
	} else {
		next := map[string]any{}
		for key, rawVal := range body {
			if key == "reset" {
				continue
			}
			if !agentcfg.IsCCSwitchField(key) {
				writeErr(w, http.StatusBadRequest, "未知字段："+key)
				return
			}
			val, ok := rawVal.(string)
			if !ok {
				writeErr(w, http.StatusBadRequest, key+" 必须是字符串")
				return
			}
			val = strings.TrimSpace(val)
			if len(val) > 200 {
				writeErr(w, http.StatusBadRequest, key+" 过长（最多 200 字节）")
				return
			}
			if strings.ContainsAny(val, "\r\n") {
				writeErr(w, http.StatusBadRequest, key+" 不能包含换行")
				return
			}
			next[key] = val
		}
		patch["ccswitch"] = next
	}
	payload, err := json.Marshal(patch)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "encode config: "+err.Error())
		return
	}
	if _, err := p.cfg.SaveConfig(payload); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存失败："+err.Error())
		return
	}
	// 按落盘后的值重新解析出最终映射返回（与 GET 同口径，缺省回落内置默认）。
	res, err := agentcfg.GenerateCCSwitch(requestBaseURL(r), p.apiKey(), p.ccSwitchLoadSaved())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"result":           res,
		"restart_required": []string{},
	})
}
