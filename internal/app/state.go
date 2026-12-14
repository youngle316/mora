package app

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yanglele/mora/internal/parser"
	"github.com/yanglele/mora/internal/store"
	syncengine "github.com/yanglele/mora/internal/sync"
)

// RouteKind identifies the top-level view rendered inside Mora's main content card.
type RouteKind string

const (
	RouteJournals RouteKind = "journals"
	RouteTasks    RouteKind = "tasks"
	RouteAllPages RouteKind = "all-pages"
	RoutePage     RouteKind = "page"
	RouteSettings RouteKind = "settings"
)

// SettingsTab identifies the active section in desktop Settings.
type SettingsTab string

const (
	SettingsTabGeneral    SettingsTab = "general"
	SettingsTabTypography SettingsTab = "typography"
	SettingsTabSync       SettingsTab = "sync"
	SettingsTabUpdates    SettingsTab = "updates"
)

// Route represents a navigable destination in the single-focus history stack.
type Route struct {
	Kind      RouteKind
	PageTitle string
}

// Appearance controls theme mode: System (default), Light, or Dark.
type Appearance int

const (
	AppearanceSystem Appearance = iota
	AppearanceLight
	AppearanceDark
)

// UpdateStatus represents the lifecycle of checking/downloading/installing app updates.
type UpdateStatus int

const (
	UpdateIdle UpdateStatus = iota
	UpdateChecking
	UpdateUpToDate
	UpdateAvailable
	UpdateDownloading
	UpdateReady
	UpdateError
)

// BacklinkGroup groups linked references coming from the same source page.
type BacklinkGroup struct {
	SourcePageID string
	SourceTitle  string
	IsJournal    bool
	Items        []store.Backlink
}

// TaskGroup groups tasks by due bucket (Overdue, Today, This week, Later, No date, Completed).
type TaskGroup struct {
	Key     string
	Title   string
	Overdue bool
	Items   []store.TaskItem
}

// State holds the live UI and navigation state for Mora's desktop window.
type State struct {
	Store *store.Store

	History []Route
	At      int

	SidebarWidth float32
	SidebarOpen  bool
	Folded       map[string]bool

	Pages               []store.Page
	Outlines            map[string]*OutlineDoc // pageID -> loaded outliner doc
	ActiveOutlinePageID string                 // most recently focused/edited outline page ID
	BacklinkCounts      map[string]int         // pageID -> incoming link count
	AttrUsage      map[string]int         // attr_key -> total DB usage count
	TodayTaskBadge int                    // overdue + due-today open tasks

	// Cached external URL metadata (loaded from SQLite url_meta + async background fetcher)
	URLMeta       map[string]store.URLMeta
	URLRequested  map[string]bool
	URLCardAsPill map[string]bool // blockID -> render standalone URL as compact pill

	// Journals multi-day stream state
	JournalAnchor       time.Time
	JournalDaysCount    int
	JumpDate            time.Time
	TodayTasksCollapsed bool

	// Page Attributes editor state
	AddingAttr   bool
	NewAttrKey   string
	NewAttrType  string
	NewAttrValue string

	// Backlinks section UI state
	BacklinkQuery        string
	BacklinkCollapsed    map[string]bool
	BacklinkAllCollapsed bool

	// Tasks view state
	QuickTaskInput string
	TasksTab       int    // 0=Today, 1=Upcoming, 2=All open, 3=Completed
	TaskPrioFilter int    // 0=All, 1=P1, 2=P2, 3=P3
	TaskPageFilter string // "" = all pages, else pageID

	CmdKOpen  bool
	CmdKQuery string
	CmdKTab   int // 0=All, 1=Pages, 2=Blocks, 3=Tasks

	NewPageOpen     bool
	NewPageTitle    string
	DeletePageOpen  bool
	DeletePageID    string
	DeletePageTitle string

	ShowBrackets    bool
	Appearance      Appearance
	SettingsTab     SettingsTab
	Language        string // "" = system, "zh-Hans", "en"
	FontSize        int    // 12..20 pt, default 14
	BodyFont        string // "" = system default
	CodeFont        string // "" = system monospace
	DefaultDataDir    string // ~/.mora (for detecting custom folder)
	PendingToastTitle string
	PendingToast      string
	PendingToastErr   bool

	OnLocaleChange  func(tag string)
	OnChooseDataDir func()
	OnResetDataDir  func()
	OnRevealDataDir func(dbPath string)
	OnOpenURL       func(rawURL string)
	OnFetchURLMeta  func(rawURL string)
	OnOpenPage      func(title string)
	OnStateChanged  func()
	OnLocalWrite    func()

	// Cloud sync settings form & live status
	SyncProvider      string
	SyncEndpoint      string
	SyncRegion        string
	SyncBucket        string
	SyncUsername      string
	SyncSecret        string
	SyncPrefix        string
	SyncPassphrase    string
	SyncPairInput     string
	SyncEnabled       bool
	SyncInProgress    bool
	SyncPendingOps    int
	SyncLastSyncedAt  time.Time
	SyncLastError     string
	SyncTesting       bool
	SyncNotice        string
	SyncNoticeIsError bool

	OnSyncSave          func(cfg syncengine.Config)
	OnSyncTest          func(cfg syncengine.Config)
	OnSyncNow           func()
	OnSyncCopyPairing   func(cfg syncengine.Config)
	OnSyncImportPairing func(uri string)

	// Built-in software updater state
	AppVersion           string
	UpdateStatus         UpdateStatus
	UpdateVersion        string
	UpdateNotes          string
	UpdateDownloadURL    string
	UpdateReleaseURL     string
	UpdateCanAutoInstall bool
	UpdateDownloaded     int64
	UpdateTotal          int64
	UpdateErrorMsg       string
	OnCheckUpdates       func(silent bool)
	OnInstallUpdate      func()
	OnRestartApp         func()
}

