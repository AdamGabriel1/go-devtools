import { h, api, request, act, toast, modal, formModal, confirmModal, router, live, badge, empty, table, when, bytes, ms, copy, download } from './base.js';

const METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'];
const code = s => badge(s ? String(s) : 'Sem resposta', !s || s >= 500 ? 'bad' : s >= 400 ? 'warn' : s >= 300 ? 'info' : 'ok');
const headersText = o => Object.entries(o || {}).map(([k, v]) => `${k}: ${v}`).join('\n');
const parse = s => { try { return JSON.parse(s) || {}; } catch { return {}; } };

function parseHeaders(text) {
  const out = {};
  for (const line of text.split('\n')) {
    if (!line.trim()) continue;
    const i = line.indexOf(':');
    if (i < 1) throw new Error(`Cabeçalho inválido: “${line.trim()}”. Use o formato Nome: valor.`);
    out[line.slice(0, i).trim()] = line.slice(i + 1).trim();
  }
  return out;
}

// O rascunho e a última resposta sobrevivem à troca de aba.
const draft = { method: 'GET', url: '', headers: 'Accept: application/json', body: '' };
let last;
function load(r) {
  Object.assign(draft, { method: r.method, url: r.url, headers: headersText(parse(r.headers_json ?? r.req_headers_json)), body: r.body ?? '' });
  last = undefined;
  location.hash = '#/requisicao';
}

function highlight(text) {
  let json;
  try { json = JSON.stringify(JSON.parse(text), null, 2); } catch { return [text]; }
  if (json.length > 300000) return [json]; // colorir milhões de nós travaria a página
  return json.split(/("(?:\\.|[^"\\])*"(?:\s*:)?|\b(?:true|false|null)\b|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)/).map((t, i) =>
    i % 2 ? h('span', { class: t[0] === '"' ? (t.endsWith(':') ? 'jk' : 'js') : /^[tfn]/.test(t) ? 'jb' : 'jn' }, t) : t);
}

function bodyView(text) {
  const pre = h('pre', { tabindex: 0 }, highlight(text));
  const count = h('span', { class: 'dim', role: 'status' });
  const filter = h('input', { type: 'search', placeholder: 'Filtrar linhas', 'aria-label': 'Filtrar linhas da resposta', oninput: () => {
    const q = filter.value.toLowerCase();
    if (!q) { pre.replaceChildren(...highlight(text)); count.textContent = ''; return; }
    let full = text;
    try { full = JSON.stringify(JSON.parse(text), null, 2); } catch { /* não é JSON: filtra o texto puro */ }
    const lines = full.split('\n').filter(l => l.toLowerCase().includes(q));
    pre.textContent = lines.join('\n');
    count.textContent = lines.length === 1 ? '1 linha' : `${lines.length} linhas`;
  } });
  return [h('div', { class: 'row tools' }, filter, count, h('button', { onclick: () => copy(text) }, 'Copiar')), pre];
}

const exportBtns = id => ['json', 'csv'].map(f => h('button', { onclick: e => act(e.currentTarget, async () =>
  download(`apiscope-${id}.${f}`, await (await request(`/api/history/${id}/export?format=${f}`)).blob())) }, 'Baixar ' + f.toUpperCase()));

const headersTable = hs => { const e = Object.entries(hs || {}).sort(); return e.length ? table([['Cabeçalho'], ['Valor']], e.map(([k, v]) => [h('span', { class: 'mono' }, k), h('span', { class: 'mono break' }, [].concat(v).join(', '))])) : h('p', { class: 'dim' }, 'Nenhum cabeçalho.'); };

function response(r) {
  return [
    h('div', { class: 'row meta' }, code(r.status), h('span', {}, ms(r.duration_ms)), h('span', {}, bytes(r.size_bytes)), r.id > 0 && r.body && exportBtns(r.id)),
    r.error && h('div', { class: 'note ' + (r.status ? 'warn' : 'bad'), role: 'alert' }, r.error),
    r.cut && h('div', { class: 'note warn' }, 'Resposta grande: só o começo é mostrado aqui.'),
    r.body ? bodyView(r.body) : r.status ? h('p', { class: 'dim' }, 'Resposta sem corpo.') : null,
    r.status ? h('details', {}, h('summary', {}, 'Cabeçalhos da resposta'), headersTable(r.headers)) : null,
  ].flat().filter(Boolean);
}

