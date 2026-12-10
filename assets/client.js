// markv が生成する HTML で動くスクリプト（ビルド不要のプレーンな JavaScript）。
// Mermaid は先に読み込まれたグローバル変数 mermaid を使う。
(() => {
'use strict';

/**
 * @typedef {{ before: string | null, after: string | null, sourceDiffHtml: string }} MermaidEntry
 * @typedef {{ mermaid: MermaidEntry[], labels: { before: string, after: string } }} PageData
 * @typedef {'added' | 'removed' | 'changed'} Status
 */

// -----------------------------------------------------------------------------
// タブ・変更箇所ナビゲーション・折りたたみ

const nav = {
  index: -1,
  /** @type {HTMLElement | null} */
  current: null,

  targets() {
    const view = document.querySelector('main .view:not([hidden])');
    if (!view) return [];
    const selector = view.dataset.view === 'source' ? 'tr.hunk-start' : '.row:not(.st-equal)';
    return [...view.querySelectorAll(selector)];
  },

  update(total) {
    const label = document.getElementById('change-pos');
    if (label) label.textContent = total === 0 ? '変更なし' : `${this.index < 0 ? '-' : this.index + 1} / ${total}`;
  },

  reset() {
    this.index = -1;
    this.current?.classList.remove('nav-current');
    this.current = null;
    this.update(this.targets().length);
  },

  go(delta) {
    const targets = this.targets();
    if (targets.length === 0) return;
    if (this.index < 0) {
      // まだ移動していなければ、画面上の位置から次（前）の変更を探す
      const offset = (document.querySelector('header.top')?.getBoundingClientRect().bottom ?? 0) + 8;
      const below = targets.findIndex((t) => t.getBoundingClientRect().top > offset);
      if (delta > 0) this.index = below === -1 ? targets.length - 1 : below;
      else this.index = below <= 0 ? 0 : below - 1;
    } else {
      this.index = Math.min(targets.length - 1, Math.max(0, this.index + delta));
    }
    const target = targets[this.index];
    this.current?.classList.remove('nav-current');
    target.classList.add('nav-current');
    this.current = target;
    target.scrollIntoView({ block: 'start', behavior: 'smooth' });
    this.update(targets.length);
  },
};

function setupTabs() {
  const buttons = [...document.querySelectorAll('.tabs [data-view]')];
  const views = [...document.querySelectorAll('main .view')];
  const show = (name) => {
    for (const button of buttons) button.setAttribute('aria-selected', String(button.dataset.view === name));
    for (const view of views) view.hidden = view.dataset.view !== name;
    document.body.dataset.view = name;
    history.replaceState(null, '', `#${name}`);
    nav.reset();
  };
  for (const button of buttons) button.addEventListener('click', () => show(button.dataset.view ?? 'inline'));
  const initial = location.hash.slice(1);
  show(buttons.some((b) => b.dataset.view === initial) ? initial : 'inline');

  document.addEventListener('keydown', (event) => {
    if (event.metaKey || event.ctrlKey || event.altKey) return;
    const target = event.target;
    if (target instanceof HTMLElement && /^(TEXTAREA|SELECT)$/.test(target.tagName)) return;
    if (target instanceof HTMLInputElement && target.type !== 'checkbox') return;
    // 数字キーは左から何番目のタブか（1 つの版を表示するページはタブが 2 つ）
    const tab = /^[1-9]$/.test(event.key) ? buttons[Number(event.key) - 1] : undefined;
    if (tab) show(tab.dataset.view ?? 'inline');
    else if (event.key === 'j' || event.key === 'n') nav.go(1);
    else if (event.key === 'k' || event.key === 'p') nav.go(-1);
  });
  document.getElementById('next-change')?.addEventListener('click', () => nav.go(1));
  document.getElementById('prev-change')?.addEventListener('click', () => nav.go(-1));
}

function setupToggles() {
  const only = document.getElementById('only-changes');
  only?.addEventListener('change', () => document.body.classList.toggle('only-changes', only.checked));

  document.addEventListener('click', (event) => {
    const button = event.target instanceof Element ? event.target.closest('.fold-btn') : null;
    if (!button) return;
    const ctl = button.closest('tbody');
    const fold = ctl?.nextElementSibling;
    if (fold instanceof HTMLElement) fold.hidden = false;
    // 要素を消すとレビュー指摘の位置（DOM 上の経路）がずれるので、隠すだけにする
    if (ctl instanceof HTMLElement) ctl.hidden = true;
  });
}

// -----------------------------------------------------------------------------
// Mermaid: 描画と構造の抽出

function messageOf(error) {
  if (error instanceof Error) return error.message;
  if (error && typeof error === 'object' && 'message' in error) return String(error.message);
  return String(error);
}

function normalizeText(value) {
  return (value ?? '').replace(/\s+/g, ' ').trim();
}

function digitless(value) {
  return value.replace(/\d+/g, '#');
}

/** ラベルを持つ要素（SVG の text と、HTML ラベルの foreignObject） */
function labelElements(root) {
  return [...root.querySelectorAll('text, foreignObject')].filter((el) => normalizeText(el.textContent) !== '');
}

/**
 * データ上の要素と SVG 上の要素を id で対応付ける。
 * mermaid は id に描画ごとの連番を含めるので、完全一致がなければ数字を無視して出現順に対応付ける。
 * @template T
 * @param {T[]} items
 * @param {(item: T) => string} want
 * @param {string[]} candidates
 * @returns {Map<T, string>}
 */
function matchByIds(items, want, candidates) {
  const used = new Set();
  const result = new Map();
  for (const item of items) {
    const index = candidates.findIndex((c, i) => !used.has(i) && c === want(item));
    if (index !== -1) {
      used.add(index);
      result.set(item, candidates[index]);
    }
  }
  for (const item of items) {
    if (result.has(item)) continue;
    const norm = digitless(want(item));
    const index = candidates.findIndex((c, i) => !used.has(i) && digitless(c) === norm);
    if (index !== -1) {
      used.add(index);
      result.set(item, candidates[index]);
    }
  }
  return result;
}

/** flowchart / state / class / ER / requirement / mindmap など、ノードとエッジを持つ図 */
function graphModel(type, data, svg, prefix) {
  const nodes = data.nodes;
  const edges = data.edges;

  // 版をまたいで同じノードとみなすためのキー
  const parentOf = new Map();
  for (const e of edges) parentOf.set(String(e.end), String(e.start));
  const labelOf = new Map(nodes.map((n) => [String(n.id), normalizeText(String(n.label ?? n.id))]));
  const pathOf = (id) => {
    const parts = [];
    for (let cur = id, guard = 0; cur !== undefined && guard < 100; cur = parentOf.get(cur), guard++) {
      parts.unshift(labelOf.get(cur) ?? cur);
    }
    return parts.join(' / ');
  };
  const keyOf = new Map();
  for (const n of nodes) {
    const id = String(n.id);
    let key;
    if (type.startsWith('er')) key = `e:${id.replace(/^entity-/, '').replace(/-\d+$/, '')}`;
    else if (type === 'mindmap') key = `m:${pathOf(id)}`;
    else key = `${n.isGroup ? 'g' : 'n'}:${id}`;
    keyOf.set(id, key);
  }

  const strip = (id) => (id.startsWith(prefix) ? id.slice(prefix.length) : id);
  const nodeEls = [...svg.querySelectorAll('g.node[id], g.cluster[id]')];
  const nodeSuffixes = nodeEls.map((el) => strip(el.id));
  const nodeMatch = matchByIds(nodes, (n) => String(n.domId ?? n.id), nodeSuffixes);
  const elBySuffix = new Map(nodeEls.map((el, i) => [nodeSuffixes[i], el]));
  if (nodes.length > 0 && nodeMatch.size < nodes.length / 2) return null;

  const edgeEls = [...svg.querySelectorAll('path[data-id], line[data-id]')];
  const edgeIds = edgeEls.map((el) => el.getAttribute('data-id') ?? '');
  const edgeMatch = matchByIds(edges, (e) => String(e.id ?? ''), edgeIds);

  const occurrences = new Map();
  return {
    kind: 'graph',
    nodes: nodes.map((n) => {
      const suffix = nodeMatch.get(n) ?? null;
      const el = suffix ? elBySuffix.get(suffix) : undefined;
      const content = el ? normalizeText(el.textContent) : normalizeText(String(n.label ?? ''));
      return { key: keyOf.get(String(n.id)), sig: `${content}|${n.shape ?? ''}`, suffix };
    }),
    edges: edges.map((e) => {
      const pair = `${keyOf.get(String(e.start)) ?? e.start}→${keyOf.get(String(e.end)) ?? e.end}`;
      const nth = occurrences.get(pair) ?? 0;
      occurrences.set(pair, nth + 1);
      return {
        key: `${pair}#${nth}`,
        sig: `${normalizeText(String(e.label ?? ''))}|${e.type ?? ''}|${e.stroke ?? ''}`,
        dataId: edgeMatch.get(e) ?? null,
      };
    }),
  };
}

function sequenceModel(db) {
  const messages = db.getMessages();
  const actors = typeof db.getActors === 'function' ? db.getActors() : new Map();
  return {
    kind: 'sequence',
    messages: messages.map((m, index) => ({
      index,
      from: String(m.from ?? ''),
      to: String(m.to ?? ''),
      type: Number(m.type),
      sig: `${m.type}|${m.from ?? ''}|${m.to ?? ''}|${normalizeText(String(m.message ?? ''))}`,
    })),
    actors: [...actors.entries()].map(([key, a]) => ({ key, sig: `${a.description ?? ''}|${a.type ?? ''}` })),
  };
}

function extractModel(diagram, svg, prefix) {
  const db = diagram.db;
  if (db && typeof db.getData === 'function') {
    const data = db.getData();
    if (Array.isArray(data?.nodes) && Array.isArray(data?.edges)) return graphModel(diagram.type, data, svg, prefix);
  }
  if (diagram.type === 'sequence' && db && typeof db.getMessages === 'function') return sequenceModel(db);
  return null;
}

async function renderSource(text, renderId) {
  const result = { renderId, svg: undefined, error: undefined, model: null, labels: [] };
  try {
    result.svg = (await mermaid.render(renderId, text)).svg;
  } catch (error) {
    result.error = messageOf(error);
    document.getElementById(`d${renderId}`)?.remove();
    document.getElementById(`i${renderId}`)?.remove();
    return result;
  }
  const template = document.createElement('template');
  template.innerHTML = result.svg;
  const svg = template.content.querySelector('svg');
  if (!svg) return result;
  result.labels = labelElements(svg).map((el) => normalizeText(el.textContent));
  try {
    // 図の内部データは次の解析で上書きされることがあるので、すぐに必要な情報だけ取り出す
    const diagram = await mermaid.mermaidAPI.getDiagramFromText(text);
    result.model = extractModel(diagram, svg, `${renderId}-`);
  } catch {
    result.model = null; // 構造を取り出せない図はラベル比較にフォールバックする
  }
  return result;
}

// -----------------------------------------------------------------------------
// 差分の計算と色分け

function countsText(name, c) {
  const parts = [];
  if (c.added) parts.push(`+${c.added}`);
  if (c.removed) parts.push(`−${c.removed}`);
  if (c.changed) parts.push(`~${c.changed}`);
  return parts.length ? `${name} ${parts.join(' ')}` : null;
}

/** キーで対応付けて、追加・削除・変更（sig が違う）を判定する */
function diffKeyed(before, after) {
  const b = new Map();
  for (const item of before) if (!b.has(item.key)) b.set(item.key, item);
  const a = new Map();
  for (const item of after) if (!a.has(item.key)) a.set(item.key, item);
  const result = { before: new Map(), after: new Map(), counts: { added: 0, removed: 0, changed: 0 } };
  for (const item of after) {
    const old = b.get(item.key);
    if (!old) {
      result.after.set(item, 'added');
      result.counts.added++;
    } else if (old.sig !== item.sig) {
      result.after.set(item, 'changed');
      result.before.set(old, 'changed');
      result.counts.changed++;
    }
  }
  for (const item of before) {
    if (!a.has(item.key)) {
      result.before.set(item, 'removed');
      result.counts.removed++;
    }
  }
  return result;
}

/** 系列の LCS。各要素が両方に残ったかを返す */
function lcs(a, b) {
  const n = a.length;
  const m = b.length;
  const keepA = new Array(n).fill(false);
  const keepB = new Array(m).fill(false);
  if (n * m > 4_000_000) return { a: keepA, b: keepB };
  const dp = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      dp[i][j] = a[i] === b[j] ? dp[i + 1][j + 1] + 1 : Math.max(dp[i + 1][j], dp[i][j + 1]);
    }
  }
  for (let i = 0, j = 0; i < n && j < m; ) {
    if (a[i] === b[j]) {
      keepA[i++] = true;
      keepB[j++] = true;
    } else if (dp[i + 1][j] >= dp[i][j + 1]) i++;
    else j++;
  }
  return { a: keepA, b: keepB };
}

