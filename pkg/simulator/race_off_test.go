//go:build !race

package simulator

// raceEnabled reports whether the binary was built with -race. See race_on_test.go.
const raceEnabled = false