// New creates an initialized State backed by st (st may be nil in pure UI tests).
func New(st *store.Store) *State {
	now := time.Now()
	s := &State{
		Store:             st,
		History:           []Route{{Kind: RouteJournals}},
		At:                0,
		SidebarWidth:      240,
		SidebarOpen:       true,
		Folded:            map[string]bool{},
		Outlines:          map[string]*OutlineDoc{},
		BacklinkCounts:    map[string]int{},
		AttrUsage:         map[string]int{},
		URLMeta:           map[string]store.URLMeta{},
		URLRequested:      map[string]bool{},
		URLCardAsPill:     map[string]bool{},
		JournalAnchor:     now,
		JournalDaysCount:  3,
		NewAttrType:       "text",
		BacklinkCollapsed: map[string]bool{},
		ShowBrackets:      true,
		Appearance:        AppearanceSystem,
		SettingsTab:       SettingsTabGeneral,
		Language:          "",
		FontSize:          14,
		SyncProvider:      syncengine.ProviderOff,
		SyncRegion:        "auto",
	}
	if st != nil {
		s.loadPrefs(st)
		if meta, err := st.ListAllURLMeta(); err == nil {
			s.URLMeta = meta
		}
	}
	s.ReloadPages()
	return s
}

func (s *State) loadPrefs(st *store.Store) {
	s.Language = st.GetPref("language", "")
	s.Appearance = AppearanceSystem
	switch st.GetPref("appearance", "system") {
	case "light":
		s.Appearance = AppearanceLight
	case "dark":
		s.Appearance = AppearanceDark
	}
	s.ShowBrackets = st.GetPref("show_brackets", "1") != "0"
	s.FontSize = 14
	if pt, err := strconv.Atoi(st.GetPref("font_size", "14")); err == nil && pt >= 12 && pt <= 20 {
		s.FontSize = pt
	}
	s.BodyFont = st.GetPref("body_font", "")
	s.CodeFont = st.GetPref("code_font", "")
}

// SwitchStore swaps the active SQLite Store (after changing the data folder) and refreshes all caches.
func (s *State) SwitchStore(st *store.Store) {
	s.Store = st
	s.Outlines = map[string]*OutlineDoc{}
	s.BacklinkCollapsed = map[string]bool{}
	s.URLMeta = map[string]store.URLMeta{}
	s.URLRequested = map[string]bool{}
	s.BacklinkQuery = ""
	s.AddingAttr = false
	if st != nil {
		s.loadPrefs(st)
		if meta, err := st.ListAllURLMeta(); err == nil {
			s.URLMeta = meta
		}
		if s.OnLocaleChange != nil {
			s.OnLocaleChange(s.Language)
		}
	}
	s.ReloadPages()
}

// LookupURLMeta returns cached metadata for rawURL if available; if absent, it triggers
// a single asynchronous background fetch via OnFetchURLMeta.
func (s *State) LookupURLMeta(rawURL string) (store.URLMeta, bool) {
	if meta, ok := s.URLMeta[rawURL]; ok {
		return meta, true
	}
	if !s.URLRequested[rawURL] && s.OnFetchURLMeta != nil {
		s.URLRequested[rawURL] = true
		s.OnFetchURLMeta(rawURL)
	}
	return store.URLMeta{}, false
}

// SetURLMeta updates the in-memory metadata map when a background fetch completes.
func (s *State) SetURLMeta(meta store.URLMeta) {
	if s.URLMeta == nil {
		s.URLMeta = map[string]store.URLMeta{}
	}
	s.URLMeta[meta.URL] = meta
}

// RefreshURLMeta forces a fresh metadata fetch for rawURL.
func (s *State) RefreshURLMeta(rawURL string) {
	delete(s.URLRequested, rawURL)
	if s.OnFetchURLMeta != nil {
		s.URLRequested[rawURL] = true
		s.OnFetchURLMeta(rawURL)
	}
}