const PALETTE = {
  added: { fill: '#dafbe1', stroke: '#1a7f37', text: '#116329', bg: '#aceebb' },
  removed: { fill: '#ffebe9', stroke: '#cf222e', text: '#a40e26', bg: '#ffcecb' },
  changed: { fill: '#fff8c5', stroke: '#bf8700', text: '#7d4e00', bg: '#fae17d' },
};

function setStyle(el, prop, value) {
  el.style.setProperty(prop, value, 'important');
}

function paintShape(group, status) {
  const p = PALETTE[status];
  group.classList.add(`mkd-${status}`);
  for (const shape of group.querySelectorAll('rect, polygon, circle, ellipse, path, line')) {
    if (shape.closest('foreignObject, .label, .edgeLabel')) continue;
    const isStroke = shape.tagName === 'line' || shape.tagName === 'path';
    if (!isStroke || (shape.getAttribute('fill') !== 'none' && !shape.classList.contains('divider'))) {
      setStyle(shape, 'fill', p.fill);
    }
    setStyle(shape, 'stroke', p.stroke);
    setStyle(shape, 'stroke-width', '2.5px');
    if (status === 'removed') setStyle(shape, 'stroke-dasharray', '6 3');
  }
  if (status === 'removed') {
    for (const label of group.querySelectorAll('foreignObject span, foreignObject div, text')) {
      setStyle(label, 'text-decoration', 'line-through');
    }
  }
}

