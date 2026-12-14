(() => {
  const TRACKING_PARAMS = new Set([
    'ref', 'ref_src', 'ref_url', 'fbclid', 'gclid', 'dclid', 'yclid',
    'mc_cid', 'mc_eid', 'igshid', 'spm', 'si', 'feature', 'source',
    '_hsenc', '_hsmi', 'mkt_tok', 'vero_id', 'oly_anon_id', 'oly_enc_id',
    'rb_clickid', 'msclkid', 'ck_subscriber_id'
  ]);

  const NOISE_CLASS_ID_RE =
    /(^|[\s_-])(sidebar|side-bar|article__sidebar|article__meta|article__categories|article__subscribe|subscribe[-_]?box|article__author[-_]?description|author[-_]?bio|author[-_]?box|author[-_]?card|post[-_]?meta|entry[-_]?meta|entry[-_]?footer|post[-_]?footer|posted[-_]?in|related[-_]?posts?|recommended|yarpp|trendmd|comments?[-_]?area|comment[-_]?list|comment[-_]?respond|share[-_]?buttons?|social[-_]?share|newsletter|breadcrumb|breadcrumbs|cookie[-_]?notice|privacy[-_]?policy|promo[-_]?box|ad[-_]?container|widget[-_]?area)($|[\s_-])/i;

  const BOILERPLATE_LINE_RE = [
    /^posted\s+in\s*:?$/i,
    /^filed\s+under\s*:?$/i,
    /^tagged\s*:?$/i,
    /^categories\s*:?$/i,
    /^recommended\s*:?$/i,
    /^related\s+(articles|posts|reading)\s*:?$/i,
    /^featured\s+image\s+by\b/i,
    /^photo\s+by\b.+\bon\s+(unsplash|pexels|pixabay)\b/i,
    /^our\s+(\[)?privacy\s+policy/i,
    /personal\s+information.*(marketing|register\s+you)/i,
    /^(or\s+)?subscribe\s+to\s+(articles|our\s+newsletter|updates)/i,
    /^sign\s+up\s+for\s+(our\s+)?newsletter/i,
    /^leave\s+a\s+(comment|reply)/i,
    /^share\s+this(\s+article|\s+post)?\s*:?$/i
  ];

  const DATE_ONLY_RE =
    /^((jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\.?\s+\d{1,2}(st|nd|rd|th)?,?\s+\d{4}|\d{1,2}(st|nd|rd|th)?\s+(jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\.?\s+\d{4}|\d{4}[-/.年]\d{1,2}[-/.月]\d{1,2}日?)$/i;

  function cleanText(s) {
    return (s || '').replace(/\u00a0/g, ' ').replace(/\s+/g, ' ').trim();
  }

  function normalizeURL(raw) {
    const removed = [];
    try {
      const u = new URL(raw);
      const keys = [...u.searchParams.keys()];
      for (const k of keys) {
        const lk = k.toLowerCase();
        if (lk.startsWith('utm_') || TRACKING_PARAMS.has(lk)) {
          u.searchParams.delete(k);
          removed.push(k);
        }
      }
      if (u.hash === '#') u.hash = '';
      return { url: u.toString(), removed };
    } catch {
      return { url: raw || '', removed: [] };
    }
  }

  function metaContent(selectors) {
    for (const sel of selectors) {
      const el = document.querySelector(sel);
      if (el) {
        const v = cleanText(el.getAttribute('content') || el.getAttribute('value') || el.textContent);
        if (v) return v;
      }
    }
    return '';
  }

  function parseJsonLD() {
    const items = [];
    const scripts = document.querySelectorAll('script[type="application/ld+json"]');
    for (const s of scripts) {
      try {
        const data = JSON.parse(s.textContent || '');
        const pushNode = (node) => {
          if (!node || typeof node !== 'object') return;
          if (Array.isArray(node)) {
            node.forEach(pushNode);
            return;
          }
          items.push(node);
          if (Array.isArray(node['@graph'])) {
            node['@graph'].forEach(pushNode);
          }
        };
        pushNode(data);
      } catch {
        // Ignore malformed JSON-LD blocks
      }
    }
    return items;
  }

  function extractFromJsonLD(nodes) {
    const res = { title: '', author: '', publisher: '', published: '', description: '', image: '', keywords: [] };
    const preferredTypes = /Article|BlogPosting|NewsArticle|ScholarlyArticle|TechArticle|WebPage/i;
    const sorted = [...nodes].sort((a, b) => {
      const ta = String(Array.isArray(a['@type']) ? a['@type'].join(' ') : (a['@type'] || ''));
      const tb = String(Array.isArray(b['@type']) ? b['@type'].join(' ') : (b['@type'] || ''));
      return (preferredTypes.test(tb) ? 1 : 0) - (preferredTypes.test(ta) ? 1 : 0);
    });

    for (const n of sorted) {
      if (!res.title && typeof n.headline === 'string') res.title = cleanText(n.headline);
      if (!res.description && typeof n.description === 'string') res.description = cleanText(n.description);
      if (!res.published && (n.datePublished || n.dateCreated)) {
        res.published = String(n.datePublished || n.dateCreated);
      }
      if (!res.author && n.author) {
        const names = [];
        const collectAuthor = (a) => {
          if (!a) return;
          if (typeof a === 'string') {
            names.push(cleanText(a));
          } else if (Array.isArray(a)) {
            a.forEach(collectAuthor);
          } else if (typeof a === 'object' && a.name) {
            names.push(cleanText(a.name));
          }
        };
        collectAuthor(n.author);
        if (names.length) res.author = [...new Set(names.filter(Boolean))].join(', ');
      }
      if (!res.publisher && n.publisher) {
        if (typeof n.publisher === 'string') res.publisher = cleanText(n.publisher);
        else if (n.publisher.name) res.publisher = cleanText(n.publisher.name);
      }
      if (!res.image && n.image) {
        if (typeof n.image === 'string') res.image = n.image;
        else if (Array.isArray(n.image) && typeof n.image[0] === 'string') res.image = n.image[0];
        else if (typeof n.image === 'object' && n.image.url) res.image = n.image.url;
      }
      if (!res.keywords.length && n.keywords) {
        if (Array.isArray(n.keywords)) {
          res.keywords = n.keywords.map(cleanText).filter(Boolean);
        } else if (typeof n.keywords === 'string') {
          res.keywords = n.keywords.split(',').map(cleanText).filter(Boolean);
        }
      }
    }
    return res;
  }

  function formatDateYMD(raw) {
    if (!raw) return '';
    const s = String(raw).trim();
    const iso = s.match(/(\d{4})-(\d{1,2})-(\d{1,2})/);
    if (iso) {
      return `${iso[1]}-${iso[2].padStart(2, '0')}-${iso[3].padStart(2, '0')}`;
    }
    const parsed = Date.parse(s);
    if (!Number.isNaN(parsed)) {
      const d = new Date(parsed);
      const y = d.getFullYear();
      if (y >= 1990 && y <= 2100) {
        const m = String(d.getMonth() + 1).padStart(2, '0');
        const day = String(d.getDate()).padStart(2, '0');
        return `${y}-${m}-${day}`;
      }
    }
    return '';
  }

  function resolveAbsURL(raw) {
    if (!raw) return '';
    try {
      return new URL(raw, location.href).toString();
    } catch {
      return '';
    }
  }

  function detectType(urlStr) {
    try {
      const u = new URL(urlStr);
      const host = u.hostname.toLowerCase().replace(/^www\./, '');
      const path = u.pathname.toLowerCase();
      if (/(youtube\.com|youtu\.be|vimeo\.com|bilibili\.com)$/.test(host)) return 'Video';
      if (/(x\.com|twitter\.com)$/.test(host)) return 'Tweet';
      if (host === 'github.com' || host === 'gitlab.com') return 'Repo';
      if (/(arxiv\.org|doi\.org|semanticscholar\.org|scholar\.google\.)/.test(host)) return 'Paper';
      if (/(xiaoyuzhoufm\.com|podcasts\.apple\.com)/.test(host) || (host === 'open.spotify.com' && path.startsWith('/episode'))) return 'Podcast';
      if (host.startsWith('docs.') || path.startsWith('/docs/') || host === 'developer.mozilla.org') return 'Docs';
    } catch {
      // ignore
    }
    return 'Article';
  }

  function pickCanonicalURL() {
    const rawHref = location.href;
    const canonEl = document.querySelector('link[rel="canonical"]');
    const candidate = canonEl ? resolveAbsURL(canonEl.getAttribute('href')) : '';
    if (candidate) {
      try {
        const cur = new URL(rawHref);
        const can = new URL(candidate);
        if (cur.hostname === can.hostname && (can.pathname !== '/' || cur.pathname === '/')) {
          return candidate;
        }
      } catch {
        // ignore
      }
    }
    return rawHref;
  }

  function pickSiteName(ld, readable) {
    const og = metaContent([
      'meta[property="og:site_name"]',
      'meta[name="application-name"]',
      'meta[name="twitter:site"]'
    ]);
    if (og && !og.startsWith('@')) return og;
    if (readable && readable.siteName) return cleanText(readable.siteName);
    if (ld.publisher) return ld.publisher;
    try {
      return new URL(location.href).hostname.replace(/^www\./, '');
    } catch {
      return '';
    }
  }

  function stripSiteSuffix(title, siteName) {
    if (!title || !siteName) return title;
    const escaped = siteName.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const re = new RegExp(`\\s*[|\\-–—·•:]\\s*${escaped}\\s*$`, 'i');
    const stripped = title.replace(re, '').trim();
    return stripped.length >= 6 ? stripped : title;
  }

  function pickTitle(ld, readable, siteName) {
    const ogTitle = metaContent([
      'meta[property="og:title"]',
      'meta[name="twitter:title"]'
    ]);
    const h1El = document.querySelector('article h1, main h1, .post-title, .entry-title, h1');
    const h1 = h1El ? cleanText(h1El.textContent) : '';
    const candidate = (readable && cleanText(readable.title)) || ld.title || ogTitle || h1 || cleanText(document.title);
    return stripSiteSuffix(candidate, siteName);
  }

  function cleanAuthorName(raw) {
    let s = cleanText(raw).replace(/^(by|author|written by|作者[:：]?)\s+/i, '').trim();
    // Strip trailing dates or extra separators if a byline bundled them
    s = s.replace(/\s*[|·•]\s*\d{4}.*$/, '').trim();
    if (!s || /^https?:\/\//i.test(s) || s.length > 80 || DATE_ONLY_RE.test(s)) return '';
    return s;
  }

  function pickAuthor(ld, readable) {
    // Prefer visible article byline first (WordPress meta[name="author"] is often the uploader/editor)
    const visibleSelectors = [
      '.article__meta a[href*="/author"]',
      'article [rel="author"]',
      'article a[href*="/author"]',
      'article .byline a',
      'article .author-name',
      '.byline a',
      '.author-name',
      '[itemprop="author"] [itemprop="name"]',
      '[itemprop="author"]'
    ];
    for (const sel of visibleSelectors) {
      const el = document.querySelector(sel);
      if (el) {
        const name = cleanAuthorName(el.textContent);
        if (name) return name;
      }
    }
    if (readable && readable.byline) {
      const name = cleanAuthorName(readable.byline);
      if (name) return name;
    }
    const metaOrLd = ld.author || metaContent([
      'meta[name="author"]',
      'meta[property="article:author"]',
      'meta[name="byl"]',
      'meta[name="DC.creator"]',
      'meta[name="parsely-author"]'
    ]);
    return cleanAuthorName(metaOrLd);
  }

  function pickPublished(ld, readable) {
    const candidates = [
      readable && readable.publishedTime,
      ld.published,
      metaContent([
        'meta[property="article:published_time"]',
        'meta[name="pubdate"]',
        'meta[name="publish-date"]',
        'meta[name="date"]',
        'meta[name="DC.date.issued"]',
        'meta[itemprop="datePublished"]',
        'meta[name="parsely-pub-date"]'
      ])
    ];
    const timeEl = document.querySelector('article time[datetime], header time[datetime], main time[datetime], time[datetime]');
    if (timeEl) {
      candidates.push(timeEl.getAttribute('datetime') || timeEl.textContent);
    }
    for (const c of candidates) {
      const ymd = formatDateYMD(c);
      if (ymd) return ymd;
    }
    return '';
  }

  function pickDescription(ld, readable) {
    const metaDesc = metaContent(['meta[name="description"]']);
    if (metaDesc && metaDesc.length >= 24) return metaDesc;
    const ogDesc = metaContent([
      'meta[property="og:description"]',
      'meta[name="twitter:description"]'
    ]);
    return ogDesc || ld.description || (readable && cleanText(readable.excerpt)) || '';
  }

  function pickImage(ld) {
    const raw =
      metaContent([
        'meta[property="og:image"]',
        'meta[property="og:image:secure_url"]',
        'meta[name="twitter:image"]'
      ]) || ld.image || '';
    return resolveAbsURL(raw);
  }

  function pruneDocumentClone(docClone) {
    const bodyTextLen = cleanText(docClone.body ? docClone.body.textContent : '').length;
    const staticJunk = [
      'script', 'style', 'noscript', 'iframe', 'svg', 'form', 'nav', 'footer', 'aside',
      '[role="navigation"]', '[role="complementary"]', '[role="banner"]', '[role="contentinfo"]',
      '[aria-hidden="true"]'
    ];
    docClone.querySelectorAll(staticJunk.join(',')).forEach((el) => el.remove());

    // Remove sidebar / meta / category / subscribe / author-bio / comment widgets even if nested inside <article>
    const all = [...docClone.querySelectorAll('div, section, ul, ol, header, p')];
    for (const el of all) {
      if (!el.parentNode) continue;
      const ident = `${el.id || ''} ${typeof el.className === 'string' ? el.className : ''}`;
      if (!ident.trim()) continue;
      if (!NOISE_CLASS_ID_RE.test(ident)) continue;
      // Guard: never remove a container that holds the majority of the page text
      const len = cleanText(el.textContent).length;
      if (bodyTextLen > 0 && len > bodyTextLen * 0.55) continue;
      el.remove();
    }
  }

  function runReadability() {
    if (typeof Readability !== 'function') return null;
    try {
      const docClone = document.cloneNode(true);
      pruneDocumentClone(docClone);
      const reader = new Readability(docClone, {
        charThreshold: 120,
        keepClasses: false
      });
      return reader.parse();
    } catch {
      return null;
    }
  }

  function estimateReadingTimeFromText(text) {
    const clean = cleanText(text);
    if (clean.length < 100) return '';
    const cjk = (clean.match(/[\u4e00-\u9fff\u3040-\u30ff\uac00-\ud7af]/g) || []).length;
    const latin = (clean.replace(/[\u4e00-\u9fff\u3040-\u30ff\uac00-\ud7af]/g, ' ').match(/[A-Za-z0-9]+/g) || []).length;
    const minutes = Math.max(1, Math.round(latin / 220 + cjk / 350));
    return `${minutes} min`;
  }

  function hasAnchorDescendant(node) {
    return node.nodeType === Node.ELEMENT_NODE && Boolean(node.querySelector('a[href]'));
  }

  function inlineToMarkdown(node) {
    if (!node) return '';
    if (node.nodeType === Node.TEXT_NODE) {
      return node.nodeValue || '';
    }
    if (node.nodeType !== Node.ELEMENT_NODE) return '';
    const tag = node.tagName.toLowerCase();
    if (['script', 'style', 'noscript', 'svg', 'button', 'input', 'form', 'nav', 'aside', 'footer'].includes(tag)) {
      return '';
    }
    if (tag === 'br') return ' ';

    // Keep anchor labels plain so Mora's inline parser renders clean clickable pills without stray asterisks.
    if (tag === 'a') {
      const label = cleanText(node.textContent).replace(/[\[\]]/g, '');
      if (!label) return '';
      const href = node.getAttribute('href');
      const abs = href && !href.startsWith('#') && !href.startsWith('javascript:') ? resolveAbsURL(href) : '';
      if (abs && label !== abs && !label.startsWith('http')) {
        return ` [${label}](${abs}) `;
      }
      return ` ${label} `;
    }

    let inner = '';
    for (const child of node.childNodes) {
      inner += inlineToMarkdown(child);
    }
    inner = inner.replace(/\u00a0/g, ' ');
    const trimmed = inner.trim();
    if (!trimmed) return inner.includes(' ') ? ' ' : '';

    // Do not wrap Markdown links inside *...* or **...** because Mora parses emphasis before links.
    if ((tag === 'em' || tag === 'i' || tag === 'strong' || tag === 'b') && hasAnchorDescendant(node)) {
      return inner;
    }

    switch (tag) {
      case 'strong':
      case 'b':
        return ` **${trimmed}** `;
      case 'em':
      case 'i':
        return ` *${trimmed}* `;
      case 'code':
        return ` \`${trimmed.replace(/`/g, "'")}\` `;
      case 'del':
      case 's':
        return ` ~~${trimmed}~~ `;
      default:
        return inner;
    }
  }

  function normalizeInlineMD(s) {
    return (s || '')
      .replace(/\s+/g, ' ')
      .replace(/\s+([,.;:!?）】，。；：！？])/g, '$1')
      .replace(/([（【])\s+/g, '$1')
      .trim();
  }

  function isBoilerplateText(plainText, mdText) {
    const plain = cleanText(plainText);
    if (!plain) return true;
    for (const re of BOILERPLATE_LINE_RE) {
      if (re.test(plain) || re.test(mdText)) return true;
    }
    return false;
  }

  function isPureLinkList(listEl) {
    const items = [...listEl.querySelectorAll(':scope > li')];
    if (items.length < 3) return false;
    let shortLinkOnly = 0;
    for (const li of items) {
      const totalLen = cleanText(li.textContent).length;
      const linkLen = [...li.querySelectorAll('a')].reduce((acc, a) => acc + cleanText(a.textContent).length, 0);
      if (totalLen === 0 || (totalLen < 60 && linkLen >= totalLen * 0.75)) {
        shortLinkOnly++;
      }
    }
    return shortLinkOnly >= items.length * 0.8;
  }

  function extractBlocksFromRoot(rootEl, pageTitle, authorName) {
    if (!rootEl) return [];

    // Drop pure link-list widgets (category lists, tag clouds, recommended reading lists)
    rootEl.querySelectorAll('ul, ol').forEach((list) => {
      if (isPureLinkList(list)) list.remove();
    });

    const roots = [];
    let currentSection = null;
    const seen = new Set();
    let total = 0;
    let proseStarted = false;
    const MAX_BLOCKS = 250;

    const pushLeaf = (text) => {
      if (!text || total >= MAX_BLOCKS) return;
      const key = text.slice(0, 140);
      if (seen.has(key)) return;
      seen.add(key);
      total++;
      proseStarted = true;
      const block = { content: text };
      if (currentSection) {
        currentSection.children.push(block);
      } else {
        roots.push(block);
      }
    };

    const elements = rootEl.querySelectorAll('h1, h2, h3, h4, p, blockquote, li, pre');
    for (const el of elements) {
      if (total >= MAX_BLOCKS) break;
      if (el.tagName === 'P' && el.closest('blockquote, li')) continue;
      if (el.tagName === 'LI' && el.querySelector('ul, ol') && cleanText(el.textContent).length > 500) continue;

      const tag = el.tagName.toLowerCase();
      const plain = cleanText(el.textContent);
      if (!plain) continue;

      // Skip leading byline / date / title echoes before the actual article starts
      if (!proseStarted) {
        if (DATE_ONLY_RE.test(plain)) continue;
        if (/^by\s+/i.test(plain) && plain.length < 80) continue;
        if (authorName && plain.toLowerCase() === authorName.toLowerCase()) continue;
      }

      if (tag === 'h1' || tag === 'h2' || tag === 'h3' || tag === 'h4') {
        if (plain.length < 2 || plain === pageTitle) continue;
        if (isBoilerplateText(plain, plain)) continue;
        currentSection = { content: `### ${plain}`, children: [] };
        roots.push(currentSection);
        total++;
      } else if (tag === 'blockquote') {
        const txt = normalizeInlineMD(inlineToMarkdown(el));
        if (txt.length >= 4 && !isBoilerplateText(plain, txt)) pushLeaf(`> ${txt}`);
      } else if (tag === 'pre') {
        const code = (el.textContent || '').trim();
        if (code) {
          const compact = code.replace(/\s*\n\s*/g, ' ').slice(0, 500);
          pushLeaf('`' + compact.replace(/`/g, "'") + '`');
        }
      } else if (tag === 'li') {
        const liClone = el.cloneNode(true);
        liClone.querySelectorAll('ul, ol').forEach((sub) => sub.remove());
        const liPlain = cleanText(liClone.textContent);
        const txt = normalizeInlineMD(inlineToMarkdown(liClone));
        if (txt.length >= 3 && !isBoilerplateText(liPlain, txt)) pushLeaf(txt);
      } else if (tag === 'p') {
        const txt = normalizeInlineMD(inlineToMarkdown(el));
        if (txt.length >= 12 && !isBoilerplateText(plain, txt)) pushLeaf(txt);
      }
    }

    // Remove empty headings with no body paragraphs underneath
    return roots.filter((b) => !b.children || b.children.length > 0 || !b.content.startsWith('### '));
  }

  function findFallbackContainer() {
    const preferred = [
      '.article__the-content',
      'article [itemprop="articleBody"]',
      '[itemprop="articleBody"]',
      '.entry-content',
      '.post-content',
      '.article-content',
      '.article-body',
      '.markdown-body',
      'article',
      'main',
      '[role="main"]'
    ];
    for (const sel of preferred) {
      const el = document.querySelector(sel);
      if (el && cleanText(el.textContent).length >= 160) {
        const clone = el.cloneNode(true);
        return clone;
      }
    }
    return null;
  }

  function countBlocks(list) {
    let n = 0;
    for (const b of list) {
      n += 1;
      if (b.children && b.children.length) n += countBlocks(b.children);
    }
    return n;
  }

  const ld = extractFromJsonLD(parseJsonLD());
  const readable = runReadability();

  const rawUrl = location.href;
  const canonical = pickCanonicalURL();
  const norm = normalizeURL(canonical);
  const siteName = pickSiteName(ld, readable);
  const title = pickTitle(ld, readable, siteName);
  const author = pickAuthor(ld, readable);
  const published = pickPublished(ld, readable);
  const description = pickDescription(ld, readable);
  const imageUrl = pickImage(ld);
  const type = detectType(norm.url || rawUrl);
  const selection = (window.getSelection ? window.getSelection().toString() : '').trim();

  let contentRoot = null;
  if (readable && readable.content) {
    const parsed = new DOMParser().parseFromString(readable.content, 'text/html');
    contentRoot = parsed.body;
  } else {
    contentRoot = findFallbackContainer();
  }

  const blocks = extractBlocksFromRoot(contentRoot, title, author);
  const bodyText = (readable && readable.textContent) || (contentRoot ? contentRoot.textContent : '');
  const readingTime = estimateReadingTimeFromText(bodyText);

  return {
    title,
    url: norm.url,
    rawUrl,
    removedParams: norm.removed,
    type,
    author,
    siteName,
    published,
    description,
    imageUrl,
    readingTime,
    selection,
    blocks,
    blockCount: countBlocks(blocks)
  };
})();