// OpenExternalURL launches rawURL in the user's default browser.
func (s *State) OpenExternalURL(rawURL string) {
	if s.OnOpenURL != nil && rawURL != "" {
		s.OnOpenURL(rawURL)
	}
}

// CheckForUpdates triggers an asynchronous update check.
func (s *State) CheckForUpdates(silent bool) {
	if s.UpdateStatus == UpdateChecking || s.UpdateStatus == UpdateDownloading {
		return
	}
	if !silent {
		s.UpdateStatus = UpdateChecking
		s.UpdateErrorMsg = ""
	}
	if s.OnCheckUpdates != nil {
		s.OnCheckUpdates(silent)
	}
}

// InstallUpdate downloads and installs the discovered update (or opens the release DMG in fallback mode).
func (s *State) InstallUpdate() {
	if s.UpdateStatus != UpdateAvailable {
		return
	}
	if s.UpdateCanAutoInstall {
		if s.OnInstallUpdate != nil {
			s.UpdateStatus = UpdateDownloading
			s.UpdateDownloaded = 0
			s.UpdateTotal = 0
			s.UpdateErrorMsg = ""
			s.OnInstallUpdate()
		}
		return
	}
	if s.UpdateDownloadURL != "" {
		s.OpenExternalURL(s.UpdateDownloadURL)
	} else if s.UpdateReleaseURL != "" {
		s.OpenExternalURL(s.UpdateReleaseURL)
	}
}

// RestartApp relaunches Mora after an update has been installed.
func (s *State) RestartApp() {
	if s.OnRestartApp != nil {
		s.OnRestartApp()
	}
}

// DataDir returns the folder currently storing mora.db (or ":memory:").
func (s *State) DataDir() string {
	if s.Store == nil || s.Store.Path() == ":memory:" {
		return ":memory:"
	}
	return filepath.Dir(s.Store.Path())
}

// IsCustomDataDir reports whether mora.db is stored outside DefaultDataDir.
func (s *State) IsCustomDataDir() bool {
	if s.DefaultDataDir == "" || s.Store == nil || s.Store.Path() == ":memory:" {
		return false
	}
	return filepath.Clean(filepath.Dir(s.Store.Path())) != filepath.Clean(s.DefaultDataDir)
}

// SetFontSize updates and persists the base reading/editor font size (12–20 pt).
func (s *State) SetFontSize(pt int) {
	pt = min(max(pt, 12), 20)
	if s.FontSize == pt {
		return
	}
	s.FontSize = pt
	if s.Store != nil {
		_ = s.Store.SetPref("font_size", strconv.Itoa(pt))
	}
	s.notifyStateChanged()
}

// BumpFontSize adjusts FontSize by delta (for ⌘+ / ⌘- shortcuts).
func (s *State) BumpFontSize(delta int) {
	s.SetFontSize(s.FontSize + delta)
}

// ResetFontSize resets FontSize to the default 14 pt (⌘0).
func (s *State) ResetFontSize() {
	s.SetFontSize(14)
}

// SetBodyFont updates and persists the prose font family ("" for system default).
func (s *State) SetBodyFont(family string) {
	if s.BodyFont == family {
		return
	}
	s.BodyFont = family
	if s.Store != nil {
		_ = s.Store.SetPref("body_font", family)
	}
	s.notifyStateChanged()
}

// SetCodeFont updates and persists the monospace code font family ("" for system monospace).
func (s *State) SetCodeFont(family string) {
	if s.CodeFont == family {
		return
	}
	s.CodeFont = family
	if s.Store != nil {
		_ = s.Store.SetPref("code_font", family)
	}
	s.notifyStateChanged()
}

// EffectiveCodeFont returns the resolved monospace font family name.
func (s *State) EffectiveCodeFont() string {
	if s.CodeFont != "" {
		return s.CodeFont
	}
	return "Menlo"
}

// SetLanguage updates the active UI language ("", "zh-Hans", or "en"), persists it,
// and notifies MyGo so built-in components switch language immediately.
func (s *State) SetLanguage(tag string) {
	if s.Language == tag {
		return
	}
	s.Language = tag
	if s.Store != nil {
		_ = s.Store.SetPref("language", tag)
	}
	if s.OnLocaleChange != nil {
		s.OnLocaleChange(tag)
	}
}

// SetAppearance updates and persists the theme appearance preference.
func (s *State) SetAppearance(a Appearance) {
	if s.Appearance == a {
		return
	}
	s.Appearance = a
	if s.Store != nil {
		val := "system"
		if a == AppearanceLight {
			val = "light"
		} else if a == AppearanceDark {
			val = "dark"
		}
		_ = s.Store.SetPref("appearance", val)
	}
	s.notifyStateChanged()
}

