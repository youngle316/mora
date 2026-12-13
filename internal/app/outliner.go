package app

import (
	"sort"

	"github.com/yanglele/mora/internal/store"
)

// BlockNode is an in-memory tree node corresponding to a persisted store.Block.
type BlockNode struct {
	store.Block
	Children []*BlockNode
}

// VisibleRow is one flattened visible block for rendering or keyboard navigation.
type VisibleRow struct {
	Node        *BlockNode
	Depth       int
	HasChildren bool
}

// OutlineDoc holds the live block tree and editing focus state for a single page.
type OutlineDoc struct {
	PageID string
	Store  *store.Store

	Roots []*BlockNode
	ByID  map[string]*BlockNode

	FocusedID       string
	PendingFocusID  string
	PendingCaret    int // -1 means end of block
	LastSelStart    int
	LastSelEnd      int
	LastFocusedText string

	ZoomBlockID    string // non-empty when zoomed into a subtree
	OnLinksChanged func()
}

// LoadOutline loads all blocks for pageID from st and ensures at least one root block exists.
func LoadOutline(st *store.Store, pageID string) (*OutlineDoc, error) {
	doc := &OutlineDoc{
		PageID:       pageID,
		Store:        st,
		ByID:         map[string]*BlockNode{},
		PendingCaret: -1,
	}

	var blocks []store.Block
	if st != nil {
		var err error
		blocks, err = st.ListBlocksByPage(pageID)
		if err != nil {
			return nil, err
		}
	}

	if len(blocks) == 0 {
		first := store.Block{
			PageID:  pageID,
			SortKey: store.KeyBetween("", ""),
			Content: "",
		}
		if st != nil {
			var err error
			first, err = st.InsertBlock(first)
			if err != nil {
				return nil, err
			}
		} else {
			first.ID = "mem-blk-1"
		}
		blocks = []store.Block{first}
	}

	doc.buildTree(blocks)
	return doc, nil
}

func (d *OutlineDoc) buildTree(blocks []store.Block) {
	d.Roots = nil
	d.ByID = make(map[string]*BlockNode, len(blocks))
	for _, b := range blocks {
		n := &BlockNode{Block: b}
		d.ByID[b.ID] = n
	}
	for _, b := range blocks {
		n := d.ByID[b.ID]
		if b.ParentID == "" {
			d.Roots = append(d.Roots, n)
			continue
		}
		if parent, ok := d.ByID[b.ParentID]; ok {
			parent.Children = append(parent.Children, n)
		} else {
			// Orphan safety fallback: attach at root so content is never lost.
			n.ParentID = ""
			d.Roots = append(d.Roots, n)
		}
	}
	sortChildren(d.Roots)
}

func sortChildren(nodes []*BlockNode) {
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].SortKey != nodes[j].SortKey {
			return nodes[i].SortKey < nodes[j].SortKey
		}
		return nodes[i].CreatedAt < nodes[j].CreatedAt
	})
	for _, n := range nodes {
		if len(n.Children) > 0 {
			sortChildren(n.Children)
		}
	}
}

// VisibleRows returns the flat pre-order list of visible blocks respecting Collapsed state.
func (d *OutlineDoc) VisibleRows() []VisibleRow {
	var rows []VisibleRow
	var walk func(nodes []*BlockNode, depth int)
	walk = func(nodes []*BlockNode, depth int) {
		for _, n := range nodes {
			rows = append(rows, VisibleRow{
				Node:        n,
				Depth:       depth,
				HasChildren: len(n.Children) > 0,
			})
			if !n.Collapsed && len(n.Children) > 0 {
				walk(n.Children, depth+1)
			}
		}
	}
	walk(d.Roots, 0)
	return rows
}

func (d *OutlineDoc) siblingsOf(parentID string) *[]*BlockNode {
	if parentID == "" {
		return &d.Roots
	}
	if p, ok := d.ByID[parentID]; ok {
		return &p.Children
	}
	return &d.Roots
}

func indexOfNode(list []*BlockNode, id string) int {
	for i, n := range list {
		if n.ID == id {
			return i
		}
	}
	return -1
}

// RequestFocus schedules focus onto id with the given rune caret (-1 for end of text).
func (d *OutlineDoc) RequestFocus(id string, caret int) {
	d.FocusedID = id
	d.PendingFocusID = id
	d.PendingCaret = caret
	if n, ok := d.ByID[id]; ok {
		d.LastFocusedText = n.Content
		pos := caret
		rlen := len([]rune(n.Content))
		if pos < 0 || pos > rlen {
			pos = rlen
		}
		d.LastSelStart, d.LastSelEnd = pos, pos
	}
}

// EstimateLiveCaret computes the best rune caret offset inside OnTextKey even if
// the user typed characters before the next frame rebuilt TextSelection().
func (d *OutlineDoc) EstimateLiveCaret(liveText string) (start, end int) {
	liveRunes := len([]rune(liveText))
	if liveText == d.LastFocusedText {
		s := min(max(d.LastSelStart, 0), liveRunes)
		e := min(max(d.LastSelEnd, 0), liveRunes)
		return s, e
	}
	oldRunes := len([]rune(d.LastFocusedText))
	delta := liveRunes - oldRunes
	pos := min(max(d.LastSelEnd+delta, 0), liveRunes)
	return pos, pos
}