function requestView(page, ctx) {
  const out = h('div', { 'aria-live': 'polite' });
  const field = (tag, k, props) => h(tag, { ...props, name: k, value: draft[k], oninput: e => { draft[k] = e.target.value; } });
  const method = h('select', { 'aria-label': 'Método', onchange: e => { draft.method = e.target.value; bodyLabel.hidden = draft.method === 'GET' && !draft.body; }, value: draft.method }, METHODS.map(m => h('option', {}, m)));
  const send = h('button', { class: 'go' }, 'Enviar'), stop = h('button', { type: 'button', hidden: true }, 'Cancelar');
  const bodyLabel = h('label', { hidden: draft.method === 'GET' && !draft.body }, 'Corpo (JSON)', field('textarea', 'body', { class: 'mono', rows: 8, spellcheck: 'false' }));
  const json = () => ({ method: draft.method, url: draft.url.trim(), headers: parseHeaders(draft.headers), body: draft.body });
  const form = h('form', { onsubmit: e => {
    e.preventDefault();
    const ctl = new AbortController(), abort = () => ctl.abort();
    ctx.signal.addEventListener('abort', abort);
    stop.onclick = abort;
    stop.hidden = false;
    out.replaceChildren(h('p', { class: 'dim' }, 'Enviando…'));
    act(send, async () => {
      try { last = await api('/api/send', { method: 'POST', json: json(), signal: ctl.signal }); out.replaceChildren(...response(last)); }
      catch (x) { out.replaceChildren(x.name === 'AbortError' ? h('p', { class: 'dim' }, 'Requisição cancelada.') : ''); throw x; }
      finally { stop.hidden = true; ctx.signal.removeEventListener('abort', abort); }
    });
  } },
    h('div', { class: 'line' }, method, field('input', 'url', { class: 'mono', 'aria-label': 'URL', placeholder: 'https://api.exemplo.com/usuarios/${USER_ID}', required: true, spellcheck: 'false', autocapitalize: 'off' }), send, stop),
    h('div', { class: 'fields' },
      h('label', {}, 'Cabeçalhos', field('textarea', 'headers', { class: 'mono', rows: 4, spellcheck: 'false', placeholder: 'Authorization: Bearer ${API_TOKEN}' }),
        h('small', {}, 'Um por linha. ${VAR} usa a variável de ambiente do servidor; o histórico guarda só o nome.')), bodyLabel),
    h('button', { type: 'button', onclick: () => formModal('Salvar em uma coleção', h('label', {}, 'Nome da coleção', h('input', { name: 'name', required: true, maxlength: 80 })), 'Salvar', async f => {
      await api('/api/collections', { method: 'POST', json: { ...json(), name: f.get('name') } });
      toast('Requisição salva.');
    }) }, 'Salvar em uma coleção'));
  page.append(h('div', { class: 'split' }, form, h('div', {}, out)));
  out.append(...(last ? response(last) : [empty('Nenhuma resposta ainda.', 'Preencha a URL e envie.')]));
}

function openEntry(id) {
  return api('/api/history/' + id).then(e => {
    const d = modal(`${e.method} ${e.url}`, [
      h('p', { class: 'dim' }, when(e.ts)),
      h('button', { class: 'go', onclick: () => { d.close(); load({ ...e, headers_json: e.req_headers_json, body: e.req_body }); } }, 'Abrir no editor'),
      (e.req_headers_json !== '{}' || e.req_body) && h('details', {}, h('summary', {}, 'Requisição enviada'), headersTable(parse(e.req_headers_json)), e.req_body && h('pre', {}, highlight(e.req_body))),
      h('h3', {}, 'Resposta'), response({ id: e.id, status: e.status, duration_ms: e.duration_ms, size_bytes: e.size_bytes, body: e.body, headers: parse(e.headers_json),
        error: !e.status ? 'A requisição falhou sem resposta.' : e.size_bytes > new Blob([e.body]).size ? 'O corpo salvo no histórico foi truncado.' : '' }),
    ], { wide: true });
  });
}

