//go:build race && (!amd64 || purego)

package accounts

// ours is a twenty-fourth of what a password takes, in a program built with the race detector
// where x/crypto has no assembly for Argon2, which is everywhere but on amd64. Each took over a
// second there, against a fifth of one, and the tests of a server, which has hundreds of people
// sign in, went past go test's ten minutes on GitHub's Macs. No SnmpLens is released with the
// race detector, and the tests of the other systems take the real one.
var ours = work{memory: 8 * 1024, times: 1, lanes: 4}
