//go:build race

package app_test

// Under -race the adapter subprocess is built with the race detector too, so races inside the server fail the test.
func init() { buildFlags = []string{"-race"} }
