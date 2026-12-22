import { h, $, api, qs, act, toast, modal, confirmModal, router, live, empty, figs, table, when, num, bytes, copy, ms } from './base.js';

// Transforma "[[termo]]" em <mark>, só com nós de texto.
const marks = text => text.split(/\[\[(.*?)\]\]/s).map((t, i) => i % 2 ? h('mark', {}, t) : t);
const base = p => p.split(/[\\/]/).pop();

async function openFile(path, query) {
  const { content } = await api('/api/file?' + qs({ path }));
  const terms = query.split(/\s+/).filter(Boolean).map(t => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
  const shown = content.slice(0, 500000), pre = h('pre', { tabindex: 0 });
  pre.append(...(terms.length ? shown.split(new RegExp(`(${terms.join('|')})`, 'gi')).map((t, i) => i % 2 ? h('mark', {}, t) : t) : [shown]));
  modal(base(path), [h('div', { class: 'row', style: { marginBottom: '12px' } }, h('span', { class: 'mono dim break' }, path), h('button', { onclick: () => copy(path) }, 'Copiar caminho')),
    shown.length < content.length && h('div', { class: 'note warn' }, `Mostrando os primeiros 500 mil de ${num(content.length)} caracteres.`), pre], { wide: true });
  pre.querySelector('mark')?.scrollIntoView({ block: 'center' });
}

function searchView(page, ctx) {
  const [q0 = '', ext0 = ''] = ctx.args;
  let limit = 20, seq = 0, timer;
  const out = h('div', { 'aria-live': 'polite' });
  const input = h('input', { type: 'search', 'aria-label': 'Buscar no conteúdo dos arquivos', placeholder: 'Buscar no conteúdo dos arquivos', value: q0 });
  const ext = h('select', { 'aria-label': 'Extensão' }, h('option', { value: '' }, 'Todas as extensões'));
  const run = async () => {
    clearTimeout(timer);
    const q = input.value.trim(), mine = ++seq;
    window.history.replaceState(null, '', '#/buscar' + (q ? '/' + encodeURIComponent(q) + (ext.value ? '/' + encodeURIComponent(ext.value) : '') : ''));
    if (!q) { out.replaceChildren(empty('Digite para buscar.', 'Todas as palavras precisam aparecer no arquivo. Acentos e maiúsculas não importam.')); return; }
    try {
      const hits = await api('/api/search?' + qs({ q, ext: ext.value, limit: Math.min(200, limit + 1) }), { signal: ctx.signal });
      if (mine !== seq) return; // resposta de uma busca antiga
      const more = hits.length > limit, list = hits.slice(0, limit);
      out.replaceChildren(...(list.length ? [
        h('p', { class: 'dim' }, more ? `Os ${limit} arquivos mais relevantes` : list.length === 1 ? '1 arquivo' : `${list.length} arquivos`),
        ...list.map(x => h('article', {},
          h('button', { class: 'link name', onclick: e => act(e.currentTarget, () => openFile(x.Path, q)) }, base(x.Path)),
          h('div', { class: 'mono dim break' }, x.Path), h('p', { class: 'break' }, marks(x.Snippet)))),
        more && limit < 200 && h('button', { onclick: () => { limit = Math.min(200, limit * 2); run(); } }, 'Mostrar mais')].filter(Boolean)
        : [empty('Nada encontrado.', 'Tente menos palavras, outra extensão ou reindexe a pasta.')]));
    } catch (e) { if (e.name !== 'AbortError' && mine === seq) out.replaceChildren(h('div', { class: 'note bad' }, e.message)); }
  };
  const fresh = () => { limit = 20; clearTimeout(timer); timer = setTimeout(run, 180); };
  input.addEventListener('input', fresh);
  ext.addEventListener('change', fresh);
  ctx.signal.addEventListener('abort', () => clearTimeout(timer));
  page.append(h('form', { class: 'search', role: 'search', onsubmit: e => { e.preventDefault(); run(); } }, input, ext), out);
  input.focus();
  api('/api/stats', { signal: ctx.signal }).then(({ stats, empty: none }) => {
    ext.append(...Object.keys(stats.ByExt).sort().map(e => h('option', { value: e }, e || '(sem extensão)')));
    ext.value = ext0;
    if (ext.selectedIndex < 0) ext.value = '';
    if (none) out.replaceChildren(empty('O índice está vazio.', h('a', { href: '#/indice' }, 'Indexe uma pasta para começar.')));
    else run();
  }, e => { if (e.name !== 'AbortError') out.replaceChildren(h('div', { class: 'note bad' }, e.message)); });
}

function indexView(page, ctx) {
  const box = h('div', {}), out = h('div', { 'aria-live': 'polite' }), slot = h('div', {});
  let built = false;
  const go = h('button', { class: 'go' }, 'Indexar');
  const build = d => {
    const form = h('form', { class: 'stack', style: { maxWidth: '680px' }, onsubmit: e => {
      e.preventDefault();
      const f = new FormData(form);
      out.replaceChildren(h('p', { class: 'dim' }, 'Indexando… pastas grandes podem levar alguns minutos. Sair desta tela cancela.'));
      act(go, async () => {
        try {
          const r = await api('/api/index', { method: 'POST', signal: ctx.signal, json: { dir: f.get('dir'), exts: f.get('exts'), exclude: f.get('exclude'), maxFileSize: Math.round(f.get('max') * 1048576) } });
          localStorage.setItem('gosearch.dir', f.get('dir'));
          out.replaceChildren(h('h3', {}, `Pronto em ${ms(r.elapsedMs)}`), figs([[num(r.read), 'Lidos'], [num(r.updated), 'Atualizados'], [num(r.unchanged), 'Sem alteração'], [num(r.skipped), 'Ignorados'], [num(r.errors), 'Erros'], [num(r.pruned), 'Removidos']]));
          refresh();
        } catch (x) { out.replaceChildren(); throw x; }
      });
    } },
      h('label', {}, 'Pasta', h('input', { name: 'dir', class: 'mono', required: true, placeholder: '/home/ana/notas', value: localStorage.getItem('gosearch.dir') || '', spellcheck: 'false' }), h('small', {}, 'Caminho completo no computador onde o gosearch está rodando.')),
      h('label', {}, 'Extensões', h('input', { name: 'exts', class: 'mono', value: d.exts })),
      h('label', {}, 'Ignorar', h('input', { name: 'exclude', class: 'mono', value: d.exclude }), h('small', {}, 'Nomes de pastas ou arquivos, separados por vírgula.')),
      h('label', {}, 'Tamanho máximo por arquivo (MB)', h('input', { name: 'max', type: 'number', min: .1, step: .1, value: d.maxFileSize / 1048576, required: true })),
      h('div', {}, go));
    slot.append(form);
  };
  page.append(h('div', { class: 'head' }, h('h2', {}, 'Índice'),
    h('button', { onclick: () => confirmModal('Remover arquivos que sumiram?', 'Tira do índice os arquivos que não existem mais no disco. Nenhum arquivo é apagado.', 'Remover do índice', async () => {
      const { pruned } = await api('/api/prune', { method: 'POST' });
      toast(pruned === 1 ? '1 arquivo removido do índice.' : `${num(pruned)} arquivos removidos do índice.`);
      refresh();
    }) }, 'Remover arquivos que sumiram')), box, h('h3', {}, 'Indexar uma pasta'), slot, out);
  const refresh = live(ctx, box, signal => api('/api/stats', { signal }), ({ stats, empty: none, defaults }) => {
    if (!built) { built = true; build(defaults); }
    return [figs([[num(stats.Files), 'Arquivos'], [bytes(stats.SourceBytes), 'Tamanho dos arquivos'], [bytes(stats.IndexBytes), 'Índice em disco'], [none ? 'Nunca' : when(stats.LastIndexed), 'Última indexação']]),
      stats.Files > 0 && table([['Extensão'], ['Arquivos', 'num']], Object.entries(stats.ByExt).sort((a, b) => b[1] - a[1]).map(([e, n]) => [
        h('span', { class: 'mono' }, e || '(sem extensão)'), num(n)]))];
  });
}

router({ buscar: searchView, indice: indexView }, 'buscar');
