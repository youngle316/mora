const API_BASE = 'http://127.0.0.1:27123/api/v1';

const state = {
  connected: false,
  saving: false,
  extracted: null,
  existingPages: [],
  existingMatch: null,
  savedTitle: '',
  favorite: false,
  today: new Date().toISOString().slice(0, 10),
  attributes: [] // [{ key, type, value, custom }]
};

const els = {
  statusPill: document.getElementById('statusPill'),
  statusText: document.getElementById('statusText'),
  offlineBanner: document.getElementById('offlineBanner'),
  retryBtn: document.getElementById('retryBtn'),
  existingBanner: document.getElementById('existingBanner'),
  existingTitle: document.getElementById('existingTitle'),
  openExistingBtn: document.getElementById('openExistingBtn'),
  formArea: document.getElementById('formArea'),
  footerBar: document.getElementById('footerBar'),
  titleInput: document.getElementById('titleInput'),
  urlPreview: document.getElementById('urlPreview'),
  cleanedBadge: document.getElementById('cleanedBadge'),
  typeSelect: document.getElementById('typeSelect'),
  statusSelect: document.getElementById('statusSelect'),
  favBtn: document.getElementById('favBtn'),
  attrsList: document.getElementById('attrsList'),
  addAttrBtn: document.getElementById('addAttrBtn'),
  relatedInput: document.getElementById('relatedInput'),
  relatedSuggestions: document.getElementById('relatedSuggestions'),
  selectionGroup: document.getElementById('selectionGroup'),
  selectionInput: document.getElementById('selectionInput'),
  clearSelectionBtn: document.getElementById('clearSelectionBtn'),
  toggleSummaryBtn: document.getElementById('toggleSummaryBtn'),
  summaryWrap: document.getElementById('summaryWrap'),
  summaryInput: document.getElementById('summaryInput'),
  noteInput: document.getElementById('noteInput'),
  linkJournalChk: document.getElementById('linkJournalChk'),
  includeContentChk: document.getElementById('includeContentChk'),
  includeContentLabel: document.getElementById('includeContentLabel'),
  saveBtn: document.getElementById('saveBtn'),
  saveBtnText: document.getElementById('saveBtnText'),
  saveOpenBtn: document.getElementById('saveOpenBtn'),
  successView: document.getElementById('successView'),
  successHeading: document.getElementById('successHeading'),
  successDetail: document.getElementById('successDetail'),
  openSavedBtn: document.getElementById('openSavedBtn'),
  backToEditBtn: document.getElementById('backToEditBtn')
};

function setConnectionStatus(ok, label) {
  state.connected = ok;
  els.statusPill.classList.toggle('is-ok', ok);
  els.statusPill.classList.toggle('is-err', !ok);
  els.statusText.textContent = label;
  els.offlineBanner.classList.toggle('hidden', ok);
  updateSaveButtons();
}

function updateSaveButtons() {
  const disabled = !state.connected || state.saving;
  els.saveBtn.disabled = disabled;
  els.saveOpenBtn.disabled = disabled;
  if (state.saving) {
    els.saveBtnText.textContent = '保存中…';
  } else if (state.existingMatch) {
    els.saveBtnText.textContent = '更新 / 追加';
  } else {
    els.saveBtnText.textContent = '保存到 Mora';
  }
}

function setFavorite(val) {
  state.favorite = Boolean(val);
  els.favBtn.classList.toggle('is-active', state.favorite);
  els.favBtn.setAttribute('aria-pressed', String(state.favorite));
}

function buildInitialAttributes(extracted) {
  const rows = [];
  if (extracted.author) rows.push({ key: 'Author', type: 'text', value: extracted.author, custom: false });
  if (extracted.siteName) rows.push({ key: 'Source', type: 'text', value: extracted.siteName, custom: false });
  if (extracted.published) rows.push({ key: 'Published', type: 'date', value: extracted.published, custom: false });
  rows.push({ key: 'Date', type: 'date', value: state.today, custom: false });
  if (extracted.readingTime) rows.push({ key: 'Reading Time', type: 'text', value: extracted.readingTime, custom: false });
  return rows;
}

