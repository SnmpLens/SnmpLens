//go:build !race || (amd64 && !purego)

package accounts

// ours is what a password of this program takes.
var ours = work{memory: 64 * 1024, times: 3, lanes: 4}
