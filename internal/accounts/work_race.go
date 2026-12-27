//go:build race

package accounts

// ours is a twenty-fourth of what a password takes, in a program built with the race detector.
// The tests of a server have hundreds of people sign in, and working their passwords out was
// most of what those of this package did, and what they learnt nothing from. No SnmpLens is
// released with the race detector; what one that is asks for is held by work_test.go.
var ours = work{memory: 8 * 1024, times: 1, lanes: 4}
