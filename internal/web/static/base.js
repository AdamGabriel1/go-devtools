// Helpers compartilhados. h() só cria nós de texto: dados do servidor nunca viram HTML.
export const $ = (sel, root = document) => root.querySelector(sel);

export function h(tag, props, ...kids) {
  const el = document.createElement(tag);
  el.append(...kids.flat(Infinity).filter(k => k != null && k !== false));
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'value' || k === 'checked') el[k] = v;
    else if (k === 'style') Object.assign(el.style, v); // via CSSOM: permitido pela CSP
    else el.setAttribute(k, v === true ? '' : v);
  }
  return el;
}

export class ApiError extends Error {
  constructor(status, message) { super(message); this.status = status; }
}

// request devolve a Response; erros HTTP viram ApiError com a mensagem do servidor.
export async function request(path, { json, headers, ...opts } = {}) {
  const init = { ...opts, headers: { ...headers } };
  if (json !== undefined) {
    init.body = JSON.stringify(json);
    init.headers['Content-Type'] = 'application/json';
  }
  let res;
  try { res = await fetch(path, init); }
  catch (e) {
    if (e.name === 'AbortError') throw e;
    throw new ApiError(0, 'Sem conexão com o servidor.');
  }
  if (res.ok) return res;
  let msg = `Erro ${res.status}`;
  if ((res.headers.get('Content-Type') || '').includes('json')) {
    const b = await res.json().catch(() => ({}));
    const fields = b.errors && Object.values(b.errors).flat().join(' ');
    msg = fields || b.error || b.detail || b.title || msg;
  }
  throw new ApiError(res.status, msg);
}
export async function api(path, opts) {
  const res = await request(path, opts);
  return (res.headers.get('Content-Type') || '').includes('json') ? res.json() : res.text();
}

export const qs = o => new URLSearchParams(Object.entries(o).filter(([, v]) => v !== '' && v != null)).toString();

export function toast(msg, kind) {
  let box = $('#toasts');
  if (!box) document.body.append(box = h('div', { id: 'toasts', role: 'status', popover: 'manual' }));
  const t = h('div', { class: kind }, msg);
  box.append(t);
  // Reabrir põe os avisos acima de um <dialog> modal aberto.
  if (box.matches(':popover-open')) box.hidePopover();
  box.showPopover();
  setTimeout(() => { t.remove(); if (!box.children.length) box.hidePopover(); }, kind === 'bad' ? 7000 : 3500);
}

// act executa uma ação, desabilita o botão enquanto roda e mostra o erro, se houver.
export async function act(btn, fn) {
  if (btn) btn.disabled = true;
  try { return await fn(); }
  catch (e) { if (e.name !== 'AbortError') toast(e.message, 'bad'); }
  finally { if (btn) btn.disabled = false; }
}

export function modal(title, body, { wide, foot } = {}) {
  const d = h('dialog', { class: wide && 'wide', 'aria-label': title, onclose: () => d.remove() },
    h('h2', {}, title), body,
    foot !== null && h('div', { class: 'foot' }, foot, h('button', { type: 'button', onclick: () => d.close() }, 'Fechar')));
  document.body.append(d);
  d.showModal();
  return d;
}

// formModal mostra um formulário; onsubmit recebe os dados e fecha se não lançar erro.
export function formModal(title, fields, submit, onsubmit) {
  const err = h('div', { class: 'note bad', role: 'alert', hidden: true });
  const go = h('button', { class: 'go' }, submit);
  const form = h('form', { class: 'stack', onsubmit: async e => {
    e.preventDefault();
    err.hidden = true;
    go.disabled = true;
    try { await onsubmit(new FormData(form), form); d.close(); }
    catch (x) { err.textContent = x.message; err.hidden = false; }
    finally { go.disabled = false; }
  } }, fields, err, h('div', { class: 'foot' }, h('button', { type: 'button', onclick: () => d.close() }, 'Cancelar'), go));
  const d = modal(title, form, { foot: null });
  return d;
}

export function confirmModal(title, text, submit, fn) {
  return formModal(title, h('p', {}, text), submit, fn);
}

export async function copy(text) {
  try { await navigator.clipboard.writeText(text); toast('Copiado.'); }
  catch { toast('O navegador bloqueou a cópia. Selecione o texto e copie manualmente.', 'bad'); }
}

export function download(name, blob) {
  const a = h('a', { href: URL.createObjectURL(blob), download: name });
  document.body.append(a); a.click(); a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}

// Datas sem fuso vindas do SQLite são UTC.
export function date(s) {
  if (typeof s === 'string' && /^\d{4}-\d\d-\d\d[ T][\d:.]+$/.test(s)) s = s.replace(' ', 'T') + 'Z';
  return new Date(s);
}
export const when = s => s ? date(s).toLocaleString('pt-BR', { dateStyle: 'short', timeStyle: 'medium' }) : '–';
export const num = (n, d = 0) => Number(n).toLocaleString('pt-BR', { minimumFractionDigits: d, maximumFractionDigits: d });
export const ms = n => n >= 1000 ? num(n / 1000, 2) + ' s' : num(n, n < 10 ? 1 : 0) + ' ms';
export function bytes(n) {
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return num(n, i ? 1 : 0) + ' ' + u[i];
}

