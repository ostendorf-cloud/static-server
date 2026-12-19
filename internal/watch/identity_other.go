// SPDX-License-Identifier: Apache-2.0

//go:build !linux && !darwin

package watch

import "io/fs"

// identity is empty on a system whose file information has no number of the file and no time
// of the last change of any kind. The content of small files covers that case.
func identity(fs.FileInfo) string { return "" }
