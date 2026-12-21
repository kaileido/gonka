package docs

import (
	"bytes"
	"sync"
)

// UpgradeStore is the store whose writes mean the chain may have changed its app version, which the stream does not carry.
const UpgradeStore = "upgrade"

// WindowBlocks is how many heights each guard window lasts: after an upgrade every kind first rebuilds at every height, then every stream-served document is rebuilt and compared, and the start has only the second window.
const WindowBlocks = 100

// Dependencies tells which document kinds a commit event changed, from the store prefixes each kind declared.
// A kind with no declared prefixes is in class mode: it counts as changed at every height, as does every kind when the event cannot say what was written.
// changedAt is the last height at which a kind's prefixes were written, and allChangedAt the last at which every kind changed: the first event, a resync, an event without written prefixes, or a write to the upgrade store.
// It is safe for concurrent use; Apply is called for each event in order.
type Dependencies struct {
	mu              sync.Mutex
	kinds           map[DocKind][]Dep
	changedAt       map[DocKind]int64
	allChangedAt    int64
	disabled        map[DocKind]bool
	classUntil      int64
	fullShadowUntil int64
	started         bool
}

// NewDependencies indexes the prefixes of each kind.
func NewDependencies(kinds map[DocKind][]Dep) *Dependencies {
	return &Dependencies{
		kinds:     kinds,
		changedAt: make(map[DocKind]int64, len(kinds)),
		disabled:  make(map[DocKind]bool),
	}
}

// Apply records the writes of event.
func (d *Dependencies) Apply(event CommitEvent) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.started {
		d.started = true
		d.fullShadowUntil = event.Height + WindowBlocks
		d.allChangedAt = event.Height
	}
	if event.Resync || event.Written == nil {
		d.allChangedAt = max(d.allChangedAt, event.Height)
		return
	}
	for _, written := range event.Written {
		if written.Store == UpgradeStore {
			d.classUntil = event.Height + WindowBlocks
			d.fullShadowUntil = d.classUntil + WindowBlocks
			d.allChangedAt = event.Height
		}
	}
	for kind, deps := range d.kinds {
		if intersects(deps, event.Written) {
			d.changedAt[kind] = max(d.changedAt[kind], event.Height)
		}
	}
}

// KeyHeight is the height a document of kind is keyed by when it is served at committed: the last height its prefixes were written at, so a height that did not write them reuses the document.
// streamed is false when the document is keyed by committed itself, which rebuilds it at every height: the kind declared no prefixes, was disabled, or a guard window or the commit order asks for it.
func (d *Dependencies) KeyHeight(kind DocKind, committed int64) (height int64, streamed bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.kinds[kind]) == 0 || d.disabled[kind] || !d.started || committed <= d.classUntil {
		return committed, false
	}
	changed := max(d.changedAt[kind], d.allChangedAt)
	if changed > committed {
		return committed, false
	}
	return changed, true
}

// Disable puts kind in class mode for good; it reports whether the kind had been streamed.
func (d *Dependencies) Disable(kind DocKind) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.disabled[kind] || len(d.kinds[kind]) == 0 {
		return false
	}
	d.disabled[kind] = true
	return true
}

// Disabled is how many kinds the shadow check turned to class mode.
func (d *Dependencies) Disabled() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.disabled)
}

// ShadowRate is the share of stream-served documents to rebuild and compare at committed: all of them inside the window after a start or an upgrade, base otherwise.
func (d *Dependencies) ShadowRate(committed int64, base float64) float64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	if committed <= d.fullShadowUntil {
		return 1
	}
	return base
}

// intersects reports whether any written unit overlaps a dependency: the same store, and one prefix starts with the other, because a unit names only the first key bytes.
func intersects(deps, written []Dep) bool {
	for _, dep := range deps {
		for _, unit := range written {
			if dep.Store == unit.Store && (bytes.HasPrefix(dep.Prefix, unit.Prefix) || bytes.HasPrefix(unit.Prefix, dep.Prefix)) {
				return true
			}
		}
	}
	return false
}
