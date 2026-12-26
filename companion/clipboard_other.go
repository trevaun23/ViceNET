//go:build !windows

package main

// (2.2.45) Off Windows (tests): a clipboard inside ViceNet.

var testClip string

func clipboardGet() string  { return testClip }
func clipboardSet(s string) { testClip = s }
