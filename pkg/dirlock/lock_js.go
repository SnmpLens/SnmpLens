package dirlock

import "sync"

// In a browser (design/wasm-demo.md) the only process is the page's, and its
// files are its own: a lock is held against the page alone.
var held sync.Map

func lockFile(path string) (func(), error) {
	if _, taken := held.LoadOrStore(path, true); taken {
		return nil, ErrInUse
	}
	return func() { held.Delete(path) }, nil
}
