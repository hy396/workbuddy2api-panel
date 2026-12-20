// agentconfig.go 「客户端接入」页的后端：把本网关渲染成各客户端可粘贴的片段。
//
// 只生成文本，不写盘：面板可能在容器/远端，服务端碰不到用户机器的
// ~/.claude、~/.codex；让请求参数决定写哪个路径则等于开放任意文件写入。
// 详见 internal/agentcfg 的包注释。
package panel

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/misakano7545/workbuddy2api-panel/internal/agentcfg"
)

// agentConfig GET /panel/api/agent_config
//
// 无 client 参数时只回客户端清单（前端下拉用）；带了 client 就生成片段。
// base_url 留空时按本次请求推导（反代后需要正确传 X-Forwarded-Proto/Host）。
// client=ccswitch 时还会合并「config.json 里保存的模型映射」与本次 query 覆盖值
// （query 参数名同字段名：defaultModel/sonnet/opus/haiku/fable/codex）。
func (p *Panel) agentConfig(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	client := strings.TrimSpace(q.Get("client"))
	if client == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"clients": agentcfg.Clients(),
		})
		return
	}
	base := strings.TrimSpace(q.Get("base_url"))
	if base == "" {
		base = requestBaseURL(r)
	}
	req := agentcfg.Request{
		Client:  client,
		BaseURL: base,
		APIKey:  p.apiKey(),
		Model:   q.Get("model"),
	}
	if raw := q.Get("models"); raw != "" {
		req.Models = strings.Split(raw, ",")
	}
	if client == agentcfg.CCSwitchClientID {
		sel := p.ccswitchSaved()
		for _, key := range agentcfg.CCSwitchFieldNames() {
			if v := strings.TrimSpace(q.Get(key)); v != "" {
				sel[key] = v
			}
		}
		req.CCSwitch = sel
	}
	res, err := agentcfg.Generate(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// 片段里可能带真实 api_key：禁止任何中间层缓存这份响应。
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

// ccswitchSaved 读取 config.json 里保存的「官方 CC Switch」模型映射（顶层 ccswitch 对象）。
//
// 配置结构体不含这个键（它属于面板偏好，不进 cmd/server 的 Config 结构体），所以直接读
// 原始 JSON；文件缺失、坏 JSON、非对象/非字符串一律当空，不报错。空字符串视为未设置。
func (p *Panel) ccswitchSaved() map[string]string {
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

// agentConfigSaveCcSwitch POST /panel/api/agent_config/ccswitch
//
// 保存「官方 CC Switch」模型映射到 config.json 顶层 ccswitch 字段（重启不丢）。
// body：{"defaultModel":"…","sonnet":"…","opus":"…","haiku":"…","fable":"…","codex":"…"}
// 或 {"reset":true} 恢复默认（把 6 个字段写为空串，读取时视为未设置）。
// 只允许这 6 个键 + reset；值必须字符串、≤200 字节、不含换行；空串 = 清除该字段。
// 落盘走注入的 SaveConfig 闭包（深合并保留其它配置键、原子写 + .bak、热应用）。
func (p *Panel) agentConfigSaveCcSwitch(w http.ResponseWriter, r *http.Request) {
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
		// 所以把 6 个字段都写成空串——ccswitchSaved 会忽略空串，等效于恢复默认。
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
	res, err := agentcfg.Generate(agentcfg.Request{
		Client:   agentcfg.CCSwitchClientID,
		BaseURL:  requestBaseURL(r),
		APIKey:   p.apiKey(),
		CCSwitch: p.ccswitchSaved(),
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"selection":        res.Selection,
		"restart_required": []string{},
	})
}

// requestBaseURL 用本次请求推导对外地址。
//
// 只信任 Host 与反代显式设置的头；这两个值只影响「展示给用户粘贴的地址」，
// 不参与鉴权与路由判定，所以被伪造的后果仅限于用户自己粘错地址。
func requestBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if v := firstHeaderValue(r.Header.Get("X-Forwarded-Proto")); v != "" {
		v = strings.ToLower(v)
		if v == "http" || v == "https" {
			scheme = v
		}
	}
	host := strings.TrimSpace(r.Host)
	if host == "" {
		host = firstHeaderValue(r.Header.Get("X-Forwarded-Host"))
	}
	return scheme + "://" + host
}

// firstHeaderValue 取逗号分隔头的第一段（多级反代会追加而不是覆盖）。
func firstHeaderValue(v string) string {
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}
