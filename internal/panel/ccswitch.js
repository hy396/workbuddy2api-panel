'use strict';
/* 官方 CC Switch 独立页脚本（fork 私有文件，CSP 要求外链）。
   自带最小工具函数（api/toast/esc/copyText/openKey），不依赖主面板 app.js，
   与主面板同源、共享 localStorage['wb2api.key'] 的密钥。 */

const LS_KEY = 'wb2api.key';
const $ = id => document.getElementById(id);

// esc 文本/属性双安全转义（& < > " ' 五字符，& 必须最先）。
function esc(s) {
  return String(s == null ? '' : s)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

function toast(msg, cls) {
  const box = $('toasts');
  if (!box) return;
  const el = document.createElement('div');
  el.className = 'tst ' + (cls || '');
  el.textContent = msg;
  box.appendChild(el);
  setTimeout(() => el.remove(), 3600);
}

function copyText(text) {
  if (navigator.clipboard && window.isSecureContext) return navigator.clipboard.writeText(text);
  return new Promise((resolve, reject) => {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.cssText = 'position:fixed;opacity:0';
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand('copy') ? resolve() : reject(new Error('copy failed')); }
    catch (e) { reject(e); }
    finally { ta.remove(); }
  });
}

// openKey：弹出密钥输入遮罩。401 时由 api() 调用。
function openKey() {
  const veil = $('keyVeil');
  if (veil) veil.hidden = false;
}

async function api(path, opts = {}) {
  const h = Object.assign({}, opts.headers || {});
  const k = localStorage.getItem(LS_KEY);
  if (k) h['Authorization'] = 'Bearer ' + k;
  if (opts.body) h['Content-Type'] = 'application/json';
  const r = await fetch('/panel/api/' + path, Object.assign({}, opts, { headers: h }));
  if (r.status === 401) {
    openKey();
    const e = new Error('密钥无效或未填写');
    e.status = 401;
    throw e;
  }
  const d = await r.json().catch(() => ({}));
  if (!r.ok) {
    const e = new Error(d.error || ('HTTP ' + r.status));
    e.status = r.status;
    throw e;
  }
  return d;
}

const AC_CC_FIELDS = [
  ['defaultModel', '默认模型（model）'],
  ['sonnet', 'Sonnet（ANTHROPIC_DEFAULT_SONNET_MODEL）'],
  ['opus', 'Opus（ANTHROPIC_DEFAULT_OPUS_MODEL）'],
  ['haiku', 'Haiku（ANTHROPIC_DEFAULT_HAIKU_MODEL）'],
  ['fable', 'Fable（fableModel）'],
  ['codex', 'Codex 默认模型（model）'],
];

let acModels = [];
let acCcLinks = {};

async function loadModels() {
  try {
    const d = await api('models');
    acModels = (d.models || []).map(m => (typeof m === 'string' ? m : m.id)).filter(Boolean);
  } catch (e) {
    acModels = [];
  }
}

async function generate() {
  const out = $('ccOut');
  if (!out) return;
  out.innerHTML = '<div class="hint">正在生成…</div>';
  try {
    const d = await api('ccswitch');
    render(d.result || {});
  } catch (e) {
    if (e.status !== 401) {
      out.innerHTML = '<div class="hint">生成失败：' + esc(e.message || e) + '</div>';
    }
  }
}