async function openDiff(a, b) {
  const changes = await api(`/api/diff/${a.id}/${b.id}`);
  const KIND = { added: ['Novo', 'ok'], removed: ['Removido', 'bad'], changed: ['Alterado', 'warn'] };
  const cell = (v, c) => h('span', { class: 'mono break ' + c }, v === undefined ? '–' : JSON.stringify(v).slice(0, 2000));
  modal('Comparar respostas', [
    h('dl', {}, [['Antes', a], ['Depois', b]].map(([l, e]) => [h('dt', {}, l), h('dd', { class: 'break' }, code(e.status), ` ${e.method} ${e.url}, ${when(e.ts)}`)])),
    changes.length ? [h('p', {}, `Diferenças no corpo: ${changes.length}`), table([['Mudança'], ['Campo'], ['Antes'], ['Depois']], changes.slice(0, 1000).map(c =>
      [badge(...KIND[c.kind]), h('span', { class: 'mono break' }, c.path), cell(c.old, 'old'), cell(c.new, 'new')])),
      changes.length > 1000 && h('div', { class: 'note warn' }, 'Mostrando as primeiras 1000.')]
      : h('div', { class: 'note' }, 'Os dois corpos são iguais.'),
  ], { wide: true });
}

function historyView(page, ctx) {
  let items = [];
  const picked = new Set();
  const compare = h('button', { disabled: true, onclick: e => act(e.currentTarget, () => {
    const [a, b] = items.filter(x => picked.has(x.id)).sort((x, y) => x.id - y.id);
    return openDiff(a, b);
  }).then(sync) }, 'Comparar 2 marcadas');
  function sync() { compare.disabled = picked.size !== 2; }
  const box = h('div', {}), q = h('input', { type: 'search', placeholder: 'Filtrar por URL, método ou status', 'aria-label': 'Filtrar histórico', style: { width: '300px' }, oninput: () => draw() });
  page.append(h('div', { class: 'head' }, h('h2', {}, 'Histórico'), q, compare), box);
  const draw = () => {
    const f = q.value.toLowerCase(), rows = items.filter(e => `${e.method} ${e.status} ${e.url}`.toLowerCase().includes(f));
    box.replaceChildren(rows.length ? table([['Comparar'], ['Quando'], ['Método'], ['URL'], ['Status'], ['Tempo', 'num'], ['Tamanho', 'num'], ['']], rows.map(e => [
      h('input', { type: 'checkbox', checked: picked.has(e.id), 'aria-label': `Marcar ${e.method} ${e.url} para comparar`, onchange: b => { b.target.checked ? picked.add(e.id) : picked.delete(e.id); sync(); } }),
      when(e.ts), h('b', { class: 'mono' }, e.method), h('button', { class: 'link mono', onclick: b => act(b.currentTarget, () => openEntry(e.id)) }, e.url), code(e.status), ms(e.duration_ms), bytes(e.size_bytes),
      h('button', { onclick: () => load({ ...e, headers_json: e.req_headers_json, body: e.req_body }) }, 'Repetir')]))
      : empty(items.length ? 'Nada corresponde ao filtro.' : 'Nenhuma requisição ainda.', items.length ? '' : h('a', { href: '#/requisicao' }, 'Envie a primeira.')));
  };
  api('/api/history', { signal: ctx.signal }).then(d => { items = d; draw(); }, e => e.name !== 'AbortError' && box.replaceChildren(h('div', { class: 'note bad' }, e.message)));
}

function collectionsView(page, ctx) {
  const box = h('div', {});
  page.append(h('div', { class: 'head' }, h('h2', {}, 'Coleções')), box);
  const refresh = live(ctx, box, signal => api('/api/collections', { signal }), items => {
    if (!items.length) return empty('Nenhuma requisição salva.', 'Monte uma requisição e use “Salvar em uma coleção”.');
    const groups = Map.groupBy(items, c => c.name);
    return [...groups].flatMap(([name, list]) => [h('h3', {}, name), table([['Método'], ['URL'], ['Salva em'], ['']], list.map(c => [
      h('b', { class: 'mono' }, c.method), h('button', { class: 'link mono', onclick: () => load(c) }, c.url), when(c.created_at),
      h('div', { class: 'row' }, h('button', { onclick: () => load(c) }, 'Abrir'), h('button', { class: 'del', onclick: () => confirmModal('Excluir da coleção?', `${c.method} ${c.url}`, 'Excluir', async () => {
        await api('/api/collections/' + c.id, { method: 'DELETE' });
        toast('Excluída.');
        refresh();
      }) }, 'Excluir'))]))]);
  });
}

router({ requisicao: requestView, historico: historyView, colecoes: collectionsView }, 'requisicao');
