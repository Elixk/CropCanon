// SPDX-License-Identifier: MIT
//go:build !unix

package ocrreview

// Non-Unix builds support one app process per review directory. The
// in-process per-page lock is acquired before this function is called.
func lockPage(string) (func(), error) { return func() {}, nil }