// SaveContent updates a block's content in memory and persists it to SQLite.
func (d *OutlineDoc) SaveContent(id, content string) error {
	n, ok := d.ByID[id]
	if !ok {
		return nil
	}
	if n.Content == content {
		return nil
	}
	n.Content = content
	if d.Store != nil {
		if err := d.Store.UpdateBlockContent(id, content); err != nil {
			return err
		}
		if d.OnLinksChanged != nil {
			d.OnLinksChanged()
		}
	}
	return nil
}

// BreadcrumbChain returns the ancestor chain from root down to ZoomBlockID.
func (d *OutlineDoc) BreadcrumbChain() []*BlockNode {
	if d.ZoomBlockID == "" {
		return nil
	}
	var chain []*BlockNode
	cur := d.ByID[d.ZoomBlockID]
	for cur != nil {
		chain = append(chain, cur)
		if cur.ParentID == "" {
			break
		}
		cur = d.ByID[cur.ParentID]
	}
	// Reverse to root -> zoomed block order.
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain
}

// ApplyWikiCompletion replaces an open [[query ending at caretRune with [[targetTitle]].
func (d *OutlineDoc) ApplyWikiCompletion(id, liveText string, openRune, caretRune int, targetTitle string) (string, int) {
	runes := []rune(liveText)
	openRune = min(max(openRune, 0), len(runes))
	caretRune = min(max(caretRune, openRune), len(runes))

	before := string(runes[:openRune])
	after := string(runes[caretRune:])
	inserted := "[[" + targetTitle + "]]"
	// Avoid duplicating closing brackets if already immediately after caret.
	if len(after) >= 2 && after[:2] == "]]" {
		after = after[2:]
	}
	next := before + inserted + after
	newCaret := len([]rune(before)) + len([]rune(inserted))
	_ = d.SaveContent(id, next)
	d.RequestFocus(id, newCaret)
	return next, newCaret
}

// SetCollapsed toggles or sets the collapsed state of a block and persists it.
func (d *OutlineDoc) SetCollapsed(id string, collapsed bool) error {
	n, ok := d.ByID[id]
	if !ok || n.Collapsed == collapsed {
		return nil
	}
	n.Collapsed = collapsed
	if d.Store != nil {
		return d.Store.UpdateBlockCollapsed(id, collapsed)
	}
	return nil
}

// ToggleCollapse flips a block's collapsed state.
func (d *OutlineDoc) ToggleCollapse(id string) error {
	n, ok := d.ByID[id]
	if !ok || len(n.Children) == 0 {
		return nil
	}
	return d.SetCollapsed(id, !n.Collapsed)
}

// SplitBlock handles Enter inside a block:
//   - If the block is empty and indented, outdent it instead of stacking empty children.
//   - If the caret is at the end of a block with expanded children, insert a new first child.
//   - Otherwise split text at caretRune and insert a new sibling directly below.
func (d *OutlineDoc) SplitBlock(id, liveText string, caretRune int) (string, int, error) {
	n, ok := d.ByID[id]
	if !ok {
		return "", 0, nil
	}
	if liveText == "" && n.ParentID != "" {
		if d.OutdentBlock(id, "") {
			return id, 0, nil
		}
	}

	runes := []rune(liveText)
	caretRune = min(max(caretRune, 0), len(runes))
	before := string(runes[:caretRune])
	after := string(runes[caretRune:])

	if err := d.SaveContent(id, before); err != nil {
		return "", 0, err
	}

	var parentID, sortKey string
	var insertIdx int
	var targetList *[]*BlockNode

	if len(n.Children) > 0 && !n.Collapsed && caretRune == len(runes) {
		// Enter at end of an expanded parent inserts a new first child.
		parentID = n.ID
		sortKey = store.KeyBetween("", n.Children[0].SortKey)
		targetList = &n.Children
		insertIdx = 0
	} else {
		parentID = n.ParentID
		targetList = d.siblingsOf(parentID)
		idx := indexOfNode(*targetList, id)
		nextKey := ""
		if idx+1 < len(*targetList) {
			nextKey = (*targetList)[idx+1].SortKey
		}
		sortKey = store.KeyBetween(n.SortKey, nextKey)
		insertIdx = idx + 1
	}

	blk := store.Block{
		PageID:   d.PageID,
		ParentID: parentID,
		SortKey:  sortKey,
		Content:  after,
	}
	if d.Store != nil {
		var err error
		blk, err = d.Store.InsertBlock(blk)
		if err != nil {
			return "", 0, err
		}
	} else {
		blk.ID = "mem-blk-" + sortKey
	}

	newNode := &BlockNode{Block: blk}
	d.ByID[newNode.ID] = newNode
	s := *targetList
	s = append(s, nil)
	copy(s[insertIdx+1:], s[insertIdx:])
	s[insertIdx] = newNode
	*targetList = s

	d.RequestFocus(newNode.ID, 0)
	return newNode.ID, 0, nil
}

