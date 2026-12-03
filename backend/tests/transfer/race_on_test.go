//go:build race

package transfer_test

// Under the race detector everything is several times slower, so the big workloads shrink.
const raceBuild = true
