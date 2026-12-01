//go:build race

package follow

// raceOn is true under the race detector, which makes timing checks meaningless.
const raceOn = true
