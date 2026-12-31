//go:build windows

package main

import (
	"errors"
	"os/exec"
	"strings"
	"syscall"
)

func pickerAvailable() bool { return true }

func folderHint() string { return `C:\Users\…\Sync\Семья` }

// Стандартный диалог Windows через PowerShell: без дополнительных зависимостей.
// Открывается около секунды, но нужен только при первой настройке.
const psPick = `[Console]::OutputEncoding=[Text.Encoding]::UTF8;` +
	`Add-Type -AssemblyName System.Windows.Forms;` +
	`$d=New-Object System.Windows.Forms.FolderBrowserDialog;` +
	`$d.Description='Папка данных семейного планировщика';` +
	`if($d.ShowDialog() -eq 'OK'){[Console]::Write($d.SelectedPath)}`

func pickFolder() (string, error) {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-Command", psPick)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New("не удалось открыть диалог выбора папки — введите путь вручную")
	}
	return strings.TrimSpace(string(out)), nil
}