function paintLine(line, status) {
  const p = PALETTE[status];
  line.classList.add(`mkd-${status}`);
  setStyle(line, 'stroke', p.stroke);
  setStyle(line, 'stroke-width', '3px');
  if (status === 'removed') setStyle(line, 'stroke-dasharray', '6 4');
}

function paintLabel(label, status) {
  const p = PALETTE[status];
  if (label.tagName.toLowerCase() === 'text') {
    setStyle(label, 'fill', p.text);
    setStyle(label, 'font-weight', '700');
  } else {
    for (const box of label.querySelectorAll('div, span, p')) setStyle(box, 'background-color', p.bg);
    for (const t of label.querySelectorAll('text')) {
      setStyle(t, 'fill', p.text);
      setStyle(t, 'font-weight', '700');
    }
    for (const r of label.querySelectorAll('rect')) setStyle(r, 'fill', p.bg);
  }
  if (status === 'removed') setStyle(label, 'text-decoration', 'line-through');
}

function indexIds(svg) {
  const byId = new Map();
  for (const el of svg.querySelectorAll('[id]')) byId.set(el.id, el);
  const byDataId = new Map();
  for (const el of svg.querySelectorAll('[data-id]')) {
    const id = el.getAttribute('data-id') ?? '';
    byDataId.set(id, [...(byDataId.get(id) ?? []), el]);
  }
  return { byId, byDataId };
}

