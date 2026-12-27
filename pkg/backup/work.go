//go:build !race

package backup

// ours is the second of the parameter sets RFC 9106 recommends (64 MiB, three passes): a few
// hundred milliseconds once, when a backup is written or restored, against every guess an
// attacker holding the file has to make.
var ours = cost{time: 3, memory: 64 * 1024, threads: 4}