// SetShowBrackets updates and persists whether [[ ]] brackets are shown on rendered links.
func (s *State) SetShowBrackets(on bool) {
	if s.ShowBrackets == on {
		return
	}
	s.ShowBrackets = on
	if s.Store != nil {
		val := "1"
		if !on {
			val = "0"
		}
		_ = s.Store.SetPref("show_brackets", val)
	}
	s.notifyStateChanged()
}

func (s *State) notifyStateChanged() {
	if s.OnStateChanged != nil {
		s.OnStateChanged()
	}
}

func (s *State) notifyLocalWrite() {
	if s.Store != nil {
		if n, err := s.Store.CountOutboxOps(); err == nil {
			s.SyncPendingOps = n
		}
	}
	if s.OnLocalWrite != nil {
		s.OnLocalWrite()
	}
}

// LoadSyncConfig populates the Settings form fields from cfg.
func (s *State) LoadSyncConfig(cfg syncengine.Config) {
	cfg = cfg.Normalized()
	s.SyncProvider = cfg.Provider
	s.SyncEndpoint = cfg.Endpoint
	s.SyncRegion = cfg.Region
	s.SyncBucket = cfg.Bucket
	s.SyncUsername = cfg.Username
	s.SyncSecret = cfg.Secret
	s.SyncPrefix = cfg.Prefix
	s.SyncPassphrase = cfg.Passphrase
	s.SyncEnabled = cfg.Enabled()
}

// CurrentSyncConfig builds a syncengine.Config from the live Settings form fields.
func (s *State) CurrentSyncConfig() syncengine.Config {
	return syncengine.Config{
		Provider:   s.SyncProvider,
		Endpoint:   s.SyncEndpoint,
		Region:     s.SyncRegion,
		Bucket:     s.SyncBucket,
		Username:   s.SyncUsername,
		Secret:     s.SyncSecret,
		Prefix:     s.SyncPrefix,
		Passphrase: s.SyncPassphrase,
	}.Normalized()
}

// ApplySyncStatus updates the live UI sync indicators from Manager's status snapshot.
func (s *State) ApplySyncStatus(st syncengine.StatusSnapshot) {
	s.SyncEnabled = st.Enabled
	s.SyncInProgress = st.Syncing
	s.SyncPendingOps = st.PendingOps
	s.SyncLastSyncedAt = st.LastSyncedAt
	s.SyncLastError = st.LastError
	s.notifyStateChanged()
}

// ReloadAfterSync refreshes pages and cached outline documents from SQLite after remote changes arrive.
func (s *State) ReloadAfterSync() {
	if s.Store == nil {
		return
	}
	for pageID, doc := range s.Outlines {
		if doc == nil {
			continue
		}
		// Avoid yanking the cursor out from under a block currently being typed in.
		if doc.FocusedID != "" {
			continue
		}
		fresh, err := LoadOutline(s.Store, pageID)
		if err != nil {
			continue
		}
		fresh.ZoomBlockID = doc.ZoomBlockID
		fresh.OnLinksChanged = doc.OnLinksChanged
		fresh.OnActive = doc.OnActive
		s.Outlines[pageID] = fresh
	}
	s.ReloadPages()
}

// ActiveEditingDoc returns the currently focused OutlineDoc and BlockNode, if any.
func (s *State) ActiveEditingDoc() (*OutlineDoc, *BlockNode) {
	if s.ActiveOutlinePageID != "" {
		if doc := s.Outlines[s.ActiveOutlinePageID]; doc != nil && doc.FocusedID != "" {
			if n := doc.ByID[doc.FocusedID]; n != nil {
				return doc, n
			}
		}
	}
	for _, doc := range s.Outlines {
		if doc != nil && doc.FocusedID != "" {
			if n := doc.ByID[doc.FocusedID]; n != nil {
				return doc, n
			}
		}
	}
	return nil, nil
}

// ReloadPages refreshes pages, backlink counts, attribute usage, and task badge from SQLite.
func (s *State) ReloadPages() {
	if s.Store == nil {
		return
	}
	if pages, err := s.Store.ListPages(); err == nil {
		s.Pages = pages
	}
	if counts, err := s.Store.CountBacklinksByPage(); err == nil {
		s.BacklinkCounts = counts
	}
	if usage, err := s.Store.AttributeKeyUsage(); err == nil {
		s.AttrUsage = usage
	}
	if n, err := s.Store.CountDueOrOverdueOpenTasks(s.TodayJournalTitle()); err == nil {
		s.TodayTaskBadge = n
	}
	if n, err := s.Store.CountOutboxOps(); err == nil {
		s.SyncPendingOps = n
		if n > 0 && s.OnLocalWrite != nil {
			s.OnLocalWrite()
		}
	}
	s.notifyStateChanged()
}

// Current returns the currently active route.
func (s *State) Current() Route {
	return s.History[s.At]
}

