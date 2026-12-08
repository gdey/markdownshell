//go:build race

package run_test

// raceEnabled is whether the tests run under the race detector, which
// makes the test binary, and so a run plugin's process, too slow to
// compile the octave plugin's module.
const raceEnabled = true
