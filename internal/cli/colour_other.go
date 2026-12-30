//go:build !windows

package cli

import "os"

func enableColours(*os.File) bool { return true }