// Navigate pushes r onto the history stack if it differs from the active route.
func (s *State) Navigate(r Route) {
	if s.Current() == r {
		return
	}
	s.History = append(s.History[:s.At+1], r)
	s.At++
	s.BacklinkQuery = ""
	s.AddingAttr = false
	if r.Kind == RoutePage && r.PageTitle != "" {
		if p, ok := s.PageByTitle(r.PageTitle); ok && s.Store != nil {
			_ = s.Store.TouchPageViewed(p.ID)
			s.ReloadPages()
		}
	}
}

// OpenSettingsTab selects tab and navigates to the Settings view.
func (s *State) OpenSettingsTab(tab SettingsTab) {
	if tab == "" {
		tab = SettingsTabGeneral
	}
	s.SettingsTab = tab
	s.Navigate(Route{Kind: RouteSettings})
}

// OpenPage navigates to an existing named page.
func (s *State) OpenPage(title string) {
	if s.OnOpenPage != nil {
		if p, ok := s.PageByTitle(title); ok && s.Store != nil {
			_ = s.Store.TouchPageViewed(p.ID)
			s.ReloadPages()
		}
		s.OnOpenPage(title)
		return
	}
	s.Navigate(Route{Kind: RoutePage, PageTitle: title})
}

// OpenOrCreatePage ensures a page with title exists in SQLite and opens it.
func (s *State) OpenOrCreatePage(title string) {
	title = strings.TrimSpace(title)
	if title == "" {
		return
	}
	if s.Store != nil {
		if _, err := s.Store.GetOrCreatePageByTitle(title, false, ""); err == nil {
			s.ReloadPages()
		}
	}
	s.OpenPage(title)
}

// TodayJournalTitle returns today's journal title in YYYY-MM-DD format.
func (s *State) TodayJournalTitle() string {
	return time.Now().Format("2006-01-02")
}

// JournalDays returns the reverse-chronological list of days currently displayed in Journals.
func (s *State) JournalDays() []time.Time {
	anchor := s.JournalAnchor
	if anchor.IsZero() {
		anchor = time.Now()
	}
	n := s.JournalDaysCount
	if n < 1 {
		n = 3
	}
	days := make([]time.Time, 0, n)
	for i := 0; i < n; i++ {
		days = append(days, anchor.AddDate(0, 0, -i))
	}
	return days
}

// ResetJournalsToToday resets the Journals stream anchor to today.
func (s *State) ResetJournalsToToday() {
	s.JournalAnchor = time.Now()
	s.JournalDaysCount = 3
	s.JumpDate = time.Time{}
}

// JumpToJournalDate shifts the Journals stream to start from day.
func (s *State) JumpToJournalDate(day time.Time) {
	if day.IsZero() {
		return
	}
	s.JournalAnchor = day
	if s.JournalDaysCount < 3 {
		s.JournalDaysCount = 3
	}
	s.Navigate(Route{Kind: RouteJournals})
}

// LoadMoreJournals appends 5 earlier days to the continuous Journals stream.
func (s *State) LoadMoreJournals() {
	s.JournalDaysCount += 5
}

// PageByTitle returns the cached store.Page matching title.
func (s *State) PageByTitle(title string) (store.Page, bool) {
	for _, p := range s.Pages {
		if p.Title == title {
			return p, true
		}
	}
	return store.Page{}, false
}

// ToggleFavorite flips the favorite status of a page and persists it to SQLite.
func (s *State) ToggleFavorite(pageID string) {
	for i, p := range s.Pages {
		if p.ID == pageID {
			next := !p.IsFavorite
			s.Pages[i].IsFavorite = next
			if s.Store != nil {
				_ = s.Store.SetPageFavorite(pageID, next)
				s.ReloadPages()
			}
			return
		}
	}
}

// AttributesForPage loads all structured attributes for pageID.
func (s *State) AttributesForPage(pageID string) []store.PageAttribute {
	if s.Store == nil || pageID == "" {
		return nil
	}
	attrs, err := s.Store.ListPageAttributes(pageID)
	if err != nil {
		return nil
	}
	return attrs
}

// SaveNewAttribute persists the form fields (NewAttrKey/Type/Value) onto pageID.
func (s *State) SaveNewAttribute(pageID string) error {
	if s.Store == nil || strings.TrimSpace(s.NewAttrKey) == "" {
		return nil
	}
	_, err := s.Store.UpsertPageAttribute(store.PageAttribute{
		PageID: pageID,
		Key:    s.NewAttrKey,
		Type:   s.NewAttrType,
		Value:  s.NewAttrValue,
	})
	if err != nil {
		return err
	}
	s.NewAttrKey = ""
	s.NewAttrValue = ""
	s.NewAttrType = "text"
	s.AddingAttr = false
	s.ReloadPages()
	return nil
}

// DeleteAttribute removes an attribute and refreshes backlink/usage counts.
func (s *State) DeleteAttribute(attrID string) {
	if s.Store == nil {
		return
	}
	if err := s.Store.DeletePageAttribute(attrID); err == nil {
		s.ReloadPages()
	}
}