function renderAttributes() {
  els.attrsList.innerHTML = '';
  state.attributes.forEach((attr, idx) => {
    const row = document.createElement('div');
    row.className = attr.custom ? 'attr-row is-custom' : 'attr-row';

    const keyInput = document.createElement('input');
    keyInput.className = 'input attr-key-input';
    keyInput.type = 'text';
    keyInput.placeholder = 'Key';
    keyInput.value = attr.key;
    keyInput.addEventListener('input', () => {
      state.attributes[idx].key = keyInput.value;
    });
    row.appendChild(keyInput);

    if (attr.custom) {
      const typeSel = document.createElement('select');
      typeSel.className = 'select attr-type-select';
      for (const [val, text] of [['text', 'Text'], ['select', 'Tag'], ['date', 'Date'], ['url', 'URL'], ['page_ref', 'Link']]) {
        const opt = document.createElement('option');
        opt.value = val;
        opt.textContent = text;
        if (attr.type === val) opt.selected = true;
        typeSel.appendChild(opt);
      }
      typeSel.addEventListener('change', () => {
        state.attributes[idx].type = typeSel.value;
      });
      row.appendChild(typeSel);
    }

    const valInput = document.createElement('input');
    valInput.className = 'input attr-val-input';
    valInput.type = 'text';
    valInput.placeholder = attr.type === 'date' ? 'YYYY-MM-DD' : 'Value';
    valInput.value = attr.value;
    valInput.addEventListener('input', () => {
      state.attributes[idx].value = valInput.value;
    });
    row.appendChild(valInput);

    const delBtn = document.createElement('button');
    delBtn.className = 'attr-del';
    delBtn.type = 'button';
    delBtn.title = '移除属性';
    delBtn.textContent = '×';
    delBtn.addEventListener('click', () => {
      state.attributes.splice(idx, 1);
      renderAttributes();
    });
    row.appendChild(delBtn);

    els.attrsList.appendChild(row);
  });
}

function applyExistingMatch(existing) {
  state.existingMatch = existing;
  if (!existing) {
    els.existingBanner.classList.add('hidden');
    updateSaveButtons();
    return;
  }
  els.existingTitle.textContent = existing.title;
  els.existingBanner.classList.remove('hidden');
  els.titleInput.value = existing.title;
  setFavorite(existing.isFavorite);

  // Merge existing attributes onto the form so editing is lossless
  const attrs = existing.attributes || [];
  const merged = [];
  for (const a of attrs) {
    const lk = (a.key || '').toLowerCase();
    if (lk === 'type') {
      ensureSelectOption(els.typeSelect, a.value);
      els.typeSelect.value = a.value;
    } else if (lk === 'status') {
      ensureSelectOption(els.statusSelect, a.value);
      els.statusSelect.value = a.value;
    } else if (lk === 'related') {
      els.relatedInput.value = a.value;
    } else if (lk === 'url') {
      continue;
    } else {
      merged.push({ key: a.key, type: a.type || 'text', value: a.value, custom: false });
    }
  }
  if (merged.length > 0) {
    state.attributes = merged;
    renderAttributes();
  }
  updateSaveButtons();
}

function ensureSelectOption(selectEl, value) {
  if (!value) return;
  const exists = [...selectEl.options].some((o) => o.value === value);
  if (!exists) {
    const opt = document.createElement('option');
    opt.value = value;
    opt.textContent = value;
    selectEl.appendChild(opt);
  }
}

async function loadPrefs() {
  try {
    const stored = await chrome.storage.local.get(['linkToJournal', 'includeContent']);
    if (typeof stored.linkToJournal === 'boolean') {
      els.linkJournalChk.checked = stored.linkToJournal;
    }
    if (typeof stored.includeContent === 'boolean') {
      els.includeContentChk.checked = stored.includeContent;
    }
  } catch {
    // ignore storage errors
  }
}

async function savePrefs() {
  try {
    await chrome.storage.local.set({
      linkToJournal: els.linkJournalChk.checked,
      includeContent: els.includeContentChk.checked
    });
  } catch {
    // ignore
  }
}

async function extractCurrentTab() {
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  if (!tab || !tab.id) {
    return { title: '', url: '', rawUrl: '', type: 'Article', blocks: [], blockCount: 0 };
  }

  const fallback = {
    title: tab.title || '',
    url: tab.url || '',
    rawUrl: tab.url || '',
    removedParams: [],
    type: 'Article',
    author: '',
    siteName: '',
    published: '',
    description: '',
    imageUrl: '',
    readingTime: '',
    selection: '',
    blocks: [],
    blockCount: 0
  };

  if (!tab.url || /^(chrome|chrome-extension|edge|about|devtools):/i.test(tab.url)) {
    return fallback;
  }

  try {
    const results = await chrome.scripting.executeScript({
      target: { tabId: tab.id },
      files: ['Readability.js', 'extractor.js']
    });
    if (results && results[0] && results[0].result) {
      return { ...fallback, ...results[0].result };
    }
  } catch {
    // Restricted pages (Chrome Web Store, PDF viewer) fall back to tab title + URL
  }
  return fallback;
}