const NO_CHANGE = '構造の変化はありません（書式や配置のみの変更）';

function graphDiff(before, after) {
  const nodes = diffKeyed(before.nodes, after.nodes);
  const edges = diffKeyed(before.edges, after.edges);
  const painter = (nodeStatus, edgeStatus) => (svg, placeId) => {
    const { byId, byDataId } = indexIds(svg);
    for (const [node, status] of nodeStatus) {
      const el = node.suffix ? byId.get(`${placeId}-${node.suffix}`) : undefined;
      if (el) paintShape(el, status);
    }
    for (const [edge, status] of edgeStatus) {
      for (const el of edge.dataId ? (byDataId.get(edge.dataId) ?? []) : []) {
        if (el.tagName === 'path' || el.tagName === 'line') paintLine(el, status);
        else paintLabel(el, status);
      }
    }
  };
  const parts = [countsText('ノード', nodes.counts), countsText('エッジ', edges.counts)].filter(Boolean);
  return {
    summary: parts.length ? parts.join(' ／ ') : NO_CHANGE,
    before: painter(nodes.before, edges.before),
    after: painter(nodes.after, edges.after),
  };
}

function seqDiff(before, after) {
  const keep = lcs(
    before.messages.map((m) => m.sig),
    after.messages.map((m) => m.sig),
  );
  const beforeStatus = new Map();
  const afterStatus = new Map();
  // 同じ送受信者の削除・追加が対になっていれば「変更」とみなす
  const removed = before.messages.filter((_, i) => !keep.a[i]);
  const added = after.messages.filter((_, i) => !keep.b[i]);
  const counts = { added: 0, removed: 0, changed: 0 };
  const usedAdded = new Set();
  for (const r of removed) {
    const partner = added.find((a) => !usedAdded.has(a.index) && a.from === r.from && a.to === r.to && a.type === r.type);
    if (partner) {
      usedAdded.add(partner.index);
      beforeStatus.set(r.index, 'changed');
      afterStatus.set(partner.index, 'changed');
      counts.changed++;
    } else {
      beforeStatus.set(r.index, 'removed');
      counts.removed++;
    }
  }
  for (const a of added) {
    if (!usedAdded.has(a.index)) {
      afterStatus.set(a.index, 'added');
      counts.added++;
    }
  }
  const actors = diffKeyed(before.actors, after.actors);

  const painter = (messageStatus, actorStatus) => (svg) => {
    const { byDataId } = indexIds(svg);
    for (const [index, status] of messageStatus) {
      for (const el of byDataId.get(`i${index}`) ?? []) {
        if (el.tagName === 'line' || el.tagName === 'path') {
          paintLine(el, status);
          // メッセージ文は線の直前に並ぶ text.messageText
          for (let prev = el.previousElementSibling; prev?.classList.contains('messageText'); prev = prev.previousElementSibling) {
            paintLabel(prev, status);
          }
        } else {
          paintShape(el, status);
          for (const t of el.querySelectorAll('text')) paintLabel(t, status);
        }
      }
    }
    for (const [actor, status] of actorStatus) {
      for (const el of byDataId.get(actor.key) ?? []) {
        if (el.tagName === 'line') paintLine(el, status);
        else {
          paintShape(el, status);
          for (const t of el.querySelectorAll('text')) paintLabel(t, status);
        }
      }
    }
  };
  const parts = [countsText('メッセージ', counts), countsText('参加者', actors.counts)].filter(Boolean);
  return {
    summary: parts.length ? parts.join(' ／ ') : NO_CHANGE,
    before: painter(beforeStatus, actors.before),
    after: painter(afterStatus, actors.after),
  };
}

