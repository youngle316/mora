package app

import (
	"sort"
	"strings"
	"time"

	"github.com/yanglele/mora/internal/store"
)

const (
	maxOutlineUndoSteps  = 100
	textUndoCoalesceSpan = 800 * time.Millisecond
)

type outlineSnapshot struct {
	Blocks    []store.Block
	FocusedID string
	Caret     int
}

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
	PendingSelEnd   int // -2 means collapse to PendingCaret
	LastSelStart    int
	LastSelEnd      int
	LastFocusedText string

	ZoomBlockID    string // non-empty when zoomed into a subtree
	OnLinksChanged func()
	OnActive       func(pageID string)

	undoStack       []outlineSnapshot
	redoStack       []outlineSnapshot
	lastEditBlockID string
	lastEditDir     int // +1 typing, -1 deleting, 0 structural/none
	lastEditAt      time.Time
}

// LoadOutline loads all blocks for pageID from st and ensures at least one root block exists.
func LoadOutline(st *store.Store, pageID string) (*OutlineDoc, error) {
	doc := &OutlineDoc{
		PageID:        pageID,
		Store:         st,
		ByID:          map[string]*BlockNode{},
		PendingCaret:  -1,
		PendingSelEnd: -2,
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
	d.PendingSelEnd = -2
	if d.OnActive != nil {
		d.OnActive(d.PageID)
	}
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

// RequestSelection schedules focus onto id with the given rune selection range [start, end].
func (d *OutlineDoc) RequestSelection(id string, start, end int) {
	d.FocusedID = id
	d.PendingFocusID = id
	d.PendingCaret = start
	d.PendingSelEnd = end
	if d.OnActive != nil {
		d.OnActive(d.PageID)
	}
	if n, ok := d.ByID[id]; ok {
		d.LastFocusedText = n.Content
		rlen := len([]rune(n.Content))
		s := min(max(start, 0), rlen)
		e := min(max(end, s), rlen)
		d.LastSelStart, d.LastSelEnd = s, e
	}
}

// ToggleWrapSelection wraps or unwraps the selected rune range in liveText with delim
// (e.g. "**", "*", "~~", "`", "=="), records an undo checkpoint, and persists the block.
func (d *OutlineDoc) ToggleWrapSelection(id, liveText string, selStart, selEnd int, delim string) (string, int, int) {
	runes := []rune(liveText)
	rlen := len(runes)
	if selStart > selEnd {
		selStart, selEnd = selEnd, selStart
	}
	selStart = min(max(selStart, 0), rlen)
	selEnd = min(max(selEnd, selStart), rlen)

	dRunes := []rune(delim)
	dLen := len(dRunes)
	d.RecordStructuralUndo(id, selEnd, id, liveText)

	var next string
	var nextStart, nextEnd int

	if selStart == selEnd {
		before := string(runes[:selStart])
		after := string(runes[selEnd:])
		next = before + delim + delim + after
		nextStart = selStart + dLen
		nextEnd = nextStart
	} else {
		selected := string(runes[selStart:selEnd])
		// Case A: selection itself already starts and ends with delim
		if selEnd-selStart >= 2*dLen &&
			string(runes[selStart:selStart+dLen]) == delim &&
			string(runes[selEnd-dLen:selEnd]) == delim {
			inner := string(runes[selStart+dLen : selEnd-dLen])
			next = string(runes[:selStart]) + inner + string(runes[selEnd:])
			nextStart = selStart
			nextEnd = selEnd - 2*dLen
		} else if selStart >= dLen && selEnd+dLen <= rlen &&
			string(runes[selStart-dLen:selStart]) == delim &&
			string(runes[selEnd:selEnd+dLen]) == delim {
			// Case B: characters immediately surrounding selection are delim
			next = string(runes[:selStart-dLen]) + selected + string(runes[selEnd+dLen:])
			nextStart = selStart - dLen
			nextEnd = selEnd - dLen
		} else {
			next = string(runes[:selStart]) + delim + selected + delim + string(runes[selEnd:])
			nextStart = selStart + dLen
			nextEnd = selEnd + dLen
		}
	}

	_ = d.SaveContent(id, next)
	d.RequestSelection(id, nextStart, nextEnd)
	return next, nextStart, nextEnd
}

func (d *OutlineDoc) captureSnapshot(focusID string, caret int, overrideID, overrideContent string) outlineSnapshot {
	blocks := make([]store.Block, 0, len(d.ByID))
	var walk func(nodes []*BlockNode)
	walk = func(nodes []*BlockNode) {
		for _, n := range nodes {
			b := n.Block
			if overrideID != "" && b.ID == overrideID {
				b.Content = overrideContent
			}
			blocks = append(blocks, b)
			if len(n.Children) > 0 {
				walk(n.Children)
			}
		}
	}
	walk(d.Roots)
	return outlineSnapshot{
		Blocks:    blocks,
		FocusedID: focusID,
		Caret:     caret,
	}
}

func (d *OutlineDoc) pushUndoSnapshot(snap outlineSnapshot) {
	d.undoStack = append(d.undoStack, snap)
	if len(d.undoStack) > maxOutlineUndoSteps {
		d.undoStack = d.undoStack[len(d.undoStack)-maxOutlineUndoSteps:]
	}
	d.redoStack = nil
	if d.OnActive != nil {
		d.OnActive(d.PageID)
	}
}

// RecordStructuralUndo saves the pre-mutation state of the outline before a structural edit
// (split, delete/merge, indent, outdent, task toggle, autocomplete).
func (d *OutlineDoc) RecordStructuralUndo(focusID string, caret int, overrideID, overrideContent string) {
	d.pushUndoSnapshot(d.captureSnapshot(focusID, caret, overrideID, overrideContent))
	d.lastEditBlockID = ""
	d.lastEditDir = 0
}

// RecordTextEditUndo captures an undo checkpoint before a text edit inside blockID,
// coalescing rapid single-character typing/deleting while separating pauses, direction
// switches, pastes, and bulk deletions (e.g., selecting text and pressing Backspace).
func (d *OutlineDoc) RecordTextEditUndo(blockID, prevContent, newContent string, prevCaret int) {
	if prevContent == newContent {
		return
	}
	now := time.Now()
	delta := len([]rune(newContent)) - len([]rune(prevContent))
	dir := 0
	if delta > 0 {
		dir = 1
	} else if delta < 0 {
		dir = -1
	}

	isBulk := delta > 1 || delta < -1
	needNewStep := len(d.undoStack) == 0 ||
		d.lastEditBlockID != blockID ||
		d.lastEditDir != dir ||
		isBulk ||
		now.Sub(d.lastEditAt) > textUndoCoalesceSpan

	if needNewStep {
		d.pushUndoSnapshot(d.captureSnapshot(blockID, prevCaret, blockID, prevContent))
	} else {
		d.redoStack = nil
		if d.OnActive != nil {
			d.OnActive(d.PageID)
		}
	}
	d.lastEditBlockID = blockID
	d.lastEditDir = dir
	d.lastEditAt = now
}

// CanUndo reports whether at least one outline undo step is available.
func (d *OutlineDoc) CanUndo() bool { return len(d.undoStack) > 0 }

// CanRedo reports whether at least one outline redo step is available.
func (d *OutlineDoc) CanRedo() bool { return len(d.redoStack) > 0 }

// Undo reverts the last text or structural edit (including deleted/merged blocks).
func (d *OutlineDoc) Undo() bool {
	if len(d.undoStack) == 0 {
		return false
	}
	cur := d.captureSnapshot(d.FocusedID, d.LastSelEnd, "", "")
	d.redoStack = append(d.redoStack, cur)
	if len(d.redoStack) > maxOutlineUndoSteps {
		d.redoStack = d.redoStack[len(d.redoStack)-maxOutlineUndoSteps:]
	}
	snap := d.undoStack[len(d.undoStack)-1]
	d.undoStack = d.undoStack[:len(d.undoStack)-1]
	d.applySnapshot(snap)
	return true
}

// Redo re-applies the last undone outline edit.
func (d *OutlineDoc) Redo() bool {
	if len(d.redoStack) == 0 {
		return false
	}
	cur := d.captureSnapshot(d.FocusedID, d.LastSelEnd, "", "")
	d.undoStack = append(d.undoStack, cur)
	if len(d.undoStack) > maxOutlineUndoSteps {
		d.undoStack = d.undoStack[len(d.undoStack)-maxOutlineUndoSteps:]
	}
	snap := d.redoStack[len(d.redoStack)-1]
	d.redoStack = d.redoStack[:len(d.redoStack)-1]
	d.applySnapshot(snap)
	return true
}

func (d *OutlineDoc) applySnapshot(snap outlineSnapshot) {
	if d.Store != nil {
		_ = d.Store.ReplacePageBlocks(d.PageID, snap.Blocks)
	}
	d.buildTree(snap.Blocks)
	d.lastEditBlockID = ""
	d.lastEditDir = 0
	if snap.FocusedID != "" {
		if _, exists := d.ByID[snap.FocusedID]; exists {
			d.RequestFocus(snap.FocusedID, snap.Caret)
		} else {
			d.FocusedID = ""
		}
	} else {
		d.FocusedID = ""
	}
	if d.ZoomBlockID != "" {
		if _, exists := d.ByID[d.ZoomBlockID]; !exists {
			d.ZoomBlockID = ""
		}
	}
	if d.OnLinksChanged != nil {
		d.OnLinksChanged()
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
	d.RecordStructuralUndo(id, caretRune, id, liveText)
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
		if err := d.Store.UpdateBlockCollapsed(id, collapsed); err != nil {
			return err
		}
		if d.OnLinksChanged != nil {
			d.OnLinksChanged()
		}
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
	d.RecordStructuralUndo(id, caretRune, id, liveText)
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
	if d.OnLinksChanged != nil {
		d.OnLinksChanged()
	}
	return newNode.ID, 0, nil
}

// IndentBlock moves id to become the last child of its previous sibling (Tab).
func (d *OutlineDoc) IndentBlock(id, liveText string) bool {
	n, ok := d.ByID[id]
	if !ok {
		return false
	}
	sibs := d.siblingsOf(n.ParentID)
	idx := indexOfNode(*sibs, id)
	if idx <= 0 {
		return false
	}
	d.RecordStructuralUndo(id, d.LastSelEnd, id, liveText)
	_ = d.SaveContent(id, liveText)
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
	if d.OnLinksChanged != nil {
		d.OnLinksChanged()
	}
	return true
}

// OutdentBlock promotes id to sit right after its current parent (Shift+Tab).
func (d *OutlineDoc) OutdentBlock(id, liveText string) bool {
	n, ok := d.ByID[id]
	if !ok || n.ParentID == "" {
		return false
	}
	parent, ok := d.ByID[n.ParentID]
	if !ok {
		return false
	}
	grandList := d.siblingsOf(parent.ParentID)
	pIdx := indexOfNode(*grandList, parent.ID)
	if pIdx < 0 {
		return false
	}
	d.RecordStructuralUndo(id, d.LastSelEnd, id, liveText)
	_ = d.SaveContent(id, liveText)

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
	if d.OnLinksChanged != nil {
		d.OnLinksChanged()
	}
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
	d.RecordStructuralUndo(id, 0, id, liveText)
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
	if d.OnLinksChanged != nil {
		d.OnLinksChanged()
	}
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

// InsertAtCaret inserts text at the current selection/caret position of block id,
// records an undo snapshot, persists the update, and keeps focus on the block.
func (d *OutlineDoc) InsertAtCaret(id, text string) bool {
	n, ok := d.ByID[id]
	if !ok {
		return false
	}
	runes := []rune(n.Content)
	start := d.LastSelStart
	end := d.LastSelEnd
	if start < 0 || start > len(runes) {
		start = len(runes)
	}
	if end < start || end > len(runes) {
		end = start
	}

	d.RecordStructuralUndo(id, end, id, n.Content)
	ins := []rune(text)
	next := string(runes[:start]) + text + string(runes[end:])
	caret := start + len(ins)
	_ = d.SaveContent(id, next)
	d.LastFocusedText = next
	d.RequestFocus(id, caret)
	return true
}

// ToggleBlockTodoPrefix cycles a block's prefix between normal text -> "TODO " -> "DONE " -> normal text.
func (d *OutlineDoc) ToggleBlockTodoPrefix(id string) bool {
	n, ok := d.ByID[id]
	if !ok {
		return false
	}
	old := n.Content
	trimmed := strings.TrimLeft(old, " \t")
	lead := old[:len(old)-len(trimmed)]

	var next string
	var delta int
	switch {
	case strings.HasPrefix(trimmed, "TODO "):
		next = lead + "DONE " + strings.TrimPrefix(trimmed, "TODO ")
		delta = 0
	case strings.HasPrefix(trimmed, "DONE "):
		next = lead + strings.TrimPrefix(trimmed, "DONE ")
		delta = -5
	default:
		next = lead + "TODO " + trimmed
		delta = 5
	}

	d.RecordStructuralUndo(id, d.LastSelEnd, id, old)
	_ = d.SaveContent(id, next)
	d.LastFocusedText = next
	caret := d.LastSelEnd + delta
	rlen := len([]rune(next))
	if caret < 0 {
		caret = 0
	}
	if caret > rlen {
		caret = rlen
	}
	d.RequestFocus(id, caret)
	return true
}

// DismissFocus flushes the active editing block and leaves editing mode.
func (d *OutlineDoc) DismissFocus() {
	if d.FocusedID == "" {
		return
	}
	if n := d.ByID[d.FocusedID]; n != nil {
		_ = d.SaveContent(n.ID, n.Content)
	}
	d.FocusedID = ""
	d.PendingFocusID = ""
}