async function connectAndFetchMeta(urlStr) {
  try {
    const healthResp = await fetch(`${API_BASE}/health`, { method: 'GET' });
    if (!healthResp.ok) throw new Error('health failed');
    const health = await healthResp.json();
    if (!health.ok) throw new Error('health not ok');
    setConnectionStatus(true, health.version ? `Mora v${health.version}` : '已连接');

    const metaResp = await fetch(`${API_BASE}/meta?url=${encodeURIComponent(urlStr || '')}`);
    if (metaResp.ok) {
      const meta = await metaResp.json();
      if (meta.today) {
        state.today = meta.today;
        const dateAttr = state.attributes.find((a) => a.key.toLowerCase() === 'date');
        if (dateAttr && !state.existingMatch) {
          dateAttr.value = meta.today;
          renderAttributes();
        }
      }
      state.existingPages = Array.isArray(meta.pages) ? meta.pages : [];
      if (meta.existing) {
        applyExistingMatch(meta.existing);
      }
    }
  } catch {
    setConnectionStatus(false, 'Mora 未运行');
  }
}

function normalizeRelatedValue(raw) {
  const parts = (raw || '')
    .split(/[,，]/)
    .map((s) => s.trim())
    .filter(Boolean)
    .map((s) => (s.startsWith('[[') && s.endsWith(']]') ? s : `[[${s.replace(/^\[+|\]+$/g, '')}]]`));
  return [...new Set(parts)].join(', ');
}

function collectAttributesPayload() {
  const attrs = [
    { key: 'Type', type: 'select', value: els.typeSelect.value },
    { key: 'Status', type: 'select', value: els.statusSelect.value }
  ];
  const cleanUrl = state.extracted?.url || '';
  if (cleanUrl) {
    attrs.push({ key: 'URL', type: 'url', value: cleanUrl });
  }
  for (const row of state.attributes) {
    const k = (row.key || '').trim();
    const v = (row.value || '').trim();
    if (!k || !v) continue;
    const lk = k.toLowerCase();
    if (lk === 'type' || lk === 'status' || lk === 'url' || lk === 'related') continue;
    attrs.push({ key: k, type: row.type || 'text', value: v });
  }
  const relatedVal = normalizeRelatedValue(els.relatedInput.value);
  if (relatedVal) {
    attrs.push({ key: 'Related', type: 'page_ref', value: relatedVal });
  }
  return attrs;
}

async function submitClip(openInMora) {
  if (!state.connected || state.saving) return;
  const title = els.titleInput.value.trim();
  if (!title && !state.extracted?.url) {
    els.titleInput.focus();
    return;
  }

  state.saving = true;
  updateSaveButtons();

  const payload = {
    title,
    url: state.extracted?.url || '',
    rawUrl: state.extracted?.rawUrl || '',
    attributes: collectAttributesPayload(),
    description: els.summaryInput.value.trim(),
    siteName: state.extracted?.siteName || '',
    author: state.extracted?.author || '',
    imageUrl: state.extracted?.imageUrl || '',
    selection: els.selectionInput.value.trim(),
    note: els.noteInput.value.trim(),
    includeContent: els.includeContentChk.checked,
    blocks: els.includeContentChk.checked ? (state.extracted?.blocks || []) : [],
    linkToJournal: els.linkJournalChk.checked,
    favorite: state.favorite,
    openInMora: Boolean(openInMora)
  };

  try {
    const resp = await fetch(`${API_BASE}/clip`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload)
    });
    const data = await resp.json();
    if (!resp.ok || !data.ok) {
      throw new Error(data.error || `HTTP ${resp.status}`);
    }
    state.savedTitle = data.title;
    if (openInMora) {
      window.close();
      return;
    }
    showSuccess(data);
  } catch (err) {
    setConnectionStatus(false, '保存失败');
    els.offlineBanner.classList.remove('hidden');
    els.offlineBanner.querySelector('strong').textContent = '保存失败';
    els.offlineBanner.querySelector('span').textContent = err.message || '请确认 Mora 正在运行';
  } finally {
    state.saving = false;
    updateSaveButtons();
  }
}

function showSuccess(data) {
  els.formArea.classList.add('hidden');
  els.footerBar.classList.add('hidden');
  els.existingBanner.classList.add('hidden');
  els.successView.classList.remove('hidden');

  els.successHeading.textContent = data.created ? '已保存到 Mora' : '已更新到 Mora';
  const parts = [`「${data.title}」`];
  if (data.blocksAdded > 0) parts.push(`写入 ${data.blocksAdded} 个块`);
  if (data.journalLinked && data.journalTitle) parts.push(`已反链至日记 ${data.journalTitle}`);
  els.successDetail.textContent = parts.join(' · ');
}

async function openInMora(title) {
  if (!title) return;
  try {
    await fetch(`${API_BASE}/open`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ title })
    });
    window.close();
  } catch {
    setConnectionStatus(false, 'Mora 未运行');
  }
}

