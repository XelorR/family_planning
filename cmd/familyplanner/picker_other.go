//go:build !linux && !windows && !android && !darwin

package main

import "errors"

func pickerAvailable() bool       { return false }
func folderHint() string          { return T("path to the folder") }
func pickFolder() (string, error) { return "", errors.New(T("not supported")) }