function render(res) {
  const out = $('ccOut');
  if (!out) return;
  const sel = res.selection || {};
  acCcLinks = {};
  (res.links || []).forEach(l => { acCcLinks[l.id] = l.url; });

  const notes = (res.notes || []).map(n => '<li>' + esc(n) + '</li>').join('');
  const conn =
    '<div class="box"><header><h3>连接信息</h3><span class="grow"></span>' +
    '<span class="note">官方 CC Switch</span></header>' +
    '<div class="pad"><div class="grid2">' +
    '<label class="fld"><span class="lb">根地址（不带 /v1）</span>' +
    '<input readonly value="' + esc(res.root_url) + '"></label>' +
    '<label class="fld"><span class="lb">OpenAI 兼容地址</span>' +
    '<input readonly value="' + esc(res.base_url) + '"></label>' +
    '</div>' +
    (res.key_included ? '' : '<div class="hint">网关未启用鉴权，深链里的密钥是占位符，可原样保留。</div>') +
    (notes ? '<div class="hint"><ul>' + notes + '</ul></div>' : '') +
    '</div></div>';

  const cards = (res.links || []).map(l => {
    const desc = l.id === 'claude'
      ? 'Claude Code 走原生 Anthropic 协议（/v1/messages）：endpoint 填根地址（不带 /v1），CC Switch 无需开启本地路由。'
      : 'Codex 走原生 Responses 协议（/v1/responses）：endpoint 填 /v1 地址，wire_api=responses、model_catalog_url 指向 /codex/models，CC Switch 无需开启本地路由。';
    return '<div class="box"><header><h3>' + esc(l.label) + '</h3>' +
      '<span class="note">ccswitch:// 一键导入</span></header>' +
      '<div class="pad"><div class="note">' + esc(desc) + '</div>' +
      '<div style="display:flex;gap:8px;margin-top:10px;flex-wrap:wrap">' +
      '<a class="btn primary" href="' + esc(l.url) + '">打开 CC Switch 导入</a>' +
      '<button type="button" class="btn" data-cc-copy="' + esc(l.id) + '">复制链接</button>' +
      '</div></div></div>';
  }).join('');

  const optionList = (cur) => {
    const list = [];
    const add = (v) => { if (v && list.indexOf(v) < 0) list.push(v); };
    acModels.forEach(add);
    AC_CC_FIELDS.forEach(([k]) => add(sel[k]));
    add(cur);
    return list.map(x => '<option value="' + esc(x) + '"' + (x === cur ? ' selected' : '') + '>' + esc(x) + '</option>').join('');
  };
  const selects = AC_CC_FIELDS.map(([k, label]) =>
    '<label class="fld"><span class="lb">' + esc(label) + '</span>' +
    '<select data-cc-field="' + esc(k) + '">' + optionList(sel[k]) + '</select></label>'
  ).join('');
  const mapping =
    '<div class="box"><header><h3>模型映射</h3><span class="grow"></span>' +
    '<button type="button" class="xs" id="btnCcReset">恢复默认映射</button></header>' +
    '<div class="pad"><div class="grid2">' + selects + '</div>' +
    '<div class="hint" style="margin-top:10px">修改下拉会自动保存到 <code>config.json</code> 的 <code>ccswitch</code> 字段（重启不丢）；默认映射包含国服 / 国际服各两个免费模型。</div>' +
    '</div></div>';

  out.innerHTML = conn + cards + mapping;
}

async function saveSelection() {
  const out = $('ccOut');
  if (!out) return;
  const body = {};
  out.querySelectorAll('[data-cc-field]').forEach(x => { body[x.dataset.ccField] = x.value; });
  try {
    await api('ccswitch/save', { method: 'POST', body: JSON.stringify(body) });
    toast('已保存模型映射', 'ok');
  } catch (e) {
    toast('保存失败：' + (e.message || e), 'err');
  }
  await generate();
}

async function resetSelection() {
  try {
    await api('ccswitch/save', { method: 'POST', body: JSON.stringify({ reset: true }) });
    toast('已恢复默认映射', 'ok');
  } catch (e) {
    toast('恢复默认失败：' + (e.message || e), 'err');
  }
  await generate();
}

function copyLink(id) {
  const url = acCcLinks[id];
  if (!url) return;
  copyText(url).then(() => toast('已复制导入链接', 'ok')).catch(e => toast('复制失败：' + (e.message || e), 'err'));
}

// 事件委托（绑定在容器上，重新渲染后仍有效）。
const ccOut = $('ccOut');
if (ccOut) {
  ccOut.addEventListener('click', e => {
    const copy = e.target.closest('[data-cc-copy]');
    if (copy) { copyLink(copy.getAttribute('data-cc-copy')); return; }
    if (e.target.closest('#btnCcReset')) { resetSelection(); }
  });
  ccOut.addEventListener('change', e => {
    if (e.target.matches('[data-cc-field]')) saveSelection();
  });
}

const btnGen = $('btnGen');
if (btnGen) btnGen.onclick = () => generate();

const btnKey = $('btnKey');
if (btnKey) btnKey.onclick = () => {
  const k = ($('keyInput').value || '').trim();
  if (!k) return;
  localStorage.setItem(LS_KEY, k);
  $('keyVeil').hidden = true;
  $('keyErr').hidden = true;
  generate();
};
const keyInput = $('keyInput');
if (keyInput) keyInput.addEventListener('keydown', e => { if (e.key === 'Enter' && btnKey) btnKey.click(); });

// 首屏：先加载模型列表，再生成（模型下拉才能带出网关现有模型）。
loadModels().then(() => generate());