export const badge = (text, kind) => h('span', { class: 'badge ' + (kind || '') }, text);
export const empty = (title, text) => h('div', { class: 'empty' }, h('b', {}, title), text);
export const figs = items => h('div', { class: 'figs' }, items.map(([v, label]) => h('div', {}, h('b', {}, v), h('span', {}, label))));

// table: cols = [título, classe]; rows = linhas de células ou <tr> prontos.
export const table = (cols, rows) => h('div', { class: 'scroll' }, h('table', {},
  h('thead', {}, h('tr', {}, cols.map(c => h('th', { class: c[1], scope: 'col' }, c[0])))),
  h('tbody', {}, rows.map(r => r instanceof Node ? r : h('tr', {}, r.map((c, i) => h('td', { class: cols[i][1] }, c)))))));

// router troca a tela pelo hash (#/rota/arg). Cada tela recebe um ctx cujo sinal
// é abortado ao sair, o que encerra polling e requisições pendentes.
export function router(views, first) {
  let ctl;
  const go = () => {
    ctl?.abort();
    ctl = new AbortController();
    const [name, ...args] = location.hash.slice(2).split('/').map(decodeURIComponent);
    const key = Object.hasOwn(views, name) ? name : first;
    for (const a of document.querySelectorAll('.top nav a')) {
      if (a.getAttribute('href') === '#/' + key) a.setAttribute('aria-current', 'page');
      else a.removeAttribute('aria-current');
    }
    const page = h('div', {});
    $('main').replaceChildren(page);
    views[key](page, { signal: ctl.signal, args });
  };
  addEventListener('hashchange', go);
  go();
  return go;
}

// live busca e desenha; com every (ms), repete. Só redesenha se os dados mudaram,
// para não roubar foco nem seleção do usuário. Devolve uma função que força a busca.
export function live(ctx, box, load, draw, every) {
  let last, timer, seq = 0;
  const tick = async () => {
    clearTimeout(timer);
    const mine = ++seq;
    if (!document.hidden || last === undefined) {
      try {
        const data = await load(ctx.signal);
        if (ctx.signal.aborted || mine !== seq) return;
        const key = JSON.stringify(data);
        if (key !== last) { last = key; box.replaceChildren(...[draw(data)].flat().filter(Boolean)); }
      } catch (e) {
        if (ctx.signal.aborted || mine !== seq) return;
        last = null;
        box.replaceChildren(h('div', { class: 'note bad', role: 'alert' }, e.message));
      }
    }
    if (every) timer = setTimeout(tick, every);
  };
  ctx.signal.addEventListener('abort', () => clearTimeout(timer));
  tick();
  return () => { last = null; return tick(); };
}

const NS = 'http://www.w3.org/2000/svg';
function s(tag, attrs, text) {
  const el = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
  if (text != null) el.textContent = text;
  return el;
}
// chart: linha simples. points = [{x: ms, y: número|null}]; null abre um buraco na linha.
export function chart(points, { height = 180, fmt = num, label = '', from, to } = {}) {
  const svg = s('svg', { class: 'chart', height, role: 'img', 'aria-label': label });
  const draw = () => {
    const w = svg.clientWidth;
    if (!w) return;
    const ys = points.filter(p => p.y != null).map(p => p.y);
    const max = Math.max(...ys, 0) * 1.1 || 1, L = 62, B = 22, T = 8;
    const x0 = from ?? points[0]?.x ?? 0, x1 = to ?? points.at(-1)?.x ?? 1;
    const X = x => L + (x - x0) / (x1 - x0 || 1) * (w - L - 6), Y = y => T + (1 - y / max) * (height - B - T);
    svg.replaceChildren();
    for (const f of [0, .5, 1]) {
      const y = Y(max * f);
      svg.append(s('line', { x1: L, x2: w, y1: y, y2: y, stroke: 'var(--line)' }),
        s('text', { x: L - 8, y: y + 4, 'text-anchor': 'end' }, fmt(max * f)));
    }
    let d = '', pen = false;
    points.forEach((p, i) => {
      if (p.y == null) { pen = false; return; }
      if (!pen && points[i + 1]?.y == null) svg.append(s('circle', { cx: X(p.x), cy: Y(p.y), r: 2.5, fill: 'var(--link)' }));
      d += `${pen ? 'L' : 'M'}${X(p.x).toFixed(1)} ${Y(p.y).toFixed(1)}`;
      pen = true;
    });
    svg.append(s('path', { d, fill: 'none', stroke: 'var(--link)', 'stroke-width': 2, 'stroke-linejoin': 'round' }));
    const t = x => new Date(x).toLocaleString('pt-BR', x1 - x0 > 864e5 ? { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' } : { timeStyle: x1 - x0 < 6e5 ? 'medium' : 'short' });
    svg.append(s('text', { x: L, y: height - 4 }, t(x0)), s('text', { x: w - 4, y: height - 4, 'text-anchor': 'end' }, t(x1)));
  };
  new ResizeObserver(draw).observe(svg);
  return svg;
}