// OutlineForPage returns (loading or creating if needed) the live OutlineDoc for title.
func (s *State) OutlineForPage(title string, isJournal bool) *OutlineDoc {
	var pageID string
	for _, p := range s.Pages {
		if p.Title == title {
			pageID = p.ID
			break
		}
	}
	if pageID == "" && s.Store != nil {
		journalDay := ""
		if isJournal {
			journalDay = title
		}
		if p, err := s.Store.GetOrCreatePageByTitle(title, isJournal, journalDay); err == nil {
			pageID = p.ID
			s.ReloadPages()
		}
	}
	if pageID == "" {
		pageID = "mem-" + title
	}
	if doc, ok := s.Outlines[pageID]; ok {
		return doc
	}
	doc, err := LoadOutline(s.Store, pageID)
	if err != nil {
		doc, _ = LoadOutline(nil, pageID)
	}
	doc.OnLinksChanged = func() {
		s.ReloadPages()
	}
	doc.OnActive = func(pid string) {
		s.ActiveOutlinePageID = pid
	}
	s.Outlines[pageID] = doc
	return doc
}

// ActiveOutline returns the currently focused or most recently edited OutlineDoc for the active route.
func (s *State) ActiveOutline() *OutlineDoc {
	cur := s.Current()
	switch cur.Kind {
	case RoutePage:
		if cur.PageTitle != "" {
			return s.OutlineForPage(cur.PageTitle, false)
		}
	case RouteJournals:
		if s.ActiveOutlinePageID != "" {
			if doc, ok := s.Outlines[s.ActiveOutlinePageID]; ok && (doc.FocusedID != "" || doc.CanUndo() || doc.CanRedo()) {
				return doc
			}
		}
		for _, doc := range s.Outlines {
			if doc.FocusedID != "" {
				return doc
			}
		}
		if s.ActiveOutlinePageID != "" {
			if doc, ok := s.Outlines[s.ActiveOutlinePageID]; ok {
				return doc
			}
		}
		return s.OutlineForPage(s.TodayJournalTitle(), true)
	}
	return nil
}

// Undo reverts the last edit in the active outliner document.
func (s *State) Undo() bool {
	doc := s.ActiveOutline()
	if doc == nil {
		return false
	}
	return doc.Undo()
}

// Redo re-applies the last undone edit in the active outliner document.
func (s *State) Redo() bool {
	doc := s.ActiveOutline()
	if doc == nil {
		return false
	}
	return doc.Redo()
}

// ToggleTaskBlock flips a task block between TODO and DONE, syncing both SQLite and any cached OutlineDoc.
func (s *State) ToggleTaskBlock(blockID, pageID string) {
	if s.Store == nil {
		return
	}
	if doc, ok := s.Outlines[pageID]; ok {
		if _, exists := doc.ByID[blockID]; exists {
			doc.RecordStructuralUndo(doc.FocusedID, doc.LastSelEnd, "", "")
		}
	}
	next, err := s.Store.ToggleTask(blockID)
	if err != nil {
		return
	}
	if doc, ok := s.Outlines[pageID]; ok {
		if n, exists := doc.ByID[blockID]; exists {
			n.Content = next
			meta := parser.ParseBlockTask(next, time.Now())
			n.TaskStatus = meta.Status
			n.TaskPrio = meta.Priority
			n.TaskDue = meta.Due
		}
	}
	s.ReloadPages()
}

// AddQuickTask parses natural-language input and inserts a new TODO block into today's journal.
func (s *State) AddQuickTask(raw string) error {
	meta := parser.ParseQuickTask(raw, time.Now())
	if !meta.IsTask || strings.TrimSpace(meta.Title) == "" {
		return nil
	}
	formatted := parser.FormatTaskBlock(meta)
	today := s.TodayJournalTitle()
	doc := s.OutlineForPage(today, true)

	lastKey := ""
	if len(doc.Roots) > 0 {
		lastKey = doc.Roots[len(doc.Roots)-1].SortKey
	}
	blk := store.Block{
		PageID:  doc.PageID,
		SortKey: store.KeyBetween(lastKey, ""),
		Content: formatted,
	}
	if s.Store != nil {
		var err error
		blk, err = s.Store.InsertBlock(blk)
		if err != nil {
			return err
		}
	}
	node := &BlockNode{Block: blk}
	doc.ByID[node.ID] = node
	doc.Roots = append(doc.Roots, node)
	s.ReloadPages()
	return nil
}

// TodayOpenTasks returns open tasks that are overdue or due today (for Journals Today's Tasks card).
func (s *State) TodayOpenTasks() []store.TaskItem {
	if s.Store == nil {
		return nil
	}
	all, err := s.Store.ListTasks("todo")
	if err != nil {
		return nil
	}
	today := s.TodayJournalTitle()
	var out []store.TaskItem
	for _, t := range all {
		if t.Due != "" && t.Due <= today {
			out = append(out, t)
		}
	}
	return out
}