/** 構造を取り出せない図向け: ラベル文字列の多重集合を比べる簡易差分 */
function labelDiff(before, after) {
  const unmatched = (from, against) => {
    const pool = new Map();
    for (const label of against) pool.set(label, (pool.get(label) ?? 0) + 1);
    return from.map((label) => {
      const left = pool.get(label) ?? 0;
      if (left > 0) {
        pool.set(label, left - 1);
        return false;
      }
      return true;
    });
  };
  const removed = unmatched(before, after);
  const added = unmatched(after, before);
  const painter = (flags, status) => (svg) => {
    labelElements(svg).forEach((el, i) => {
      if (flags[i]) paintLabel(el, status);
    });
  };
  const counts = { added: added.filter(Boolean).length, removed: removed.filter(Boolean).length, changed: 0 };
  const text = countsText('ラベル', counts);
  return {
    summary: text ? `${text}（ラベル文字列による簡易比較）` : 'ラベルの変化はありません（書式や配置のみの変更）',
    before: painter(removed, 'removed'),
    after: painter(added, 'added'),
  };
}

function computeDiff(before, after) {
  if (before.model?.kind === 'graph' && after.model?.kind === 'graph') return graphDiff(before.model, after.model);
  if (before.model?.kind === 'sequence' && after.model?.kind === 'sequence') return seqDiff(before.model, after.model);
  return labelDiff(before.labels, after.labels);
}

// -----------------------------------------------------------------------------
// 配置

let placeCounter = 0;

function el(tag, className, textContent) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (textContent !== undefined) node.textContent = textContent;
  return node;
}

function figure(rendered, source, paint, caption, className) {
  const fig = el('figure', `mm-fig ${className}`.trim());
  if (caption) fig.append(el('figcaption', undefined, caption));
  if (rendered.svg) {
    // 同じ図を複数のビューに置くので、SVG 内の id が衝突しないよう描画 id を置き換える
    const placeId = `${rendered.renderId}p${placeCounter++}`;
    const box = el('div', 'mm-svg');
    box.innerHTML = rendered.svg.split(rendered.renderId).join(placeId);
    const svg = box.querySelector('svg');
    if (svg && paint) paint(svg, placeId);
    fig.append(box);
  } else {
    fig.append(el('div', 'mm-error', `Mermaid の描画に失敗しました: ${rendered.error ?? '不明なエラー'}`));
    fig.append(el('pre', 'mm-source', source));
  }
  return fig;
}

