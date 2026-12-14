//go:build !unix

package cassette

import "os"

func inodeOf(os.FileInfo) uint64 { return 0 }