// TaskGroups returns grouped tasks for the Tasks view given active tab, priority filter, and page filter.
// Tab: 0=Today, 1=Upcoming, 2=All open, 3=Completed.
func (s *State) TaskGroups() ([]TaskGroup, int, [4]int) {
	var tabCounts [4]int
	if s.Store == nil {
		return nil, 0, tabCounts
	}
	all, err := s.Store.ListTasks("")
	if err != nil {
		return nil, 0, tabCounts
	}

	now := time.Now()
	today := now.Format("2006-01-02")
	weekEnd := now.AddDate(0, 0, 7).Format("2006-01-02")

	var filtered []store.TaskItem
	for _, item := range all {
		// Tab badge counts (before prio/page filters)
		if item.Status == "done" {
			tabCounts[3]++
		} else {
			tabCounts[2]++
			if item.Due != "" && item.Due <= today {
				tabCounts[0]++
			}
			if item.Due != "" {
				tabCounts[1]++
			}
		}

		// Filter by active tab
		switch s.TasksTab {
		case 0: // Today (overdue + today)
			if item.Status != "todo" || item.Due == "" || item.Due > today {
				continue
			}
		case 1: // Upcoming (scheduled open tasks)
			if item.Status != "todo" || item.Due == "" {
				continue
			}
		case 2: // All open
			if item.Status != "todo" {
				continue
			}
		case 3: // Completed
			if item.Status != "done" {
				continue
			}
		}

		if s.TaskPrioFilter > 0 && item.Priority != s.TaskPrioFilter {
			continue
		}
		if s.TaskPageFilter != "" && item.PageID != s.TaskPageFilter {
			continue
		}
		filtered = append(filtered, item)
	}

	if s.TasksTab == 3 {
		if len(filtered) == 0 {
			return nil, 0, tabCounts
		}
		return []TaskGroup{{Key: "done", Title: "Completed", Items: filtered}}, len(filtered), tabCounts
	}

	buckets := map[string]*TaskGroup{
		"overdue": {Key: "overdue", Title: "Overdue", Overdue: true},
		"today":   {Key: "today", Title: "Today · " + today},
		"week":    {Key: "week", Title: "This Week"},
		"later":   {Key: "later", Title: "Later"},
		"nodate":  {Key: "nodate", Title: "No Date"},
	}
	for _, item := range filtered {
		switch {
		case item.Due == "":
			buckets["nodate"].Items = append(buckets["nodate"].Items, item)
		case item.Due < today:
			buckets["overdue"].Items = append(buckets["overdue"].Items, item)
		case item.Due == today:
			buckets["today"].Items = append(buckets["today"].Items, item)
		case item.Due <= weekEnd:
			buckets["week"].Items = append(buckets["week"].Items, item)
		default:
			buckets["later"].Items = append(buckets["later"].Items, item)
		}
	}

	order := []string{"overdue", "today", "week", "later", "nodate"}
	var groups []TaskGroup
	for _, k := range order {
		if len(buckets[k].Items) > 0 {
			groups = append(groups, *buckets[k])
		}
	}
	return groups, len(filtered), tabCounts
}

