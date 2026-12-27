//go:build race

package backup

// ours is a twenty-fourth of what a backup's key takes, in a program built with the race
// detector: the tests write and open backups by the dozen. No SnmpLens is released with it, and
// work_test.go holds what one that is asks for.
var ours = cost{time: 1, memory: 8 * 1024, threads: 4}
