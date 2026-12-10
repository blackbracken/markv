// markv のレビュー指摘機能（ビルド不要のプレーンな JavaScript）。
// 差分の画面でテキストを選択して指摘をつけ、指摘と該当箇所を AI エージェント向けのプロンプトとして書き出す。
// 指摘はこのブラウザの localStorage にだけ保存し、外部には送信しない。
(() => {
'use strict';

/**
 * @typedef {[number, number]} LineRange
 * @typedef {{ view: string, start: number[], startOffset: number, end: number[], endOffset: number, textHash: string }} Anchor
 * @typedef {{
 *   side: 'old' | 'new' | 'both',
 *   quoteOld: string,
 *   quoteNew: string,
 *   oldFocus: LineRange | null,
 *   newFocus: LineRange | null,
 *   oldBlock: LineRange | null,
 *   newBlock: LineRange | null,
 *   newAfter: number | null,
 *   headings: string[],
 *   anchor: Anchor,
 * }} ReviewLocation
 * @typedef {ReviewLocation & { id: string, created: number, body: string, docHash: string }} ReviewComment
 * @typedef {{ sha: string, short: string, subject: string }} CommitRef
 * @typedef {{
 *   mode: 'diff' | 'view', file: string, oldPath: string, from: CommitRef | null, to: CommitRef | null,
 *   oldSource: string | null, newSource: string | null, storageKey: string,
 * }} ReviewData
 * mode が view のページは 1 つの版をそのまま表示する。その版は to（変更後）として扱う
 */

const VIEWS = ['inline', 'split', 'source'];

/** 変更前にしかない内容を表す要素 */
const OLD_MARK = 'del.d, .ln-del, .li-removed, .tr-removed, .blk-removed, .mm-before, .mm-removed';
/** 変更後にしかない内容を表す要素 */
const NEW_MARK = 'ins.a, .ln-ins, .li-added, .tr-added, .blk-added, .mm-after, .mm-added';
/** 選択テキストに含めない要素（行番号・バッジ・見出し的な補足など） */
const SKIP_TEXT =
  'td.no, .badge, .fold-ctl, style, script, figcaption, .mm-summary, .mm-error, [hidden], details.mm-source-diff > summary';
/** 空白だけのテキストを無視する親要素（HTML の整形用の改行など） */
const LAYOUT_PARENT =
  'section, .row, .cell, .md, ul, ol, table, thead, tbody, tr, blockquote, figure, svg, g, .mm-slot, .mm-pair, .mm-svg';
/** 選択テキストを組み立てるときに改行で区切る単位 */
const BLOCKISH = 'p, li, h1, h2, h3, h4, h5, h6, .ln, tr, pre, text, foreignObject, .footnote-def';

// -----------------------------------------------------------------------------
// 小さな道具

function el(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

function button(label, className, title) {
  const node = el('button', className, label);
  node.type = 'button';
  if (title) node.title = title;
  return node;
}

function closestElement(node) {
  if (!node) return null;
  return node.nodeType === Node.ELEMENT_NODE ? node : node.parentElement;
}

/**
 * ソース表の行で、変更後の行番号が入っているセルの位置。
 * 差分の表は「変更前の番号・変更前・変更後の番号・変更後」、1 つの版の表は「番号・内容」の並び
 */
function newNoCell(tr) {
  return tr.cells.length === 2 ? 0 : 2;
}

/** FNV-1a（内容が変わったかどうかの判定用） */
function hashText(text) {
  let hash = 0x811c9dc5;
  for (let i = 0; i < text.length; i++) {
    hash ^= text.charCodeAt(i);
    hash = Math.imul(hash, 0x01000193);
  }
  return (hash >>> 0).toString(16).padStart(8, '0');
}

/** "12-19" → [12, 19] */
function parseRange(value) {
  const match = /^(\d+)-(\d+)$/.exec(value ?? '');
  return match ? [Number(match[1]), Number(match[2])] : null;
}

function unionRange(a, b) {
  if (!a) return b;
  if (!b) return a;
  return [Math.min(a[0], b[0]), Math.max(a[1], b[1])];
}

function rangeText(range) {
  if (!range) return '（行番号不明）';
  return range[0] === range[1] ? `L${range[0]}` : `L${range[0]}-${range[1]}`;
}

function truncate(text, max) {
  return text.length > max ? `${text.slice(0, max)}…` : text;
}

// -----------------------------------------------------------------------------
// DOM 上の位置（再読み込み後にハイライトを復元するために使う）

function pathOf(node, root) {
  const path = [];
  for (let current = node; current !== root; current = current.parentNode) {
    const parent = current?.parentNode;
    if (!parent) return null;
    path.unshift(Array.prototype.indexOf.call(parent.childNodes, current));
  }
  return path;
}

function nodeAt(root, path) {
  if (!Array.isArray(path)) return null;
  let node = root;
  for (const index of path) {
    node = node?.childNodes[index];
    if (!node) return null;
  }
  return node;
}

// -----------------------------------------------------------------------------
// 選択範囲 → 指摘の位置

/** 範囲に含まれる、画面に表示されているテキストを切り出す */
function textPieces(range) {
  const root = range.commonAncestorContainer;
  const nodes = [];
  if (root.nodeType === Node.TEXT_NODE) {
    nodes.push(root);
  } else {
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      if (range.intersectsNode(node)) nodes.push(node);
    }
  }
  const pieces = [];
  for (const node of nodes) {
    const parent = node.parentElement;
    if (!parent || parent.closest(SKIP_TEXT) || parent.getClientRects().length === 0) continue;
    const value = node.nodeValue ?? '';
    const start = node === range.startContainer ? range.startOffset : 0;
    const end = node === range.endContainer ? range.endOffset : value.length;
    const text = value.slice(start, end);
    if (text === '' || (text.trim() === '' && parent.matches(LAYOUT_PARENT))) continue;
    pieces.push({ el: parent, text });
  }
  return pieces;
}

/**
 * テキストの断片が、変更前・変更後のどちらにあるものかを判定する。
 * kind: eq は両方にある内容、del は変更前にしかない内容、ins は変更後にしかない内容
 */
function classifyPiece(piece, isSourceView) {
  const td = piece.el.closest('table.sd td');
  if (td instanceof HTMLTableCellElement) {
    const tr = /** @type {HTMLTableRowElement} */ (td.parentElement);
    // Mermaid ソースの差分の行番号は図の中での行番号なので、ファイルの行番号としては使わない
    const lineNo = (index) => {
      const value = Number(tr.cells[index]?.textContent);
      return isSourceView && value > 0 ? value : null;
    };
    const single = tr.cells.length === 2;
    return {
      ...piece,
      column: td.cellIndex === 1 && !single ? 'old' : 'new',
      kind: td.classList.contains('del') ? 'del' : td.classList.contains('ins') ? 'ins' : 'eq',
      row: piece.el.closest('.row'),
      tr,
      oldNo: single ? null : lineNo(0),
      newNo: lineNo(newNoCell(tr)),
    };
  }
  const row = piece.el.closest('.row');
  const cell = piece.el.closest('.cell');
  let kind = 'eq';
  if (row?.classList.contains('st-added')) kind = 'ins';
  else if (row?.classList.contains('st-removed')) kind = 'del';
  else if (piece.el.closest(OLD_MARK)) kind = 'del';
  else if (piece.el.closest(NEW_MARK)) kind = 'ins';
  const column = cell ? (cell.classList.contains('old') ? 'old' : 'new') : null;
  return { ...piece, column, kind, row, tr: null, oldNo: null, newNo: null };
}

/** 断片をつないで選択テキストにする（段落や行の境目は改行、表のセルの境目は「 | 」） */
function joinPieces(pieces) {
  let out = '';
  let prevBlock = null;
  let prevCell = null;
  for (const piece of pieces) {
    const block = piece.el.closest(BLOCKISH);
    const cell = piece.el.closest('td, th');
    if (out !== '') {
      if (block !== prevBlock) out += '\n';
      else if (cell !== prevCell) out += ' | ';
    }
    out += piece.text;
    prevBlock = block;
    prevCell = cell;
  }
  return out
    .split('\n')
    .map((line) => line.replace(/\s+$/, ''))
    .filter((line, i, all) => line !== '' || (i > 0 && all[i - 1] !== ''))
    .join('\n')
    .trim();
}

/** 描画結果と Markdown ソースを突き合わせるために、記法の記号や空白を取り除く */
function squash(text) {
  return text
    .normalize('NFKC')
    .replace(/[\s*_~`#>|\\[\]()!<"'=+\-:.,;、。・「」]/g, '')
    .toLowerCase();
}

/** ブロックの行範囲のうち、選択テキストが書かれている行に絞り込む（見つからなければブロック全体） */
function narrow(lines, block, quote) {
  if (!block || !quote) return block;
  let joined = '';
  const owner = [];
  for (let no = block[0]; no <= Math.min(block[1], lines.length); no++) {
    const squashed = squash(lines[no - 1] ?? '');
    joined += squashed;
    for (let k = 0; k < squashed.length; k++) owner.push(no);
  }
  let found = null;
  let from = 0;
  for (const part of quote.split('\n').map(squash)) {
    if (part === '') continue;
    let at = joined.indexOf(part, from);
    if (at === -1) at = joined.indexOf(part);
    if (at === -1) continue;
    found = unionRange(found, [owner[at], owner[at + part.length - 1]]);
    from = at + part.length;
  }
  return found ?? block;
}

/** 指定行の時点での見出しの階層（一覧で指摘の場所を示すのに使う） */
function headingPath(lines, lineNo) {
  const levels = [];
  let fence = null;
  let start = 0;
  if (lines[0] === '---') {
    const close = lines.indexOf('---', 1);
    if (close > 0) start = close + 1;
  }
  for (let i = start; i < Math.min(lineNo, lines.length); i++) {
    const line = lines[i];
    const open = /^ {0,3}(`{3,}|~{3,})[ \t]*([^\s`]*)/.exec(line);
    if (fence) {
      if (open && open[1][0] === fence[0] && open[1].length >= fence.length && open[2] === '') fence = null;
      continue;
    }
    if (open) {
      fence = open[1];
      continue;
    }
    const heading = /^ {0,3}(#{1,6})[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$/.exec(line);
    if (heading && heading[2] !== '') {
      levels.length = heading[1].length - 1;
      levels[heading[1].length - 1] = heading[2];
    }
  }
  return levels.filter(Boolean);
}

/** 変更後に存在しない内容について、変更後で直前にある行の番号（なければ 0 = ファイルの先頭） */
function previousNewLine(view, element, isSourceView) {
  if (!element) return 0;
  const candidates = [...view.querySelectorAll(isSourceView ? 'table.sd tr' : '.row')];
  for (let i = candidates.indexOf(element) - 1; i >= 0; i--) {
    const candidate = candidates[i];
    const line = isSourceView
      ? Number(candidate.cells?.[newNoCell(candidate)]?.textContent)
      : parseRange(candidate.getAttribute('data-nl'))?.[1];
    if (line) return line;
  }
  return 0;
}

/**
 * 選択範囲から、指摘の位置（変更前・変更後の行番号、選択テキスト、該当箇所の抜粋）を求める
 * @returns {ReviewLocation | null}
 */
function locate(range, docs) {
  const view = closestElement(range.startContainer)?.closest('main .view');
  if (!(view instanceof HTMLElement) || closestElement(range.endContainer)?.closest('main .view') !== view) return null;
  const viewName = view.dataset.view ?? 'inline';
  const isSourceView = viewName === 'source';
  let pieces = textPieces(range).map((piece) => classifyPiece(piece, isSourceView));
  // 左右に並んだ表示では、選択を始めた側の列だけを対象にする
  const column = pieces.find((p) => p.column)?.column;
  if (column) pieces = pieces.filter((p) => !p.column || p.column === column);
  if (!pieces.some((p) => p.text.trim() !== '')) return null;

  const kinds = new Set(pieces.map((p) => p.kind));
  const side = kinds.has('del') && kinds.has('ins') ? 'both' : kinds.has('del') ? 'old' : 'new';
  const oldPieces = pieces.filter((p) => p.kind !== 'ins');
  const newPieces = pieces.filter((p) => p.kind !== 'del');
  const quoteOld = side === 'new' ? '' : joinPieces(oldPieces);
  const quoteNew = side === 'old' ? '' : joinPieces(newPieces);

  let oldFocus = null;
  let newFocus = null;
  let oldBlock = null;
  let newBlock = null;
  if (isSourceView) {
    const lineRange = (list, key) => list.reduce((acc, p) => (p[key] ? unionRange(acc, [p[key], p[key]]) : acc), null);
    if (side !== 'new') oldFocus = lineRange(oldPieces, 'oldNo');
    if (side !== 'old') newFocus = lineRange(newPieces, 'newNo');
    oldBlock = oldFocus;
    // 変更前の行を選んだときは、同じ行に並んでいる変更後の行を対応位置とする（一覧の並び順に使う）
    newBlock = newFocus ?? lineRange(pieces, 'newNo');
  } else {
    const rowRange = (p, attr) => parseRange(p.row?.getAttribute(attr));
    if (side !== 'new') oldBlock = oldPieces.reduce((acc, p) => unionRange(acc, rowRange(p, 'data-ol')), null);
    newBlock = (side === 'old' ? pieces : newPieces).reduce((acc, p) => unionRange(acc, rowRange(p, 'data-nl')), null);
    if (side !== 'new') oldFocus = narrow(docs.oldLines, oldBlock, quoteOld);
    if (side !== 'old') newFocus = narrow(docs.newLines, newBlock, quoteNew);
  }
  if (!oldBlock && !newBlock) return null;

  const first = pieces[0];
  const newAfter = newBlock ? null : previousNewLine(view, isSourceView ? first.tr : first.row, isSourceView);
  const headings =
    side === 'old'
      ? headingPath(docs.oldLines, (oldFocus ?? oldBlock)?.[0] ?? 0)
      : headingPath(docs.newLines, (newFocus ?? newBlock)?.[0] ?? 0);
  const start = pathOf(range.startContainer, view);
  const end = pathOf(range.endContainer, view);
  if (!start || !end) return null;
  return {
    side,
    quoteOld,
    quoteNew,
    oldFocus,
    newFocus,
    oldBlock,
    newBlock,
    newAfter,
    headings,
    anchor: {
      view: viewName,
      start,
      startOffset: range.startOffset,
      end,
      endOffset: range.endOffset,
      textHash: hashText(range.toString()),
    },
  };
}

function rangeFromAnchor(anchor) {
  if (!anchor || !VIEWS.includes(anchor.view)) return null;
  const view = [...document.querySelectorAll('main .view')].find((v) => v instanceof HTMLElement && v.dataset.view === anchor.view);
  if (!view) return null;
  const start = nodeAt(view, anchor.start);
  const end = nodeAt(view, anchor.end);
  if (!start || !end) return null;
  try {
    const range = document.createRange();
    range.setStart(start, anchor.startOffset);
    range.setEnd(end, anchor.endOffset);
    // 再生成で内容が変わっていれば別の場所を指してしまうので、テキストが一致するときだけ使う
    return hashText(range.toString()) === anchor.textHash ? range : null;
  } catch {
    return null;
  }
}

// -----------------------------------------------------------------------------
// 指摘の表示用テキスト

/**
 * 指摘の対象（コミットと行番号）。変更前にしかない内容（削除された内容など）への指摘だけ、変更前のコミットで示す
 * @param {{ from: string, to: string }} names
 */
function targetLabel(c, names) {
  return c.side === 'old'
    ? `${names.from} ${rangeText(c.oldFocus ?? c.oldBlock)}`
    : `${names.to} ${rangeText(c.newFocus ?? c.newBlock)}`;
}

/** 対象のコミットでの選択テキスト */
function quoteOf(c) {
  return c.side === 'old' ? c.quoteOld : c.quoteNew;
}

/** @param {ReviewData} review */
function commitNames(review) {
  return { from: review.from?.short ?? '変更前', to: review.to?.short ?? '作業ツリー' };
}

function sortKey(c) {
  return c.newFocus?.[0] ?? c.newBlock?.[0] ?? (c.newAfter ?? 0) + 0.5;
}

function sortComments(comments) {
  return [...comments].sort((a, b) => sortKey(a) - sortKey(b) || a.created - b.created);
}

// -----------------------------------------------------------------------------
// プロンプトの組み立て

function longestRun(text, ch) {
  let longest = 0;
  let current = 0;
  for (const c of text) {
    current = c === ch ? current + 1 : 0;
    longest = Math.max(longest, current);
  }
  return longest;
}

/** 中身にフェンスがあっても崩れないコードブロック */
function fenced(text, info = '') {
  const fence = '`'.repeat(Math.max(3, longestRun(text, '`') + 1));
  return [`${fence}${info}`, text, fence];
}

/**
 * @param {ReviewComment[]} comments 表示順に並べた指摘
 * @param {ReviewData} review
 */
function buildPrompt(comments, review) {
  const names = commitNames(review);
  const seen = review.mode === 'view' ? `${names.to} の内容` : `${names.from} → ${names.to} の変更`;
  const out = [
    `# ${review.file} のレビュー指摘`,
    '',
    `${seen}を見た上で、${comments.length}件の指摘をつけました。${comments.length > 1 ? 'それぞれ' : ''}回答、修正してください。`,
  ];
  comments.forEach((c, i) => {
    out.push(
      '',
      '---',
      '',
      `## 指摘 ${i + 1}`,
      '',
      `- 対象: ${targetLabel(c, names)}`,
      '',
      '**選択テキスト**',
      '',
      ...fenced(quoteOf(c), 'text'),
      '',
      '**指摘内容**',
      '',
      ...fenced(c.body, 'text'),
    );
  });
  return `${out.join('\n')}\n`;
}

// -----------------------------------------------------------------------------
// 保存

function openStore(key) {
  let storage = null;
  try {
    storage = window.localStorage;
    storage.getItem(key);
  } catch {
    storage = null; // 使えない環境では、開いている間だけ保持する
  }
  const isRange = (v) => v === null || (Array.isArray(v) && v.length === 2 && v.every(Number.isFinite));
  const valid = (c) =>
    c &&
    typeof c.id === 'string' &&
    typeof c.body === 'string' &&
    ['old', 'new', 'both'].includes(c.side) &&
    typeof c.quoteOld === 'string' &&
    typeof c.quoteNew === 'string' &&
    [c.oldFocus, c.newFocus, c.oldBlock, c.newBlock].every(isRange) &&
    Array.isArray(c.headings);
  return {
    available: storage !== null,
    /** @returns {ReviewComment[]} */
    load() {
      try {
        const parsed = JSON.parse(storage?.getItem(key) ?? '[]');
        return Array.isArray(parsed) ? parsed.filter(valid) : [];
      } catch {
        return [];
      }
    },
    save(comments) {
      try {
        if (comments.length === 0) storage?.removeItem(key);
        else storage?.setItem(key, JSON.stringify(comments));
      } catch {
        // 容量超過などで保存できなくても、表示中の指摘はそのまま使える
      }
    },
  };
}

// -----------------------------------------------------------------------------
// 画面

function revealRange(range) {
  for (const node of [range.startContainer, range.endContainer]) {
    const element = closestElement(node);
    const fold = element?.closest('tbody.fold');
    if (fold instanceof HTMLElement && fold.hidden) {
      fold.hidden = false;
      const ctl = fold.previousElementSibling;
      if (ctl instanceof HTMLElement && ctl.classList.contains('fold-ctl')) ctl.hidden = true;
    }
    const details = element?.closest('details');
    if (details instanceof HTMLDetailsElement) details.open = true;
  }
  if (range.getClientRects().length === 0 && document.body.classList.contains('only-changes')) {
    const only = document.getElementById('only-changes');
    if (only instanceof HTMLInputElement) only.click();
  }
}

function setup() {
  const raw = document.getElementById('markv-data')?.textContent ?? '{}';
  /** @type {ReviewData | undefined} */
  const review = JSON.parse(raw).review;
  const toggleButton = document.getElementById('comments-toggle');
  const countLabel = document.getElementById('comment-count');
  if (!review || !toggleButton) return;
  const names = commitNames(review);
  // 差分のページでは、選択した内容が変更前・変更後のどちらのものかを色で示す（1 つの版のページでは示さない）
  const quoteClass = (c) => (review.mode === 'view' ? 'cm-quote' : `cm-quote side-${c.side}`);

  const docs = { oldLines: (review.oldSource ?? '').split('\n'), newLines: (review.newSource ?? '').split('\n') };
  const docHash = hashText(review.oldSource ?? '') + hashText(review.newSource ?? '');
  const highlights = typeof CSS !== 'undefined' && 'highlights' in CSS && typeof Highlight === 'function';
  const store = openStore(review.storageKey);
  let comments = store.load();
  /** @type {Map<string, Range>} */
  const ranges = new Map();
  let activeId = null;
  /** @type {{ range: Range, location: ReviewLocation } | null} */
  let pending = null;
  let anchorsSettled = false;

  // ---- 選択範囲に出るボタン
  const addButton = button('＋ 指摘', 'cm-ui cm-add', '選択したテキストに指摘を追加 (c)');
  addButton.hidden = true;

  // ---- 指摘の入力
  const editor = el('div', 'cm-ui cm-editor');
  editor.hidden = true;
  editor.setAttribute('role', 'dialog');
  editor.setAttribute('aria-label', '指摘を追加');
  const editorLoc = el('div', 'cm-editor-loc');
  const editorQuote = el('div', 'cm-quote');
  const editorText = el('textarea');
  editorText.rows = 4;
  editorText.placeholder = '指摘内容';
  const editorSave = button('保存', 'primary', '保存 (⌘/Ctrl + Enter)');
  const editorExport = button('この指摘だけ出力', undefined, 'この指摘だけをプロンプトとして書き出す（保存はしない）');
  const editorCancel = button('キャンセル', undefined, 'キャンセル (Esc)');
  const editorActions = el('div', 'cm-actions');
  editorActions.append(editorCancel, editorExport, editorSave);
  editor.append(editorLoc, editorQuote, editorText, editorActions);

  // ---- 指摘の一覧
  const panel = el('aside', 'cm-ui cm-panel');
  panel.hidden = true;
  panel.setAttribute('aria-label', '指摘');
  const panelCount = el('span', 'count', '0');
  const panelClose = button('×', 'cm-close', '閉じる');
  const panelHead = el('div', 'cm-panel-head');
  panelHead.append(el('strong', undefined, '指摘'), panelCount);
  if (!store.available) {
    const warn = el('span', 'cm-warn', '保存不可');
    warn.title = 'このブラウザでは指摘を保存できないため、ページを閉じると消えます';
    panelHead.append(warn);
  }
  panelHead.append(panelClose);
  // 指摘がないときは、文章ではなく「テキストを選ぶと＋が出る」様子の図で使い方を示す
  const emptyNote = el('div', 'cm-empty');
  emptyNote.setAttribute('role', 'img');
  emptyNote.setAttribute('aria-label', 'テキストを選択して指摘を追加');
  const emptyDoc = el('div', 'cm-empty-doc');
  const selectedLine = el('span', 'cm-empty-line');
  selectedLine.append(el('span', 'cm-empty-sel'));
  emptyDoc.append(el('span', 'cm-empty-line'), selectedLine, el('span', 'cm-empty-line short'));
  emptyNote.append(emptyDoc, el('span', 'cm-empty-add', '＋ 指摘'));
  const list = el('ol', 'cm-list');
  const panelExport = button('Export as prompt', 'primary');
  const panelClear = button('すべて削除', 'danger');
  const panelFoot = el('div', 'cm-panel-foot');
  panelFoot.append(panelExport, panelClear);
  panel.append(panelHead, emptyNote, list, panelFoot);

  // ---- 書き出し
  const modal = el('div', 'cm-ui cm-modal');
  modal.hidden = true;
  const dialog = el('div', 'cm-dialog');
  dialog.setAttribute('role', 'dialog');
  dialog.setAttribute('aria-modal', 'true');
  dialog.setAttribute('aria-label', 'Export as prompt');
  const dialogHead = el('div', 'cm-dialog-head');
  const dialogClose = button('×', 'cm-close', '閉じる');
  dialogHead.append(el('strong', undefined, 'Export as prompt'), dialogClose);
  const exportText = el('textarea', 'cm-export');
  exportText.readOnly = true;
  exportText.spellcheck = false;
  const copyButton = button('コピー', 'primary');
  const downloadButton = button('.md で保存');
  const dialogActions = el('div', 'cm-actions');
  dialogActions.append(downloadButton, copyButton);
  dialog.append(dialogHead, exportText, dialogActions);
  modal.append(dialog);

  document.body.append(addButton, editor, panel, modal);

  // ---- 描画
  function updateHighlights() {
    if (!highlights) return;
    const normal = [];
    const active = [];
    for (const c of comments) {
      const range = ranges.get(c.id);
      if (range) (c.id === activeId ? active : normal).push(range);
    }
    CSS.highlights.set('mkd-comment', new Highlight(...normal));
    CSS.highlights.set('mkd-comment-active', new Highlight(...active));
  }

  function setPendingHighlight(range) {
    if (!highlights) return;
    if (range) CSS.highlights.set('mkd-pending', new Highlight(range));
    else CSS.highlights.delete('mkd-pending');
  }

  function commentItem(c, n) {
    const item = el('li', `cm-item${c.id === activeId ? ' active' : ''}`);
    item.dataset.id = c.id;
    const head = el('div', 'cm-item-head');
    head.append(el('span', 'cm-num', String(n)), el('span', 'cm-loc', targetLabel(c, names)));
    if (c.headings.length > 0) head.append(el('span', 'cm-sec', c.headings[c.headings.length - 1]));
    const warn = (label, detail) => {
      const chip = el('span', 'cm-warn', label);
      chip.title = detail;
      head.append(chip);
    };
    if (c.docHash !== docHash) warn('行ずれの可能性', '内容の異なる差分表示でつけた指摘のため、行番号がずれている可能性があります');
    else if (anchorsSettled && !ranges.has(c.id)) warn('位置不明', '画面上の位置を表示できません');
    const quote = el('div', quoteClass(c), truncate(quoteOf(c), 200));
    const body = el('div', 'cm-body', c.body);
    item.append(head, quote, body);

    const actions = el('div', 'cm-item-actions');
    const edit = button('編集');
    const remove = button('削除', 'danger');
    actions.append(edit, remove);
    item.append(actions);

    edit.addEventListener('click', () => {
      const area = el('textarea');
      area.value = c.body;
      area.rows = Math.min(10, Math.max(3, c.body.split('\n').length + 1));
      const save = button('保存', 'primary');
      const cancel = button('キャンセル');
      const row = el('div', 'cm-actions');
      row.append(cancel, save);
      body.replaceWith(area);
      actions.replaceWith(row);
      area.focus();
      const commit = () => {
        const value = area.value.trim();
        if (value === '') return;
        c.body = value;
        store.save(comments);
        render();
      };
      save.addEventListener('click', commit);
      cancel.addEventListener('click', render);
      area.addEventListener('keydown', (event) => {
        if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) commit();
        if (event.key === 'Escape') {
          event.stopPropagation();
          render();
        }
      });
    });
    remove.addEventListener('click', () => {
      if (!window.confirm(`指摘 ${n} を削除しますか？`)) return;
      comments = comments.filter((x) => x.id !== c.id);
      ranges.delete(c.id);
      store.save(comments);
      render();
    });
    item.addEventListener('click', (event) => {
      if (event.target instanceof Element && event.target.closest('button, textarea')) return;
      focusComment(c.id, true);
    });
    return item;
  }

  function render() {
    const sorted = sortComments(comments);
    const count = String(sorted.length);
    if (countLabel) countLabel.textContent = count;
    panelCount.textContent = count;
    panelExport.disabled = sorted.length === 0;
    panelClear.disabled = sorted.length === 0;
    emptyNote.hidden = sorted.length > 0;
    list.replaceChildren(...sorted.map((c, i) => commentItem(c, i + 1)));
    updateHighlights();
  }

  function setPanel(open) {
    panel.hidden = !open;
    document.body.classList.toggle('cm-panel-open', open);
    toggleButton.setAttribute('aria-expanded', String(open));
  }

  function focusComment(id, scrollDocument) {
    activeId = id;
    render();
    list.querySelector(`.cm-item[data-id="${CSS.escape(id)}"]`)?.scrollIntoView({ block: 'nearest' });
    const c = comments.find((x) => x.id === id);
    const range = ranges.get(id);
    if (!scrollDocument || !c || !range) return;
    const current = document.querySelector('main .view:not([hidden])');
    if (!(current instanceof HTMLElement) || current.dataset.view !== c.anchor.view) {
      const tab = [...document.querySelectorAll('.tabs [data-view]')].find(
        (b) => b instanceof HTMLElement && b.dataset.view === c.anchor.view,
      );
      if (tab instanceof HTMLElement) tab.click();
    }
    revealRange(range);
    const header = document.querySelector('header.top')?.getBoundingClientRect().height ?? 0;
    const rect = range.getBoundingClientRect();
    window.scrollTo({ top: window.scrollY + rect.top - header - 48, behavior: 'smooth' });
  }

  // ---- 選択と入力
  function hideAddButton() {
    addButton.hidden = true;
  }

  function refreshSelection() {
    if (!editor.hidden) return;
    const selection = document.getSelection();
    if (!selection || selection.rangeCount === 0 || selection.isCollapsed) return hideAddButton();
    const range = selection.getRangeAt(0);
    const location = locate(range, docs);
    if (!location) return hideAddButton();
    pending = { range: range.cloneRange(), location };
    const rects = range.getClientRects();
    const last = rects.length > 0 ? rects[rects.length - 1] : range.getBoundingClientRect();
    addButton.hidden = false;
    const left = Math.min(last.right, document.documentElement.clientWidth - addButton.offsetWidth - 8);
    addButton.style.left = `${window.scrollX + Math.max(8, left)}px`;
    addButton.style.top = `${window.scrollY + last.bottom + 6}px`;
  }

  function openEditor() {
    if (!pending) return;
    const { location } = pending;
    editorLoc.replaceChildren(el('span', 'cm-loc', targetLabel(location, names)));
    if (location.headings.length > 0) {
      editorLoc.append(el('span', 'cm-sec', location.headings[location.headings.length - 1]));
    }
    editorQuote.className = quoteClass(location);
    editorQuote.textContent = truncate(quoteOf(location), 300);
    editorText.value = '';
    editor.hidden = false;
    const width = editor.offsetWidth;
    const left = Math.min(addButton.offsetLeft, window.scrollX + document.documentElement.clientWidth - width - 16);
    editor.style.left = `${Math.max(window.scrollX + 8, left)}px`;
    editor.style.top = `${addButton.offsetTop}px`;
    hideAddButton();
    setPendingHighlight(pending.range);
    editorText.focus({ preventScroll: true });
  }

  function closeEditor() {
    editor.hidden = true;
    pending = null;
    setPendingHighlight(null);
  }

  function saveEditor() {
    const body = editorText.value.trim();
    if (!pending || body === '') {
      editorText.focus();
      return;
    }
    const id = `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 8)}`;
    comments.push({ ...pending.location, id, created: Date.now(), body, docHash });
    ranges.set(id, pending.range);
    store.save(comments);
    const first = comments.length === 1;
    closeEditor();
    document.getSelection()?.removeAllRanges();
    activeId = id;
    render();
    if (first) setPanel(true);
  }

  /** 入力中の指摘を保存せずに、その 1 件だけのプロンプトとして書き出す（入力欄は開いたまま残す） */
  function exportEditor() {
    const body = editorText.value.trim();
    if (!pending || body === '') {
      editorText.focus();
      return;
    }
    showExport(buildPrompt([{ ...pending.location, body }], review));
  }

  addButton.addEventListener('mousedown', (event) => event.preventDefault()); // 選択を解除させない
  addButton.addEventListener('click', openEditor);
  editorSave.addEventListener('click', saveEditor);
  editorExport.addEventListener('click', exportEditor);
  editorCancel.addEventListener('click', closeEditor);
  editorText.addEventListener('keydown', (event) => {
    if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();
      saveEditor();
    }
  });

  document.addEventListener('mouseup', (event) => {
    if (event.target instanceof Element && event.target.closest('.cm-ui')) return;
    setTimeout(refreshSelection, 0);
  });
  document.addEventListener('keyup', (event) => {
    if (event.shiftKey || event.key.startsWith('Arrow')) refreshSelection();
  });
  document.addEventListener('selectionchange', () => {
    if (document.getSelection()?.isCollapsed) hideAddButton();
  });
  window.addEventListener('resize', hideAddButton);

  // ハイライトされたテキストをクリックしたら、その指摘を一覧で示す
  document.addEventListener('click', (event) => {
    if (!(event.target instanceof Element) || event.target.closest('.cm-ui, button, a, summary, input')) return;
    if (!document.getSelection()?.isCollapsed) return;
    for (const c of sortComments(comments)) {
      const range = ranges.get(c.id);
      if (!range) continue;
      for (const rect of range.getClientRects()) {
        if (event.clientX >= rect.left && event.clientX <= rect.right && event.clientY >= rect.top && event.clientY <= rect.bottom) {
          setPanel(true);
          focusComment(c.id, false);
          return;
        }
      }
    }
  });

  // ---- 一覧と書き出し
  function showExport(text) {
    exportText.value = text;
    modal.hidden = false;
    copyButton.focus();
  }

  function closeExport() {
    modal.hidden = true;
    // 入力中の指摘から書き出したときは、続けて保存やキャンセルができるように入力欄へ戻す
    if (!editor.hidden) editorText.focus({ preventScroll: true });
  }

  function openExport() {
    const sorted = sortComments(comments);
    if (sorted.length === 0) return;
    showExport(buildPrompt(sorted, review));
  }

  /** 結果はボタンの表示を一時的に変えて示す */
  function flash(target, label) {
    const original = target.dataset.label ?? target.textContent ?? '';
    target.dataset.label = original;
    target.textContent = label;
    setTimeout(() => {
      target.textContent = original;
    }, 1500);
  }

  async function copyPrompt() {
    let copied = false;
    try {
      await navigator.clipboard.writeText(exportText.value);
      copied = true;
    } catch {
      exportText.focus();
      exportText.select();
      copied = document.execCommand('copy');
    }
    flash(copyButton, copied ? 'コピーしました ✓' : 'コピーできません');
  }

  function downloadPrompt() {
    const base = review.file.split('/').pop()?.replace(/\.(md|markdown)$/i, '') ?? 'review';
    const blob = new Blob([exportText.value], { type: 'text/markdown' });
    const link = document.createElement('a');
    link.href = URL.createObjectURL(blob);
    link.download = `review-${base.replace(/[\\/:*?"<>|\s]+/g, '_')}.md`;
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(link.href), 1000);
    flash(downloadButton, '保存しました ✓');
  }

  toggleButton.addEventListener('click', () => setPanel(panel.hidden));
  panelClose.addEventListener('click', () => setPanel(false));
  panelExport.addEventListener('click', openExport);
  panelClear.addEventListener('click', () => {
    if (comments.length === 0 || !window.confirm(`${comments.length} 件の指摘をすべて削除しますか？`)) return;
    comments = [];
    ranges.clear();
    activeId = null;
    store.save(comments);
    render();
  });
  copyButton.addEventListener('click', () => void copyPrompt());
  downloadButton.addEventListener('click', downloadPrompt);
  dialogClose.addEventListener('click', closeExport);
  modal.addEventListener('click', (event) => {
    if (event.target === modal) closeExport();
  });

  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape') {
      if (!modal.hidden) closeExport();
      else if (!editor.hidden) closeEditor();
      else if (!addButton.hidden) hideAddButton();
      return;
    }
    const target = event.target;
    if (event.metaKey || event.ctrlKey || event.altKey) return;
    if (target instanceof HTMLElement && (/^(TEXTAREA|SELECT|INPUT)$/.test(target.tagName) || target.isContentEditable)) return;
    if (event.key === 'c' && !addButton.hidden) {
      event.preventDefault();
      openEditor();
    }
  });

  // ---- 保存されていた指摘のハイライトを復元する（Mermaid の図は描画が終わってから）
  function restoreAnchors() {
    for (const c of comments) {
      if (ranges.has(c.id) || c.docHash !== docHash) continue;
      const range = rangeFromAnchor(c.anchor);
      if (range) ranges.set(c.id, range);
    }
    render();
  }
  const settle = () => {
    anchorsSettled = true;
    restoreAnchors();
  };
  if (!document.querySelector('.mm-slot') || document.body.dataset.mermaid) settle();
  else {
    restoreAnchors();
    document.addEventListener('markv:mermaid-ready', settle, { once: true });
  }
  if (comments.length > 0) setPanel(true);
}

setup();
})();
