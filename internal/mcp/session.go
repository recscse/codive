package mcp

import (
	"fmt"
	"sync"
)

type seenEntry struct {
	turn  int
	stamp string
}

// SessionTracker tracks files and symbols delivered to an AI assistant during
// an active MCP connection to eliminate duplicate context in multi-turn dialogues.
type SessionTracker struct {
	mu          sync.RWMutex
	turn        int
	seenFiles   map[string]seenEntry // workspace+relPath -> turn & file stamp
	seenSymbols map[string]int       // symbol key (e.g. "workspace:path:name") -> turn first delivered
}

// NewSessionTracker initializes a new thread-safe session tracker.
func NewSessionTracker() *SessionTracker {
	return &SessionTracker{
		seenFiles:   make(map[string]seenEntry),
		seenSymbols: make(map[string]int),
	}
}

// NextTurn increments and returns the active conversation turn counter.
func (st *SessionTracker) NextTurn() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.turn++
	return st.turn
}

// CurrentTurn returns the current conversation turn counter.
func (st *SessionTracker) CurrentTurn() int {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.turn
}

// CheckAndRecordFile returns true and the turn number if the file skeleton was already delivered.
func (st *SessionTracker) CheckAndRecordFile(relPath string) (bool, int) {
	return st.CheckAndRecordFileStamped(relPath, "")
}

// CheckAndRecordFileStamped returns true and the turn number only if key was
// already delivered with the same content stamp (size/mtime/hash). If the
// file changed, it updates the recorded stamp and returns false so the fresh
// skeleton is delivered.
func (st *SessionTracker) CheckAndRecordFileStamped(key, stamp string) (bool, int) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if e, exists := st.seenFiles[key]; exists && e.stamp == stamp {
		return true, e.turn
	}
	st.seenFiles[key] = seenEntry{turn: st.turn, stamp: stamp}
	return false, 0
}

// CheckAndRecordSymbol returns true and the turn number if the symbol was already delivered.
func (st *SessionTracker) CheckAndRecordSymbol(symKey string) (bool, int) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if t, exists := st.seenSymbols[symKey]; exists {
		return true, t
	}
	st.seenSymbols[symKey] = st.turn
	return false, 0
}

// CompactSymbolRef returns a token-saving reference string for an already-delivered symbol.
func (st *SessionTracker) CompactSymbolRef(name, filePath string, line int, firstTurn int) string {
	return fmt.Sprintf("// [Symbol '%s' already delivered in Turn #%d at %s:%d — pass force=true to reprint full body]\n",
		name, firstTurn, filePath, line)
}

// CompactFileRef returns a token-saving reference string for an already-delivered file skeleton.
func (st *SessionTracker) CompactFileRef(filePath string, firstTurn int) string {
	return fmt.Sprintf("// [File skeleton for '%s' already delivered in Turn #%d — pass force=true to reprint full skeleton]\n",
		filePath, firstTurn)
}

// Reset clears session history.
func (st *SessionTracker) Reset() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.turn = 0
	st.seenFiles = make(map[string]seenEntry)
	st.seenSymbols = make(map[string]int)
}