// SearchTasks returns tasks matching query for the ⌘K Command Palette.
func (s *State) SearchTasks(query string, limit int) []store.TaskItem {
	if s.Store == nil {
		return nil
	}
	all, err := s.Store.ListTasks("")
	if err != nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(query))
	var out []store.TaskItem
	for _, t := range all {
		if q != "" &&
			!strings.Contains(strings.ToLower(t.Title), q) &&
			!strings.Contains(strings.ToLower(t.PageTitle), q) &&
			!strings.Contains(strings.ToLower(t.Content), q) {
			continue
		}
		out = append(out, t)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// BacklinkGroupsForPage queries SQLite for incoming references to pageID, filters by query,
// and groups them by source page.
func (s *State) BacklinkGroupsForPage(pageID, query string) ([]BacklinkGroup, int) {
	if s.Store == nil || pageID == "" {
		return nil, 0
	}
	all, err := s.Store.ListBacklinks(pageID)
	if err != nil || len(all) == 0 {
		return nil, 0
	}

	q := strings.ToLower(strings.TrimSpace(query))
	var groups []BacklinkGroup
	idxByPage := map[string]int{}
	totalMatched := 0

	for _, bl := range all {
		if q != "" {
			match := strings.Contains(strings.ToLower(bl.SourceTitle), q) ||
				strings.Contains(strings.ToLower(bl.BlockContent), q) ||
				strings.Contains(strings.ToLower(bl.ViaAttribute), q)
			if !match {
				continue
			}
		}
		totalMatched++
		if idx, ok := idxByPage[bl.SourcePageID]; ok {
			groups[idx].Items = append(groups[idx].Items, bl)
		} else {
			idxByPage[bl.SourcePageID] = len(groups)
			groups = append(groups, BacklinkGroup{
				SourcePageID: bl.SourcePageID,
				SourceTitle:  bl.SourceTitle,
				IsJournal:    bl.IsJournal,
				Items:        []store.Backlink{bl},
			})
		}
	}
	return groups, totalMatched
}

// PageTitleByID looks up a page's title from the cached page list.
func (s *State) PageTitleByID(pageID string) string {
	for _, p := range s.Pages {
		if p.ID == pageID {
			return p.Title
		}
	}
	return ""
}

// CanBack reports whether navigating back is possible.
func (s *State) CanBack() bool { return s.At > 0 }

// CanForward reports whether navigating forward is possible.
func (s *State) CanForward() bool { return s.At < len(s.History)-1 }

// Back moves one step backward in navigation history.
func (s *State) Back() {
	if s.CanBack() {
		s.At--
	}
}

// Forward moves one step forward in navigation history.
func (s *State) Forward() {
	if s.CanForward() {
		s.At++
	}
}

// Favorites returns favorited pages.
func (s *State) Favorites() []store.Page {
	var out []store.Page
	for _, p := range s.Pages {
		if p.IsFavorite {
			out = append(out, p)
		}
	}
	return out
}

// Recent returns the most recently viewed pages (up to 6).
func (s *State) Recent() []store.Page {
	cp := append([]store.Page(nil), s.Pages...)
	sort.SliceStable(cp, func(i, j int) bool {
		if cp[i].LastViewed != cp[j].LastViewed {
			return cp[i].LastViewed > cp[j].LastViewed
		}
		return cp[i].UpdatedAt > cp[j].UpdatedAt
	})
	limit := min(len(cp), 6)
	return cp[:limit]
}

// FilterPages returns pages matching query case-insensitively.
func (s *State) FilterPages(query string) []store.Page {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return s.Pages
	}
	var out []store.Page
	for _, p := range s.Pages {
		if strings.Contains(strings.ToLower(p.Title), q) {
			out = append(out, p)
		}
	}
	return out
}

// SearchBlocks queries SQLite FTS5 for matching blocks.
func (s *State) SearchBlocks(query string, limit int) []store.Block {
	q := strings.TrimSpace(query)
	if q == "" || s.Store == nil {
		return nil
	}
	hits, err := s.Store.SearchBlocks(q, limit)
	if err != nil {
		return nil
	}
	return hits
}

// CreateAndOpenPage persists a new page (if Store is attached) and navigates to it.
func (s *State) CreateAndOpenPage(title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil
	}
	if s.Store != nil {
		if _, err := s.Store.CreatePage(title); err != nil {
			return err
		}
		s.ReloadPages()
	} else {
		s.Pages = append([]store.Page{{ID: "mem-" + title, Title: title}}, s.Pages...)
	}
	s.OpenPage(title)
	return nil
}

// RequestDeletePage opens the delete confirmation modal for a page.
func (s *State) RequestDeletePage(pageID, title string) {
	if pageID == "" {
		return
	}
	s.DeletePageID = pageID
	s.DeletePageTitle = title
	s.DeletePageOpen = true
}

// ConfirmDeletePage deletes the pending page, removes it from cached outlines and history,
// and navigates away if the user is currently viewing it.
func (s *State) ConfirmDeletePage() error {
	pageID := s.DeletePageID
	title := s.DeletePageTitle
	s.DeletePageOpen = false
	s.DeletePageID = ""
	s.DeletePageTitle = ""
	if pageID == "" {
		return nil
	}
	if s.Store != nil {
		if err := s.Store.DeletePage(pageID); err != nil {
			return err
		}
	} else {
		filtered := s.Pages[:0]
		for _, p := range s.Pages {
			if p.ID != pageID {
				filtered = append(filtered, p)
			}
		}
		s.Pages = filtered
	}
	delete(s.Outlines, pageID)
	if s.ActiveOutlinePageID == pageID {
		s.ActiveOutlinePageID = ""
	}

	// Prune deleted page from navigation history and navigate to All Pages if currently viewing it.
	cur := s.Current()
	viewingDeleted := cur.Kind == RoutePage && cur.PageTitle == title
	if len(s.History) > 0 {
		newHist := make([]Route, 0, len(s.History))
		newAt := s.At
		for i, r := range s.History {
			if r.Kind == RoutePage && r.PageTitle == title {
				if i <= s.At && newAt > 0 {
					newAt--
				}
				continue
			}
			newHist = append(newHist, r)
		}
		if len(newHist) == 0 {
			newHist = []Route{{Kind: RouteAllPages}}
			newAt = 0
		} else if newAt >= len(newHist) {
			newAt = len(newHist) - 1
		}
		s.History = newHist
		s.At = newAt
	}
	if viewingDeleted && s.Current().Kind != RouteAllPages {
		s.Navigate(Route{Kind: RouteAllPages})
	}

	s.ReloadPages()
	return nil
}