// IndentBlock moves id to become the last child of its previous sibling (Tab).
func (d *OutlineDoc) IndentBlock(id, liveText string) bool {
	n, ok := d.ByID[id]
	if !ok {
		return false
	}
	_ = d.SaveContent(id, liveText)

	sibs := d.siblingsOf(n.ParentID)
	idx := indexOfNode(*sibs, id)
	if idx <= 0 {
		return false
	}
	prevSib := (*sibs)[idx-1]

	lastKey := ""
	if len(prevSib.Children) > 0 {
		lastKey = prevSib.Children[len(prevSib.Children)-1].SortKey
	}
	newKey := store.KeyBetween(lastKey, "")

	if d.Store != nil {
		if err := d.Store.MoveBlock(n.ID, prevSib.ID, newKey); err != nil {
			return false
		}
	}
	if prevSib.Collapsed {
		_ = d.SetCollapsed(prevSib.ID, false)
	}

	// Remove from old sibling slice and append to prevSib.Children.
	*sibs = append((*sibs)[:idx], (*sibs)[idx+1:]...)
	n.ParentID = prevSib.ID
	n.SortKey = newKey
	prevSib.Children = append(prevSib.Children, n)
	return true
}

// OutdentBlock promotes id to sit right after its current parent (Shift+Tab).
func (d *OutlineDoc) OutdentBlock(id, liveText string) bool {
	n, ok := d.ByID[id]
	if !ok || n.ParentID == "" {
		return false
	}
	_ = d.SaveContent(id, liveText)

	parent, ok := d.ByID[n.ParentID]
	if !ok {
		return false
	}
	grandList := d.siblingsOf(parent.ParentID)
	pIdx := indexOfNode(*grandList, parent.ID)
	if pIdx < 0 {
		return false
	}

	nextKey := ""
	if pIdx+1 < len(*grandList) {
		nextKey = (*grandList)[pIdx+1].SortKey
	}
	newKey := store.KeyBetween(parent.SortKey, nextKey)

	if d.Store != nil {
		if err := d.Store.MoveBlock(n.ID, parent.ParentID, newKey); err != nil {
			return false
		}
	}

	// Remove from parent.Children and insert after parent in grandList.
	cIdx := indexOfNode(parent.Children, n.ID)
	if cIdx >= 0 {
		parent.Children = append(parent.Children[:cIdx], parent.Children[cIdx+1:]...)
	}
	n.ParentID = parent.ParentID
	n.SortKey = newKey

	gl := *grandList
	gl = append(gl, nil)
	copy(gl[pIdx+2:], gl[pIdx+1:])
	gl[pIdx+1] = n
	*grandList = gl
	return true
}

// BackspaceAtStart merges a leaf block back onto the previous visible block.
func (d *OutlineDoc) BackspaceAtStart(id, liveText string) (string, int, bool) {
	n, ok := d.ByID[id]
	if !ok {
		return "", 0, false
	}
	if len(n.Children) > 0 {
		// Never silently delete children; if empty and indented, outdent instead.
		if liveText == "" && n.ParentID != "" && d.OutdentBlock(id, "") {
			return id, 0, true
		}
		return "", 0, false
	}

	rows := d.VisibleRows()
	pos := -1
	for i, r := range rows {
		if r.Node.ID == id {
			pos = i
			break
		}
	}
	if pos <= 0 {
		return "", 0, false
	}

	prev := rows[pos-1].Node
	joinCaret := len([]rune(prev.Content))
	merged := prev.Content + liveText

	if err := d.SaveContent(prev.ID, merged); err != nil {
		return "", 0, false
	}
	if d.Store != nil {
		if err := d.Store.DeleteBlock(id); err != nil {
			return "", 0, false
		}
	}

	sibs := d.siblingsOf(n.ParentID)
	if idx := indexOfNode(*sibs, id); idx >= 0 {
		*sibs = append((*sibs)[:idx], (*sibs)[idx+1:]...)
	}
	delete(d.ByID, id)

	d.RequestFocus(prev.ID, joinCaret)
	return prev.ID, joinCaret, true
}

// PrevVisible returns the ID of the visible row immediately above id, or "".
func (d *OutlineDoc) PrevVisible(id string) string {
	rows := d.VisibleRows()
	for i, r := range rows {
		if r.Node.ID == id && i > 0 {
			return rows[i-1].Node.ID
		}
	}
	return ""
}

// NextVisible returns the ID of the visible row immediately below id, or "".
func (d *OutlineDoc) NextVisible(id string) string {
	rows := d.VisibleRows()
	for i, r := range rows {
		if r.Node.ID == id && i+1 < len(rows) {
			return rows[i+1].Node.ID
		}
	}
	return ""
}
