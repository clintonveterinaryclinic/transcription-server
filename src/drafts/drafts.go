// Package drafts keeps text in memory that isn't finished yet, and tells everyone who is
// watching when it changes
package drafts

import (
	"sync"

	"github.com/google/uuid"
)

// draft is the one of a single transcription or chat
type draft[T any] struct {
	value T

	// Closed when there is a new value, and then replaced
	changed chan struct{}
}

// Drafts has one draft for each UUID
type Drafts[T any] struct {
	mutex  sync.Mutex
	drafts map[uuid.UUID]*draft[T]
}

// New
//
// # Returns
//
//   - *Drafts[T]: Without any drafts
func New[T any]() *Drafts[T] {
	return &Drafts[T]{drafts: map[uuid.UUID]*draft[T]{}}
}

// Get gets the draft as it is now.
//
// # Parameters
//
//   - id: Of what it's a draft of
//
// # Returns
//
//   - T: The zero value if there isn't one. Don't change it.
//   - <-chan struct{}: Closed the next time that Set is called
func (d *Drafts[T]) Get(id uuid.UUID) (T, <-chan struct{}) {
	d.mutex.Lock()
	defer d.mutex.Unlock()
	current := d.get(id)
	return current.value, current.changed
}

// Set changes the draft, and tells everyone who is watching.
//
// # Parameters
//
//   - id: Of what it's a draft of
//   - value: The zero value if there isn't one anymore
func (d *Drafts[T]) Set(id uuid.UUID, value T) {
	d.mutex.Lock()
	defer d.mutex.Unlock()
	current := d.get(id)
	current.value = value
	close(current.changed)
	current.changed = make(chan struct{})
}

// get needs the mutex. They are small and there is one for each UUID that was used since
// the server started, so they are never removed.
func (d *Drafts[T]) get(id uuid.UUID) *draft[T] {
	current := d.drafts[id]
	if current == nil {
		current = &draft[T]{changed: make(chan struct{})}
		d.drafts[id] = current
	}
	return current
}
