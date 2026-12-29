//go:build race

package simulator

// raceEnabled reports whether the binary was built with -race, in which a week of a
// simulated device takes ten times as long. One goroutine lives it, so there is no race
// there to look for: a day is enough, and CI has the whole week lived without the detector.
const raceEnabled = true