function placeSlot(slot, prep, data) {
  const side = slot.dataset.side ?? 'inline';
  const { entry, before, after, diff } = prep;
  slot.replaceChildren();
  if (entry.before === entry.after) {
    if (after) slot.append(figure(after, entry.after ?? '', null, null, ''));
    return;
  }
  if (!before || entry.before === null) {
    if (after) slot.append(figure(after, entry.after ?? '', null, '追加された図', 'mm-added'));
    return;
  }
  if (!after || entry.after === null) {
    slot.append(figure(before, entry.before, null, '削除された図', 'mm-removed'));
    return;
  }
  const summary = el('div', 'mm-summary', `図の変更: ${diff?.summary ?? '構造を比較できませんでした'}`);
  if (side === 'before') {
    slot.append(summary, figure(before, entry.before, diff?.before ?? null, null, 'mm-changed mm-before'));
    return;
  }
  if (side === 'after') {
    slot.append(summary, figure(after, entry.after, diff?.after ?? null, null, 'mm-changed mm-after'));
    return;
  }
  const pair = el('div', 'mm-pair');
  pair.append(
    figure(before, entry.before, diff?.before ?? null, `変更前（${data.labels.before}）`, 'mm-changed mm-before'),
    figure(after, entry.after, diff?.after ?? null, `変更後（${data.labels.after}）`, 'mm-changed mm-after'),
  );
  slot.append(summary, pair);
  if (entry.sourceDiffHtml) {
    const details = el('details', 'mm-source-diff');
    details.append(el('summary', undefined, 'Mermaid ソースの差分'));
    const body = el('div');
    body.innerHTML = entry.sourceDiffHtml; // CLI がエスケープ済みで生成した HTML
    details.append(body);
    slot.append(details);
  }
}

async function prepare(index, entry) {
  const before = entry.before !== null ? await renderSource(entry.before, `mkdmm${index}b`) : null;
  const after =
    entry.after === entry.before ? before : entry.after !== null ? await renderSource(entry.after, `mkdmm${index}a`) : null;
  const diff = before?.svg && after?.svg && entry.before !== entry.after ? computeDiff(before, after) : null;
  return { entry, before, after, diff };
}

/** Mermaid を読み込めなかったときは、図のソースをそのまま見せる */
function showSourcesOnly(slots, data) {
  for (const slot of slots) {
    const entry = data.mermaid[Number(slot.dataset.mm)];
    if (!entry) continue;
    const side = slot.dataset.side ?? 'inline';
    const text = side === 'before' ? entry.before : side === 'after' ? entry.after : (entry.after ?? entry.before);
    slot.replaceChildren(
      el('div', 'mm-error', 'Mermaid を読み込めなかったため、図のソースを表示しています（オフラインの場合は --mermaid-js でローカルの mermaid.min.js を指定してください）'),
      el('pre', 'mm-source', text ?? ''),
    );
    if (side === 'inline' && entry.sourceDiffHtml) {
      const body = el('div');
      body.innerHTML = entry.sourceDiffHtml;
      slot.append(body);
    }
  }
}

async function setupMermaid(data) {
  const slots = [...document.querySelectorAll('.mm-slot')];
  if (slots.length === 0) return;
  if (typeof mermaid === 'undefined') {
    showSourcesOnly(slots, data);
    document.body.dataset.mermaid = 'unavailable';
    document.dispatchEvent(new CustomEvent('markv:mermaid-ready'));
    return;
  }
  mermaid.initialize({ startOnLoad: false, securityLevel: 'strict', theme: 'default', suppressErrorRendering: true });
  const cache = new Map();
  for (const slot of slots) {
    const index = Number(slot.dataset.mm);
    const entry = data.mermaid[index];
    if (!entry) continue;
    if (!cache.has(index)) cache.set(index, prepare(index, entry));
    try {
      placeSlot(slot, await cache.get(index), data);
    } catch (error) {
      slot.replaceChildren(el('div', 'mm-error', `図の差分表示に失敗しました: ${messageOf(error)}`));
    }
  }
  document.body.dataset.mermaid = 'done';
  // レビュー指摘（review.js）が図の中のハイライトを復元するための合図
  document.dispatchEvent(new CustomEvent('markv:mermaid-ready'));
}

function main() {
  const raw = document.getElementById('markv-data')?.textContent ?? '{}';
  /** @type {PageData} */
  const data = JSON.parse(raw);
  setupTabs();
  setupToggles();
  void setupMermaid(data);
}

main();
})();
