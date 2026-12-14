(() => {
  const TRACKING_PARAMS = new Set([
    'ref', 'ref_src', 'ref_url', 'fbclid', 'gclid', 'dclid', 'yclid',
    'mc_cid', 'mc_eid', 'igshid', 'spm', 'si', 'feature', 'source',
    '_hsenc', '_hsmi', 'mkt_tok', 'vero_id', 'oly_anon_id', 'oly_enc_id',
    'rb_clickid', 'msclkid', 'ck_subscriber_id'
  ]);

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
        // Only trust canonical if it stays on same host and doesn't collapse an article path to "/"
        if (cur.hostname === can.hostname && (can.pathname !== '/' || cur.pathname === '/')) {
          return candidate;
        }
      } catch {
        // ignore
      }
    }
    return rawHref;
  }

  function pickSiteName(ld) {
    const og = metaContent([
      'meta[property="og:site_name"]',
      'meta[name="application-name"]',
      'meta[name="twitter:site"]'
    ]);
    if (og && !og.startsWith('@')) return og;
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

  function pickTitle(ld, siteName) {
    const ogTitle = metaContent([
      'meta[property="og:title"]',
      'meta[name="twitter:title"]'
    ]);
    const h1El = document.querySelector('article h1, main h1, .post-title, .entry-title, h1');
    const h1 = h1El ? cleanText(h1El.textContent) : '';
    const candidate = ld.title || ogTitle || h1 || cleanText(document.title);
    return stripSiteSuffix(candidate, siteName);
  }

  function pickAuthor(ld) {
    let raw = ld.author || metaContent([
      'meta[name="author"]',
      'meta[property="article:author"]',
      'meta[name="byl"]',
      'meta[name="DC.creator"]',
      'meta[name="parsely-author"]'
    ]);
    if (!raw || /^https?:\/\//i.test(raw)) {
      const domAuthor = document.querySelector(
        'article [rel="author"], .author-name, .byline a, .byline, [itemprop="author"] [itemprop="name"], [itemprop="author"]'
      );
      if (domAuthor) raw = cleanText(domAuthor.textContent);
    }
    raw = cleanText(raw).replace(/^(by|author|written by|作者[:：]?)\s+/i, '');
    if (/^https?:\/\//i.test(raw) || raw.length > 80) return '';
    return raw;
  }

  function pickPublished(ld) {
    const candidates = [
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

  function pickDescription(ld) {
    return (
      metaContent([
        'meta[property="og:description"]',
        'meta[name="description"]',
        'meta[name="twitter:description"]'
      ]) || ld.description || ''
    );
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

  function findArticleContainer() {
    const preferred = [
      'article [itemprop="articleBody"]',
      '[itemprop="articleBody"]',
      'article .entry-content',
      'article .post-content',
      '.entry-content',
      '.post-content',
      '.article-content',
      '.article-body',
      '.markdown-body',
      'article',
      'main',
      '[role="main"]'
    ];
    let best = null;
    let bestLen = 0;
    for (const sel of preferred) {
      const els = document.querySelectorAll(sel);
      for (const el of els) {
        const txt = cleanText(el.innerText || el.textContent);
        if (txt.length > bestLen && txt.length >= 160) {
          best = el;
          bestLen = txt.length;
        }
      }
      if (best && bestLen >= 400) break;
    }
    return best || document.body;
  }

  function estimateReadingTime(container) {
    if (!container) return '';
    const text = cleanText(container.innerText || container.textContent);
    if (text.length < 120) return '';
    const cjk = (text.match(/[\u4e00-\u9fff\u3040-\u30ff\uac00-\ud7af]/g) || []).length;
    const latin = (text.replace(/[\u4e00-\u9fff\u3040-\u30ff\uac00-\ud7af]/g, ' ').match(/[A-Za-z0-9]+/g) || []).length;
    const minutes = Math.max(1, Math.round(latin / 220 + cjk / 350));
    return `${minutes} min`;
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
    let inner = '';
    for (const child of node.childNodes) {
      inner += inlineToMarkdown(child);
    }
    inner = inner.replace(/\u00a0/g, ' ');
    const trimmed = inner.trim();
    if (!trimmed) return inner.includes(' ') ? ' ' : '';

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
      case 'a': {
        const href = node.getAttribute('href');
        const abs = href && !href.startsWith('#') && !href.startsWith('javascript:') ? resolveAbsURL(href) : '';
        if (abs && trimmed !== abs && !trimmed.startsWith('http')) {
          return ` [${trimmed}](${abs}) `;
        }
        return ` ${trimmed} `;
      }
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

  function extractArticleBlocks(container, pageTitle) {
    if (!container) return [];
    const clone = container.cloneNode(true);
    const junkSelectors = [
      'script', 'style', 'noscript', 'iframe', 'svg', 'nav', 'footer', 'aside', 'form',
      '[aria-hidden="true"]', '[role="navigation"]', '[role="complementary"]',
      '.comments', '#comments', '.comment-list', '.share', '.social-share', '.related',
      '.related-posts', '.newsletter', '.subscribe', '.breadcrumb', '.breadcrumbs',
      '.author-bio', '.tags', '.post-tags', '.ad', '.ads', '.advertisement'
    ];
    clone.querySelectorAll(junkSelectors.join(',')).forEach((el) => el.remove());

    const roots = [];
    let currentSection = null;
    const seen = new Set();
    let total = 0;
    const MAX_BLOCKS = 250;

    const pushLeaf = (text) => {
      if (!text || total >= MAX_BLOCKS) return;
      const key = text.slice(0, 120);
      if (seen.has(key)) return;
      seen.add(key);
      total++;
      const block = { content: text };
      if (currentSection) {
        currentSection.children.push(block);
      } else {
        roots.push(block);
      }
    };

    const elements = clone.querySelectorAll('h1, h2, h3, h4, p, blockquote, li, pre');
    for (const el of elements) {
      if (total >= MAX_BLOCKS) break;
      // Skip nested paragraphs inside blockquote/li since their parent handles them.
      if (el.tagName === 'P' && el.closest('blockquote, li')) continue;
      if (el.tagName === 'LI' && el.querySelector('ul, ol') && cleanText(el.textContent).length > 500) continue;

      const tag = el.tagName.toLowerCase();
      if (tag === 'h1' || tag === 'h2' || tag === 'h3' || tag === 'h4') {
        const heading = cleanText(el.textContent);
        if (!heading || heading.length < 2 || heading === pageTitle) continue;
        const prefix = tag === 'h1' || tag === 'h2' ? '### ' : '#### ';
        const mdHeading = prefix.startsWith('####') ? `### ${heading}` : `${prefix}${heading}`;
        currentSection = { content: mdHeading, children: [] };
        roots.push(currentSection);
        total++;
      } else if (tag === 'blockquote') {
        const txt = normalizeInlineMD(inlineToMarkdown(el));
        if (txt.length >= 4) pushLeaf(`> ${txt}`);
      } else if (tag === 'pre') {
        const code = (el.textContent || '').trim();
        if (code) {
          const compact = code.replace(/\s*\n\s*/g, ' ').slice(0, 500);
          pushLeaf('`' + compact.replace(/`/g, "'") + '`');
        }
      } else if (tag === 'li') {
        // Avoid duplicating text if li contains nested list items
        const liClone = el.cloneNode(true);
        liClone.querySelectorAll('ul, ol').forEach((sub) => sub.remove());
        const txt = normalizeInlineMD(inlineToMarkdown(liClone));
        if (txt.length >= 3) pushLeaf(txt);
      } else if (tag === 'p') {
        const txt = normalizeInlineMD(inlineToMarkdown(el));
        if (txt.length >= 12) pushLeaf(txt);
      }
    }

    // Drop empty trailing headings with no child paragraphs
    return roots.filter((b) => !b.children || b.children.length > 0 || !b.content.startsWith('### '));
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
  const rawUrl = location.href;
  const canonical = pickCanonicalURL();
  const norm = normalizeURL(canonical);
  const siteName = pickSiteName(ld);
  const title = pickTitle(ld, siteName);
  const author = pickAuthor(ld);
  const published = pickPublished(ld);
  const description = pickDescription(ld);
  const imageUrl = pickImage(ld);
  const type = detectType(norm.url || rawUrl);
  const container = findArticleContainer();
  const readingTime = estimateReadingTime(container);
  const selection = (window.getSelection ? window.getSelection().toString() : '').trim();
  const blocks = extractArticleBlocks(container, title);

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
