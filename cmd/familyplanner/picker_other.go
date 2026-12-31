//go:build !linux && !windows && !android

package main

import "errors"

func pickerAvailable() bool       { return false }
func folderHint() string          { return "путь к папке" }
func pickFolder() (string, error) { return "", errors.New("не поддерживается") }
