# Changelog

## 0.2.5

- Persisted desktop window size, position, and maximized/fullscreen state across launches via MyGo `StateKey`
- Replaced the bottom-left `SQLite WAL · Local` footer label with a compact icon-based **Cloud Sync** status indicator (`CloudOff` / `CloudCheck` / `CloudSync` / `CloudUpload` with pending count / `CloudAlert`) featuring status tooltips and one-click sync or settings navigation
- Redesigned desktop **Settings** with a dedicated left category tab rail (**General**, **Typography**, **Cloud Sync**, **Updates**) and live status dots, fixing the jump-to-top behavior when checking for updates
- Rendered software update release notes as formatted **Markdown** with headings, lists, inline code, and clickable links instead of truncated plain text

## 0.2.4

- Fixed false `[Sync Conflict]` blocks caused by replaying stale ops from the same device or pre-snapshot op batches on newly paired devices (`SameHLCDevice` guard + snapshot `CoveredOpKeys` tracking)
- Coalesced rapid same-device block text edits in outbox batches and deduplicated conflict child blocks per device so genuine offline conflicts keep at most one clean `[Sync Conflict]` block with the final version
- Triggered immediate 3-second debounced auto-sync push on all structural outliner edits (Enter split, Tab indent, Shift+Tab outdent, collapse toggle, and Backspace delete)

## 0.2.3

- Added **Delete Page** support in both **All Pages** list and the page detail header with a confirmation modal, soft-deleting page blocks/attributes, cleaning up FTS5 & links, propagating sync tombstones across devices, and allowing same-title recreation
- Deduplicated clipped article summaries against the opening `## Content` paragraph so Substack/Medium/WordPress articles no longer repeat their first paragraph above `Content`
- Prevented long page titles from truncating the block count and backlink badges in the page header

## 0.2.2

- Built-in local Web Clipper HTTP server (`127.0.0.1:27123`, loopback-only with browser-extension origin guard) automatically started on Mora Desktop launch
- Added **Mora Web Clipper** Manifest V3 Chrome extension (`extensions/chrome`) that extracts article metadata (`Type`, `Status`, `URL` with tracking-param cleanup, `Author`, `Source`, `Published`, `Date`, `Reading Time`, `Related`), highlights, personal notes, and optional full-article outliner blocks
- Automatic duplicate URL detection (`FindPageByAttributeURL`) for lossless in-place attribute updates and note/highlight appending, optional today's journal `[[Page]]` backlink, instant UI refresh, and cloud sync trigger

## 0.2.1

- Automatically migrate legacy pre-sync UUID journal pages into deterministic `page-journal-YYYY-MM-DD` IDs on database open, cleanly merging any duplicate `(conflict)` journal pages and pruning empty placeholder blocks without data loss
- Merge same-title pages via persistent `sync_page_aliases` during cloud sync instead of creating duplicate `(conflict)` pages when two devices independently create the same page or journal day offline

## 0.2.0

- Added multi-device **Cloud Sync** powered by immutable per-device OpLog batches and periodic snapshots (`manifest.json` + gzipped JSONL + snapshots), supporting **WebDAV** (NAS / Jianguoyun / Nextcloud), **S3 / Cloudflare R2** (pure-Go AWS SigV4), and **Local Sync Folder**
- Added optional **AES-256-GCM + Argon2id** end-to-end encryption, OS Keychain credential storage, automatic background/foreground sync, field-level HLC merge with non-destructive `[Sync Conflict]` preservation, soft-delete tombstones with Undo resurrection, and one-tap cross-device pairing codes (`mora-sync://v1/...`)
- Added native **iOS** support: `mattn/go-sqlite3` (`sqlite_fts5`) on iOS while keeping zero-CGO `modernc.org/sqlite` on desktop, iOS sandbox data directory, native 4-tab `UITabBar` navigation (Journals, Pages, Tasks with badge, Settings), `Window.Push` detail & full-screen search screens, mobile outline editing accessory toolbar, and a dedicated full-bleed 1024×1024 iOS app icon alongside the macOS HIG `.icns`
- Streamlined Settings UI across desktop and mobile by removing redundant secondary descriptions and replacing text badges/buttons with crisp icons (favorite star toggle, sidebar Favorites/Recent icon headers, All Pages star indicator, and Backlinks bulk collapse/expand icon)

## 0.1.4

- Unified inline external link pills so site icons/favicons sit inside the same continuous rounded background as the link title while still wrapping naturally across lines
- Slightly enlarged site icons across inline and collapsed external link pills for crisp visual balance

## 0.1.3

- Upgraded outliner inline rendering to true flowing `ui.RichText` so highlights, inline code, `[[Page Links]]`, `#tags`, and external links with brand icons/favicons wrap smoothly mid-sentence without forced line breaks
- Added full Markdown formatting support: `**bold**`, `*italic*`, `~~strikethrough~~`, headings (`#` / `##` / `###`), and blockquotes (`> `)
- Added editor formatting wrap/toggle shortcuts with undo support: `⌘B` (bold), `⌘I` (italic), `⇧⌘X` (strikethrough), `⌘E` (inline code), and `⇧⌘H` (highlight)

## 0.1.2

- Built-in signed auto-updater powered by MyGo (`mygo.Updater`) with live download progress bar, release notes preview, one-click install & relaunch, and GitHub Releases API fallback
- Added **Updates** card in Settings (auto-surfaced when checking/updating), `Mora → Check for Updates…` menu item, and a subtle sidebar indicator dot after silent startup update checks

## 0.1.1

- Smart external link rendering: inline URLs render as clickable compact pills, while standalone URL lines (including inside `Shift+Enter` multi-line blocks) expand into horizontal Bookmark Cards with title, description, thumbnail, and one-click card/pill toggle
- Background link metadata & favicon resolver with local SQLite caching (`url_meta`) for YouTube, X/Twitter, GitHub, and generic Open Graph web pages
- Built-in vector brand logos (X, YouTube, GitHub, Bilibili, Reddit, Notion, Figma) plus automatic website favicon fetching and caching
- Page-level outliner Undo / Redo (`⌘Z` / `⇧⌘Z`) wired to macOS Edit menu and SQLite transactions, restoring deleted/merged blocks, text edits, splits, indents, and task toggles
- Unified Settings, Page attribute form, and Tasks filter controls to Lobe MyGo's default control size so `Select` triggers and dropdown items match cleanly

## 0.1.0

- Initial MVP release of Mora (pure Go native GPU desktop app built with MyGo, Lobe MyGo, and SQLite WAL + FTS5)
- Multi-day reverse-chronological Journals stream with Today's Tasks summary card and Jump to date
- Dual-state block outliner with Fractional Indexing persistence, indentation, folding, Zoom In breadcrumbs, and live `[[` page link autocomplete
- Page structured attributes with global usage counts and automatic `via attribute` backlinks
- Linked References backlinks section with inline filtering and bulk collapse/expand
- Tasks view with natural-language quick capture (`next Fri p1`), priority/page filters, and due-date grouping
- Global `⌘K` Command Palette across pages, blocks, and tasks with millisecond FTS5 search
- Full English and Simplified Chinese localization, Typography settings (`⌘+`/`⌘-`/`⌘0`), Light/Dark/System appearance, and custom data folder selection
