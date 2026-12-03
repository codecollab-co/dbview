//go:build windows

package runtime

import "os"

// Windows has no owner and mode bits to check; the data folder lives in the user's profile, which the system protects.
func requirePrivate(os.FileInfo, int, string) error { return nil }

func currentUID() int { return 0 }