function updateRelatedSuggestions() {
  const raw = els.relatedInput.value;
  const parts = raw.split(',');
  const activeToken = parts[parts.length - 1].replace(/^[\s\[]+|[\]]+$/g, '').trim().toLowerCase();
  if (!activeToken || state.existingPages.length === 0) {
    els.relatedSuggestions.classList.add('hidden');
    return;
  }
  const matches = state.existingPages
    .filter((p) => p.toLowerCase().includes(activeToken))
    .slice(0, 6);
  if (matches.length === 0) {
    els.relatedSuggestions.classList.add('hidden');
    return;
  }
  els.relatedSuggestions.innerHTML = '';
  for (const title of matches) {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'suggestion-item';
    btn.textContent = `[[${title}]]`;
    btn.addEventListener('mousedown', (e) => {
      e.preventDefault();
      parts[parts.length - 1] = `[[${title}]]`;
      const cleaned = parts.map((p) => p.trim()).filter(Boolean).join(', ');
      els.relatedInput.value = cleaned + ', ';
      els.relatedSuggestions.classList.add('hidden');
      els.relatedInput.focus();
    });
    els.relatedSuggestions.appendChild(btn);
  }
  els.relatedSuggestions.classList.remove('hidden');
}

function bindEvents() {
  els.statusPill.addEventListener('click', () => connectAndFetchMeta(state.extracted?.url || ''));
  els.retryBtn.addEventListener('click', () => connectAndFetchMeta(state.extracted?.url || ''));
  els.openExistingBtn.addEventListener('click', () => openInMora(state.existingMatch?.title));
  els.openSavedBtn.addEventListener('click', () => openInMora(state.savedTitle));
  els.backToEditBtn.addEventListener('click', () => {
    els.successView.classList.add('hidden');
    els.formArea.classList.remove('hidden');
    els.footerBar.classList.remove('hidden');
    connectAndFetchMeta(state.extracted?.url || '');
  });

  els.favBtn.addEventListener('click', () => setFavorite(!state.favorite));

  els.addAttrBtn.addEventListener('click', () => {
    state.attributes.push({ key: '', type: 'text', value: '', custom: true });
    renderAttributes();
    const lastKey = els.attrsList.querySelector('.attr-row:last-child .attr-key-input');
    if (lastKey) lastKey.focus();
  });

  els.clearSelectionBtn.addEventListener('click', () => {
    els.selectionInput.value = '';
    els.selectionGroup.classList.add('hidden');
  });

  els.toggleSummaryBtn.addEventListener('click', () => {
    const isHidden = els.summaryWrap.classList.toggle('hidden');
    els.toggleSummaryBtn.textContent = isHidden ? '编辑摘要' : '收起摘要';
    if (!isHidden) els.summaryInput.focus();
  });

  els.linkJournalChk.addEventListener('change', savePrefs);
  els.includeContentChk.addEventListener('change', savePrefs);

  els.relatedInput.addEventListener('input', updateRelatedSuggestions);
  els.relatedInput.addEventListener('blur', () => {
    setTimeout(() => els.relatedSuggestions.classList.add('hidden'), 120);
  });

  els.saveBtn.addEventListener('click', () => submitClip(false));
  els.saveOpenBtn.addEventListener('click', () => submitClip(true));

  document.addEventListener('keydown', (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
      e.preventDefault();
      if (!els.successView.classList.contains('hidden')) {
        openInMora(state.savedTitle);
      } else {
        submitClip(false);
      }
    }
  });
}

async function init() {
  bindEvents();
  await loadPrefs();

  const extracted = await extractCurrentTab();
  state.extracted = extracted;

  els.titleInput.value = extracted.title || '';
  els.urlPreview.textContent = extracted.url || '当前标签页无可剪藏 URL';
  els.urlPreview.title = extracted.url || '';

  if (extracted.removedParams && extracted.removedParams.length > 0) {
    els.cleanedBadge.textContent = `已清理 ?${extracted.removedParams[0]}` +
      (extracted.removedParams.length > 1 ? ` +${extracted.removedParams.length - 1}` : '');
    els.cleanedBadge.classList.remove('hidden');
  }

  if (extracted.type) {
    ensureSelectOption(els.typeSelect, extracted.type);
    els.typeSelect.value = extracted.type;
  }

  state.attributes = buildInitialAttributes(extracted);
  renderAttributes();

  if (extracted.description) {
    els.summaryInput.value = extracted.description;
  }

  if (extracted.selection) {
    els.selectionInput.value = extracted.selection;
    els.selectionGroup.classList.remove('hidden');
  }

  if (extracted.blockCount > 0) {
    els.includeContentLabel.textContent = `抓取全文大纲 (${extracted.blockCount} 块)`;
  }

  await connectAndFetchMeta(extracted.url || extracted.rawUrl || '');
}

init();
